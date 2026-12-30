package engine

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/analyze"
	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/model"
)

// clipper is a session that can take a part of the page, much faster than all
// of it. The bounds of the image are its place in the full screenshot.
type clipper interface {
	ScreenshotRect(ctx context.Context, r model.Rect) (*image.NRGBA, error)
}

// verifier tries fixes in an open target session. The ones that help stay
// applied while the next ones are tried: when two differences are in one area,
// each fix is then measured on top of the other instead of next to its
// difference.
//
// Screenshots take most of the time, so a fix that cannot move anything is
// measured with a picture of the part of the page it paints. The others need
// the whole page, because what they move has to be aligned again.
type verifier struct {
	steps steps
	ref   image.Image
	sess  session
	opts  imaging.Options   // with every ignored area in reference coordinates
	still []image.Rectangle // areas of the target that change by themselves

	first    *image.NRGBA    // the target without any fix
	shot     *image.NRGBA    // the target with the accepted fixes
	cmp      *imaging.Result // of the last whole page
	changed  int             // pixels of the page with the accepted fixes
	partial  bool            // shot was updated in parts after cmp
	accepted []*trial
	undo     []func(context.Context) error // of the accepted fixes
	live     func(context.Context) error   // of the candidate being measured
	until    time.Time                     // no other candidate is tried after this
}

// trial is a finding whose fixes are tried.
type trial struct {
	finding *model.Finding
	area    area
	initial int // changed pixels of the area before any fix
	result  model.Verification
	done    bool // result is set
	note    string
	seen    int // accepted fixes when it was last tried
}

func helps(v model.Verification) bool { return v.Status == "resolved" || v.Status == "improved" }

func (v *verifier) begin(ctx context.Context, shot *image.NRGBA) error {
	c, err := v.steps.compare(ctx, v.ref, shot, v.opts)
	if err != nil {
		return err
	}
	v.first, v.shot, v.cmp, v.changed = shot, shot, c, c.Changed
	return nil
}

// outcome is the page with a candidate applied.
type outcome struct {
	result  model.Verification
	shot    *image.NRGBA    // the whole page, or
	clip    *image.NRGBA    // a part of it
	cmp     *imaging.Result // with shot
	changed int
}

// paint are the properties that cannot move anything.
var paint = map[string]bool{
	"color": true, "opacity": true, "box-shadow": true, "text-shadow": true, "border-color": true, "border-radius": true, "outline": true,
	"outline-color": true, "text-decoration": true, "text-decoration-line": true, "text-decoration-color": true, "text-decoration-style": true,
	"fill": true, "stroke": true, "filter": true, "background": true, "background-color": true, "background-image": true, "background-position": true,
	"background-size": true, "background-repeat": true, "background-clip": true, "background-origin": true, "object-position": true,
	"border-top-color": true, "border-right-color": true, "border-bottom-color": true, "border-left-color": true,
	"border-top-left-radius": true, "border-top-right-radius": true, "border-bottom-left-radius": true, "border-bottom-right-radius": true,
	"text-decoration-thickness": true, "caret-color": true, "accent-color": true,
}

// PaintOnly tells whether a fix cannot move anything.
func PaintOnly(f *model.Fix) bool {
	return len(f.Declarations) > 0 && !slices.ContainsFunc(f.Declarations, func(d model.Declaration) bool { return !paint[d.Property] })
}

// painted returns the part of the target that a fix can change, in device
// pixels, or false when only the whole page tells.
func (v *verifier) painted(ctx context.Context, t *trial, f *model.Fix) (image.Rectangle, bool) {
	if _, ok := v.sess.(clipper); !ok || !PaintOnly(f) || f.Selector == "" || len(t.area.rects) == 0 || len(t.area.spans) != len(t.area.rects) {
		return image.Rectangle{}, false
	}
	rects, err := v.sess.Rects(ctx, f.Selector)
	if err != nil {
		return image.Rectangle{}, false
	}
	box := image.Rectangle{}
	for _, r := range toDeviceAll(rects, v.opts.Scale) {
		box = box.Union(r)
	}
	for _, r := range t.area.rects {
		for _, p := range v.pairs(r, true) {
			box = box.Union(p[1])
		}
	}
	// A shadow or an outline is outside of the element.
	box = box.Inset(-int(32 * v.opts.Scale)).Intersect(v.shot.Bounds())
	return box, !box.Empty() && box.Dy() <= max(v.shot.Bounds().Dy()/2, 1)
}

// pairs splits a rectangle at the bands and returns the same content on the
// reference and on the target. r is in reference coordinates when onReference.
func (v *verifier) pairs(r image.Rectangle, onReference bool) [][2]image.Rectangle {
	k := v.opts.Scale
	var out [][2]image.Rectangle
	for _, b := range v.cmp.Bands {
		if b.ReferenceY < 0 || b.TargetY < 0 {
			continue
		}
		ry, ty, h := round(b.ReferenceY*k), round(b.TargetY*k), round(b.H*k)
		from, shift := ty, ry-ty
		if onReference {
			from, shift = ry, ty-ry
		}
		// Not image.Rect, which turns a rectangle outside the band inside out.
		p := image.Rectangle{Min: image.Pt(r.Min.X, max(r.Min.Y, from)), Max: image.Pt(r.Max.X, min(r.Max.Y, from+h))}
		if p.Empty() {
			continue
		}
		if moved := p.Add(image.Pt(0, shift)); onReference {
			out = append(out, [2]image.Rectangle{p, moved})
		} else {
			out = append(out, [2]image.Rectangle{moved, p})
		}
	}
	return out
}

func round(f float64) int { return int(f + 0.5) }

// inject adds css to the page as the candidate being measured.
func (v *verifier) inject(ctx context.Context, css string) error {
	restore, err := v.sess.InjectCSS(ctx, css)
	if err == nil {
		v.live = restore
	}
	return err
}

// discard removes the candidate.
func (v *verifier) discard(ctx context.Context) error {
	if v.live == nil {
		return nil
	}
	err := v.live(ctx)
	if err == nil {
		v.live = nil
	}
	return err
}

// apply injects css and measures it against the page as it is. The CSS stays
// applied when the result is not a failure. The error is only for a
// cancelled context: anything else is a failed result.
func (v *verifier) apply(ctx context.Context, t *trial, css string, clip image.Rectangle) (outcome, error) {
	o := outcome{result: model.Verification{CSS: css, VerifiedAt: time.Now().UTC(), PageBefore: v.changed, PageAfter: v.changed}}
	fail := func(format string, args ...any) (outcome, error) {
		o.result.Status, o.result.Error, o.result.AfterPixels = "failed", fmt.Sprintf(format, args...), o.result.BeforePixels
		if err := v.discard(ctx); err != nil && ctx.Err() == nil {
			o.result.Error += "; the CSS could not be removed"
		}
		return o, ctx.Err()
	}
	if !clip.Empty() {
		o.result.BeforePixels = v.countParts(v.shot, t.area.rects)
		err := v.inject(ctx, css)
		if err != nil {
			return fail("the CSS could not be applied: %v", err)
		}
		k := v.opts.Scale
		o.clip, err = v.sess.(clipper).ScreenshotRect(ctx, model.Rect{
			X: float64(clip.Min.X) / k, Y: float64(clip.Min.Y) / k, W: float64(clip.Dx()) / k, H: float64(clip.Dy()) / k})
		if err != nil {
			return fail("the page could not be measured with the CSS: %v", err)
		}
		old := v.shot.SubImage(o.clip.Bounds()).(*image.NRGBA)
		before, after := v.countAll(old), v.countAll(o.clip)
		o.result.AfterPixels = v.countParts(o.clip, t.area.rects)
		o.changed = max(0, v.changed+after-before)
		o.result.PageAfter = o.changed
		elsewhere := (after - o.result.AfterPixels) - (before - o.result.BeforePixels)
		o.result.Status, o.result.Improvement = judge(o.result.BeforePixels, o.result.AfterPixels, elsewhere, after-before, v.changed, v.opts.MinRegionArea)
		return o, nil
	}

	if v.partial { // cmp must be of the page that the fix is added to
		c, err := v.steps.compare(ctx, v.ref, v.shot, v.opts)
		if err != nil {
			return fail("the page could not be measured: %v", err)
		}
		v.cmp, v.changed, v.partial = c, c.Changed, false
		o.result.PageBefore = c.Changed
	}
	before := v.cmp
	o.result.BeforePixels = t.area.count(before)
	err := v.inject(ctx, css)
	if err != nil {
		return fail("the CSS could not be applied: %v", err)
	}
	if o.shot, err = v.sess.Screenshot(ctx); err == nil {
		o.cmp, err = v.steps.compare(ctx, v.ref, o.shot, v.opts)
	}
	if err != nil {
		return fail("the page could not be measured with the CSS: %v", err)
	}
	o.changed = o.cmp.Changed
	r := &o.result
	r.AfterPixels, r.PageAfter = t.area.count(o.cmp), o.changed
	elsewhere := (o.changed - r.AfterPixels) - (before.Changed - r.BeforePixels)
	if r.BeforePixels == 0 && before.Raw > 0 {
		// The alignment absorbed the whole difference, as with a gap that only
		// moves what follows. Unaligned pixels are then the honest measure.
		r.BeforePixels, r.AfterPixels, elsewhere = before.Raw, o.cmp.Raw, 0
	}
	r.Status, r.Improvement = judge(r.BeforePixels, r.AfterPixels, elsewhere, o.changed-before.Changed, before.Changed, v.opts.MinRegionArea)
	return o, nil
}

// countParts counts the changed pixels of a part of the target inside some
// rectangles of the reference.
func (v *verifier) countParts(part *image.NRGBA, rects []image.Rectangle) int {
	n, at := 0, part.Bounds()
	for _, r := range disjoint(rects) {
		for _, p := range v.pairs(r, true) {
			tgt := p[1].Intersect(at)
			if !tgt.Empty() {
				n += v.countPair(part, tgt.Add(p[0].Min.Sub(p[1].Min)), tgt)
			}
		}
	}
	return n
}

func (v *verifier) countAll(part *image.NRGBA) int {
	n := 0
	for _, p := range v.pairs(part.Bounds(), false) {
		n += v.countPair(part, p[0], p[1])
	}
	return n
}

// countPair takes coordinates of the whole page.
func (v *verifier) countPair(part *image.NRGBA, ref, tgt image.Rectangle) int {
	return v.steps.countChanged(v.ref, part, ref, tgt.Sub(part.Bounds().Min), v.opts)
}

// keep makes the candidate part of the page that the next fixes are added to.
func (v *verifier) keep(t *trial, o outcome) {
	if o.shot != nil {
		v.shot, v.cmp, v.partial = o.shot, o.cmp, false
	} else {
		whole := image.NewNRGBA(v.shot.Bounds())
		copy(whole.Pix, v.shot.Pix)
		draw.Draw(whole, o.clip.Bounds(), o.clip, o.clip.Bounds().Min, draw.Src)
		v.shot, v.partial = whole, true
	}
	v.changed = o.changed
	v.accepted = append(v.accepted, t)
	v.undo = append(v.undo, v.live)
	v.live = nil
}

// sharing are the accepted findings in the area of a trial.
func (v *verifier) sharing(t *trial) []string {
	var out []string
	for _, a := range v.accepted {
		if a != t && a.area.overlaps(t.area) {
			out = append(out, a.finding.ID)
		}
	}
	return out
}

func inWords(list []string) string {
	if n := len(list); n > 1 {
		return strings.Join(list[:n-1], ", ") + " and " + list[n-1]
	}
	return strings.Join(list, "")
}

const togetherMark = "Measured on top of the fix"

// attempt tries the candidates of a finding, best first, until one clearly
// helps, and keeps the best one applied.
func (v *verifier) attempt(ctx context.Context, t *trial) error {
	f := t.finding
	with := v.sharing(t)
	t.seen, t.done, t.note = len(v.accepted), true, ""
	if len(with) > 0 {
		t.note = togetherMark + " of " + inWords(with) + ", in the same area: alone it can seem to have no effect."
	}
	now := t.area.count(v.cmp)
	if v.partial {
		now = v.countParts(v.shot, t.area.rects)
	}
	if t.initial > 0 && now == 0 {
		t.result = model.Verification{Status: "unchanged", CSS: f.Fix.CSS, PageBefore: v.changed, PageAfter: v.changed, VerifiedAt: time.Now().UTC(),
			Error: "Other fixes already removed this difference."}
		if len(with) > 0 {
			t.result.Error = "The fix of " + inWords(with) + " already removed this difference."
		}
		return nil
	}

	fixes := append([]model.Fix{*f.Fix}, f.Alternatives...)
	best, bestOutcome := -1, outcome{}
	for i := range fixes {
		fix := &fixes[i]
		if !fix.Usable() {
			continue
		}
		if i > 0 && !time.Now().Before(v.until) {
			break
		}
		clip, ok := v.painted(ctx, t, fix)
		if !ok {
			clip = image.Rectangle{}
		}
		o, err := v.apply(ctx, t, fix.CSS, clip)
		if err != nil {
			return err
		}
		fix.Verification = &o.result
		if helps(o.result) && (best < 0 || o.result.Improvement > bestOutcome.result.Improvement) {
			best, bestOutcome = i, o
			if o.result.Improvement >= clearlyImproved || i == len(fixes)-1 {
				break // it stays applied
			}
		}
		if err := v.discard(ctx); err != nil {
			return err
		}
	}
	t.result = *fixes[0].Verification
	if best >= 0 {
		if v.live == nil { // measured before another candidate
			if err := v.inject(ctx, fixes[best].CSS); err != nil {
				return err
			}
		}
		t.result = bestOutcome.result
		v.keep(t, bestOutcome)
	}
	if len(f.Alternatives) > 0 {
		f.Fix, f.Alternatives = &fixes[0], fixes[1:]
		if best > 0 {
			analyze.Promote(f, best-1)
		}
	}
	return nil
}

// order puts first what moves other things, from the outside in, and then what
// changes most pixels.
func order(ts []*trial) {
	depth := func(f *model.Finding) int {
		if f.Target != nil {
			return len(f.Target.Breadcrumb)
		}
		return 0
	}
	slices.SortStableFunc(ts, func(a, b *trial) int {
		pa, pb := PaintOnly(a.finding.Fix), PaintOnly(b.finding.Fix)
		switch {
		case pa != pb && pb:
			return -1
		case pa != pb:
			return 1
		case !pa && depth(a.finding) != depth(b.finding):
			return depth(a.finding) - depth(b.finding)
		}
		return b.finding.Pixels - a.finding.Pixels
	})
}

// verified is the outcome of a run.
type verified struct {
	tried    []string
	improved int
	combined *model.CombinedFix
	warnings []string
}

// run tries the fixes of the findings and writes the results in them. already
// are findings whose fixes are applied before, without being tried again.
//
// It stops trying when the budget is over, or shortly before the end of ctx, so
// that the last measurement and the check of the page always have their time.
func (v *verifier) run(ctx context.Context, findings, already []*trial, budget time.Duration, limit int, progress func(done, total int)) (verified, error) {
	var out verified
	order(findings)
	total := len(findings)
	why := ""
	if len(findings) > limit {
		findings, why = findings[:limit], fmt.Sprintf("the limit is %d", limit)
	}
	end := time.Now().Add(budget)
	inner, cancel := ctx, context.CancelFunc(func() {})
	if d, ok := ctx.Deadline(); ok {
		if d = d.Add(-verifyReserve); d.Before(end) {
			end = d
		}
		inner, cancel = context.WithDeadline(ctx, d)
	}
	defer cancel()

	v.until = end

	base := v.changed
	for _, t := range append(slices.Clone(findings), already...) {
		t.initial = t.area.count(v.cmp)
	}
	for _, t := range already {
		if err := v.inject(ctx, t.finding.Fix.CSS); err != nil {
			return out, fmt.Errorf("the fix of %s could not be applied: %w", t.finding.ID, err)
		}
		v.undo, v.live = append(v.undo, v.live), nil
		v.accepted = append(v.accepted, t)
	}
	if len(already) > 0 {
		shot, err := v.sess.Screenshot(ctx)
		if err != nil {
			return out, err
		}
		c, err := v.steps.compare(ctx, v.ref, shot, v.opts)
		if err != nil {
			return out, err
		}
		v.shot, v.cmp, v.changed = shot, c, c.Changed
	}

	// A fix that did not help is tried again when another one was accepted in
	// its area: with two differences in one place, the first correct fix can
	// leave every pixel still different.
	pending := func(t *trial) bool {
		return !t.done || !slices.Contains(v.accepted, t) &&
			slices.ContainsFunc(v.accepted[t.seen:], func(a *trial) bool { return a.area.overlaps(t.area) })
	}
	done, late := 0, false
	for again := true; again && !late; {
		again = false
		for _, t := range findings {
			if !pending(t) {
				continue
			}
			if late = !time.Now().Before(end); late {
				break
			}
			first := !t.done
			if err := v.attempt(inner, t); err != nil {
				if ctx.Err() != nil {
					return out, ctx.Err()
				}
				t.done, late = !first, true
				if inner.Err() == nil {
					return out, fmt.Errorf("the page could not be measured: %w", err)
				}
				if err := v.discard(ctx); err != nil {
					return out, err
				}
				break
			}
			if again = true; first {
				done++
				progress(done, len(findings))
			}
		}
	}
	if done < total {
		if done < len(findings) {
			why = "the time for it ran out"
		}
		out.warnings = append(out.warnings, fmt.Sprintf("%s not tried: %s.", plural(total-done, "proposed fix was", "proposed fixes were"), why))
	}

	// Once for all: the whole page with every accepted fix, and the page back
	// to where it started.
	if v.partial {
		if shot, err := v.sess.Screenshot(ctx); err == nil {
			if c, err := v.steps.compare(ctx, v.ref, shot, v.opts); err == nil {
				v.changed = c.Changed
			}
		} else if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
	restored, noise, err := v.finish(ctx)
	if err != nil {
		return out, err
	}
	var css []string
	combined := model.CombinedFix{BeforePixels: base, AfterPixels: v.changed}
	for _, t := range findings {
		if !t.done {
			continue
		}
		t.result.Restored = restored
		for i := range t.finding.Alternatives {
			if r := t.finding.Alternatives[i].Verification; r != nil {
				r.Restored = restored
			}
		}
		if noise != nil {
			v.distrust(t, &t.result, noise)
		}
		out.tried = append(out.tried, t.finding.ID)
		if helps(t.result) {
			out.improved++
		}
		v.steps.apply(t.finding, t.result)
		result := t.result
		t.finding.Fix.Verification = &result
		note, _, _ := strings.Cut(t.finding.Fix.Note, togetherMark)
		t.finding.Fix.Note = strings.TrimSpace(strings.TrimSpace(note) + " " + t.note)
	}
	if !restored && len(out.tried) > 0 {
		out.warnings = append(out.warnings, "The target did not go back to its first state after the fixes were removed: it changes by itself.")
	}
	for _, t := range v.accepted {
		if t.result.Status != "failed" {
			css = append(css, strings.TrimSpace(t.finding.Fix.CSS))
			combined.Findings = append(combined.Findings, t.finding.ID)
		}
	}
	if len(css) > 0 {
		combined.CSS = strings.Join(css, "\n\n")
		out.combined = &combined
	}
	return out, nil
}

// finish removes the fixes and compares the page with the first screenshot.
// noise is nil when they are the same.
func (v *verifier) finish(ctx context.Context) (restored bool, noise *image.NRGBA, err error) {
	for _, undo := range slices.Backward(v.undo) {
		if err := undo(ctx); ctx.Err() != nil {
			return false, nil, ctx.Err()
		} else if err != nil {
			break // the screenshot below tells what is left
		}
	}
	for i := range 2 {
		if i > 0 { // a transition may still be running
			select {
			case <-time.After(v.steps.settle):
			case <-ctx.Done():
				return false, nil, ctx.Err()
			}
		}
		shot, err := v.sess.Screenshot(ctx)
		if ctx.Err() != nil {
			return false, nil, ctx.Err()
		}
		if err != nil {
			return false, nil, nil
		}
		if v.drift(v.first, shot, shot.Bounds().Union(v.first.Bounds())) == 0 {
			return true, nil, nil
		}
		noise = shot
	}
	return false, noise, nil
}

// drift counts the pixels of an area that differ between two screenshots of
// the target.
func (v *verifier) drift(a, b image.Image, r image.Rectangle) int {
	o := v.opts
	o.IgnoreReference, o.IgnoreTarget = v.still, v.still
	return v.steps.countChanged(a, b, r, r, o)
}

// changedIn compares the area of a trial in two screenshots of the target, and
// returns how many pixels differ and how many there are.
func (v *verifier) changedIn(t *trial, a, b image.Image) (changed, all int) {
	for _, r := range disjoint(t.area.rects) {
		for _, p := range v.pairs(r, true) {
			changed += v.drift(a, b, p[1])
			all += p[1].Dx() * p[1].Dy()
		}
	}
	return changed, all
}

// distrust turns an improvement in a failure when the area changed by itself by
// at least as much. now is the target after every fix was removed.
func (v *verifier) distrust(t *trial, r *model.Verification, now *image.NRGBA) {
	if n, _ := v.changedIn(t, v.first, now); helps(*r) && n > 0 && n >= abs(r.BeforePixels-r.AfterPixels) {
		r.Status, r.Error = "failed", fmt.Sprintf("the page changed by itself during the measurement (%d pixels)", n)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
