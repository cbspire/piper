package engine

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/analyze"
	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

// verifyReserve is the part of the time budget kept for writing the report:
// verification stops early rather than losing the whole comparison.
const verifyReserve = 15 * time.Second

// capturedSide is one page while its session is open.
type capturedSide struct {
	name string // "Reference" or "Target"
	url  string
	sess session
	page *model.Page
	shot *image.NRGBA

	still still                                        // instead of sess, when that is closed
	learn func(ctx context.Context, ids []int64) error // gets it the rules of more nodes
}

// asks is who answers about the page.
func (s *capturedSide) asks() oracle {
	if s.still != nil {
		return s.still
	}
	return s.sess
}

// Compare runs a comparison. Cancelling ctx kills the browser.
func (e *Engine) Compare(ctx context.Context, r Request) (res *Result, err error) {
	red := newRedactor(r.Options, r.Reference, r.Target)
	defer func() { err = red.error(err) }()
	defer recovered(&err)

	if err := ValidateURL(r.Reference); err != nil {
		return nil, fmt.Errorf("reference: %w", err)
	}
	if err := ValidateURL(r.Target); err != nil {
		return nil, fmt.Errorf("target: %w", err)
	}
	if err := ValidateOptions(r.Options); err != nil {
		return nil, err
	}
	if r.ID == "" {
		r.ID = NewID()
	}
	if r.Progress == nil {
		r.Progress = func(string) {}
	}

	r.Progress("queued")
	release, err := e.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	// The budget starts when the browser does, not while waiting in the queue.
	runCtx, cancel := context.WithTimeout(ctx, r.Options.Timeout)
	defer cancel()
	defer func() { err = explainContext(ctx, runCtx, r.Options.Timeout, err) }()
	return e.run(runCtx, r, red)
}

func (e *Engine) run(ctx context.Context, r Request, red redactor) (*Result, error) {
	start := time.Now()
	o := r.Options

	r.Progress("capturing")
	br, err := e.launch(ctx, o)
	if err != nil {
		return nil, fmt.Errorf("cannot start Chromium: %w", err)
	}
	defer br.Close()

	sides := [2]*capturedSide{{name: "Reference", url: r.Reference}, {name: "Target", url: r.Target}}
	defer func() {
		for _, s := range sides {
			if s.sess != nil {
				s.sess.Close()
			}
		}
	}()
	got, err := e.captureBoth(ctx, br, sides, o, true, false, func() { r.Progress("comparing") })
	if err != nil {
		return nil, err
	}
	ref, tgt, cmp, warnings, ignoredRef := sides[0], sides[1], got.cmp, got.warnings, got.ignoredRef

	// Pixels decide what is different: the DOM is read only to explain it.
	pairs, out := &match.Result{}, &analyze.Output{}
	var combined *model.CombinedFix
	if len(cmp.Regions) > 0 {
		var w []string
		pairs, out, w, err = e.explain(ctx, r, sides, cmp, ignoredRef)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, w...)
	}
	if o.Verify && len(out.Findings) > 0 {
		r.Progress("verifying")
		var w []string
		combined, w, err = e.verifyOpen(ctx, ref.shot, tgt, out.Findings, cmp, got.opts, ignoredRef, got.ignoredTgt, got.same, o)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, w...)
	}

	rep := &model.Report{
		Schema: model.SchemaVersion, Tool: "piper " + e.version(), ID: r.ID, Group: r.Group,
		CreatedAt: start.UTC(), Duration: time.Since(start).Milliseconds(), Browser: br.Version(),
		Options: o, Reference: ref.summary(), Target: tgt.summary(),
		Findings: out.Findings, CombinedFix: combined, Regions: cmp.Regions, Bands: cmp.Bands,
		Suppressed: out.Suppressed, SuppressedAll: out.SuppressedTotal,
		Unmatched: out.Unmatched, Implementation: out.Implementation, Ignored: ignoredRef, Unstable: got.unstable, Warnings: warnings,
	}
	rep.Summary = summarize(cmp, out)
	rep.Summary.Matched, rep.Summary.OnlyReference, rep.Summary.OnlyTarget = len(pairs.Pairs), len(pairs.OnlyRef), len(pairs.OnlyTgt)
	if cmp.Compared == 0 {
		rep.Warnings = append(rep.Warnings, "Nothing was compared: the ignored areas cover the whole page.")
	}
	noNulls(rep)
	red.report(rep)

	images := map[string]image.Image{model.ArtifactReference: ref.shot, model.ArtifactTarget: tgt.shot}
	if cmp.Diff != nil {
		images[model.ArtifactDiff] = cmp.Diff
	}
	if cmp.Heatmap != nil {
		images[model.ArtifactHeatmap] = cmp.Heatmap
	}
	if cmp.Mask != nil {
		images[model.ArtifactMask] = cmp.Mask
	}
	return &Result{Report: rep, Images: images, Ref: ref.page, Tgt: tgt.page}, nil
}

// pair is what both pages of a comparison look like, and what was left out.
type pair struct {
	cmp                    *imaging.Result
	opts                   imaging.Options
	ignoredRef, ignoredTgt []model.Rect // on the reference with those of the target, and on the target
	unstable               []model.UnstableArea
	same                   []cover
	warnings               []string
}

// captureBoth opens both pages, finds what cannot be compared, and compares the
// rest. The sessions stay open in sides, also after an error. Without pictures,
// this and later comparisons with the same options draw only the mask. With
// measured the session of the reference is closed as soon as its picture and its
// document are there: only an explanation asks it for more, and it can take half
// a gigabyte.
func (e *Engine) captureBoth(ctx context.Context, br browser, sides [2]*capturedSide, o model.Options, pictures, measured bool, comparing func()) (*pair, error) {
	dpr := o.Viewport.DPR
	err := both(ctx, func(ctx context.Context, i int) error {
		s, cred := sides[i], o.Reference
		if i == 1 {
			cred = o.Target
		}
		if err := s.open(ctx, br, o, cred); err != nil {
			return fmt.Errorf("%s: %w", strings.ToLower(s.name), err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ref, tgt := sides[0], sides[1]

	var warnings []string
	for _, s := range sides {
		warnings = append(warnings, pageWarnings(s.name, s.url, s.page, s.shot)...)
	}

	ignored, w, err := ignoredAreas(ctx, sides, o)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, w...)
	if measured {
		ref.sess.Close()
		ref.sess = nil
	}
	unstable := []model.UnstableArea{}
	for _, s := range sides {
		for _, rect := range mergeRects(wholeTexts(s.page, s.page.Unstable)) {
			unstable = append(unstable, model.UnstableArea{Side: strings.ToLower(s.name), Rect: rect, Reason: reasonCapture})
		}
	}
	var same []cover
	if o.CheckStability {
		varying, w, err := e.checkStability(ctx, br, sides, o)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, w...)
		for i := range sides {
			unstable = append(unstable, varying[i]...)
			for _, a := range varying[i] {
				ignored[i] = append(ignored[i], a.Rect)
			}
		}
		same = covers(unstable)
	}

	comparing()
	imgOpts := imaging.Options{
		Threshold: o.Threshold, AntiAliasing: o.AntiAliasing, MinRegionArea: o.MinRegionArea, Scale: dpr, MaskOnly: !pictures,
		IgnoreReference: toDeviceAll(ignored[0], dpr), IgnoreTarget: toDeviceAll(ignored[1], dpr),
		Hints: anchorHints(ref.page, tgt.page, dpr),
	}
	coverRef, coverTgt := coverRects(same)
	cmp, rows, err := compareCovered(ctx, e.steps.compare, ref.shot, tgt.shot, coverRef, coverTgt, imgOpts)
	if err != nil {
		return nil, fmt.Errorf("comparing the screenshots: %w", err)
	}
	for i := range rows {
		ignored[i] = append(ignored[i], rows[i]...)
	}
	ignoredRef := append([]model.Rect{}, ignored[0]...)
	for _, rect := range ignored[1] {
		ignoredRef = append(ignoredRef, toReference(rect, cmp.Bands)...)
	}
	return &pair{cmp: cmp, opts: imgOpts, ignoredRef: ignoredRef, ignoredTgt: ignored[1], unstable: unstable, same: same, warnings: warnings}, nil
}

// explain maps the changed regions to elements, matches and analyses only
// those, and reads the CSS rules of the ones held responsible.
func (e *Engine) explain(ctx context.Context, r Request, sides [2]*capturedSide, cmp *imaging.Result, ignored []model.Rect) (*match.Result, *analyze.Output, []string, error) {
	r.Progress("analyzing")
	hits, warnings, err := hitTest(ctx, sides, samples(cmp.Regions, cmp.Mask, r.Options.Viewport.DPR))
	if err != nil {
		return nil, nil, nil, err
	}
	pairs := e.steps.match(sides[0].page, sides[1].page, match.Scope{
		Regions: cmp.Regions, Bands: cmp.Bands, RefHits: hits[0], TgtHits: hits[1],
	})
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	out := e.steps.analyze(analyze.Input{
		Ref: sides[0].page, Tgt: sides[1].page, Match: pairs, Regions: cmp.Regions, Bands: cmp.Bands, Ignored: ignored,
		RefHits: hits[0], TgtHits: hits[1],
	})
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	failed, err := e.attachRules(ctx, sides, out)
	if err != nil {
		return nil, nil, nil, err
	}
	if failed > 0 {
		warnings = append(warnings, fmt.Sprintf("The CSS rules of %d elements could not be read; their fixes name the element instead of the rule.", failed))
	}
	return pairs, out, warnings, nil
}

func (e *Engine) version() string {
	if e.cfg.Version == "" {
		return "dev"
	}
	return e.cfg.Version
}

func (s *capturedSide) open(ctx context.Context, br browser, o model.Options, cred model.Credentials) error {
	sess, err := br.Open(ctx, s.url, o, cred)
	if err != nil {
		return err
	}
	s.sess = sess
	s.page, s.shot, err = sess.Capture(ctx)
	if err == nil && (s.page == nil || s.shot == nil) {
		err = errors.New("the capture is empty")
	}
	return err
}

func (s *capturedSide) summary() model.Side {
	b := s.shot.Bounds()
	return model.Side{
		URL: s.url, FinalURL: s.page.FinalURL, Title: s.page.Title, CapturedAt: s.page.CapturedAt,
		Width: b.Dx(), Height: b.Dy(),
	}
}

// ignoredAreas returns the rectangles to leave out on each side, in the
// coordinates of that side. IgnoreRegions are in reference coordinates and the
// comparison skips whatever is aligned with them.
func ignoredAreas(ctx context.Context, sides [2]*capturedSide, o model.Options) (areas [2][]model.Rect, warnings []string, err error) {
	areas[0] = append(areas[0], o.IgnoreRegions...)
	found := make([][2]int, len(o.IgnoreSelectors))
	invalid := make([][2]bool, len(o.IgnoreSelectors))
	err = both(ctx, func(ctx context.Context, i int) error {
		for n, sel := range o.IgnoreSelectors {
			rects, err := sides[i].sess.Rects(ctx, sel)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			invalid[n][i] = err != nil
			found[n][i] = len(rects)
			areas[i] = append(areas[i], rects...)
		}
		return nil
	})
	if err != nil {
		return areas, nil, err
	}
	for n, sel := range o.IgnoreSelectors {
		switch {
		case invalid[n][0] || invalid[n][1]:
			warnings = append(warnings, fmt.Sprintf("The ignore selector %q could not be evaluated, so it ignores nothing.", sel))
		case found[n][0]+found[n][1] == 0:
			warnings = append(warnings, fmt.Sprintf("The ignore selector %q matches nothing on either page.", sel))
		}
	}
	for i, s := range sides {
		if len(s.page.Unstable) == 0 {
			continue
		}
		moving := mergeRects(wholeTexts(s.page, s.page.Unstable))
		areas[i] = append(areas[i], moving...)
		was := "were"
		if len(moving) == 1 {
			was = "was"
		}
		warnings = append(warnings, fmt.Sprintf("%s: %s changing between two captures and %s ignored, %s of the page.",
			s.name, plural(len(moving), "area kept", "areas kept"), was, shareOf(s.page, moving)))
	}
	return areas, warnings, nil
}

func shareOf(p *model.Page, rects []model.Rect) string {
	covered := 0.0
	for _, r := range rects {
		covered += r.W * r.H
	}
	if share := 100 * covered / max(1, p.Width*p.Height); share >= 1 {
		return fmt.Sprintf("about %.0f%%", min(share, 100))
	}
	return "less than 1%"
}

const areaStep = 16.0 // CSS pixels, a multiple of the tiles of the capture

// wholeTexts returns areas of a page, each widened to the texts it
// touches: only some digits of a clock change between two captures, and all of
// them differ between two pages.
func wholeTexts(p *model.Page, areas []model.Rect) []model.Rect {
	out := make([]model.Rect, 0, len(areas))
	for _, u := range areas {
		grown, text := u, false
		for i := range p.Nodes {
			n := &p.Nodes[i]
			if n.Kind != model.KindText || !n.Visible {
				continue
			}
			lines := n.LineRects
			if len(lines) == 0 {
				lines = []model.Rect{n.Rect}
			}
			for _, r := range lines { // a moving line does not hide a whole paragraph
				if r.X < u.X+u.W && u.X < r.X+r.W && r.Y < u.Y+u.H && u.Y < r.Y+r.H {
					grown, text = union(grown, r), true
				}
			}
		}
		if text {
			// Which tiles changed depends on the letters of the moment: a whole
			// number of them gives the same area on every visit.
			x, y := math.Floor(grown.X/areaStep)*areaStep, math.Floor(grown.Y/areaStep)*areaStep
			right, bottom := math.Ceil((grown.X+grown.W)/areaStep)*areaStep, math.Ceil((grown.Y+grown.H)/areaStep)*areaStep
			grown = model.Rect{X: x, Y: y, W: min(right, max(p.Width, grown.X+grown.W)) - x, H: min(bottom, max(p.Height, grown.Y+grown.H)) - y}
		}
		out = append(out, grown)
	}
	return out
}

// mergeRects joins the areas that overlap or almost touch, so that a moving
// picture is one area and not one for each part that changed.
func mergeRects(rs []model.Rect) []model.Rect {
	const gap = 8
	out := slices.Clone(rs)
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(out); i++ {
			for j := len(out) - 1; j > i; j-- {
				a, b := out[i], out[j]
				if a.X <= b.X+b.W+gap && b.X <= a.X+a.W+gap && a.Y <= b.Y+b.H+gap && b.Y <= a.Y+a.H+gap {
					out[i], merged = union(a, b), true
					out = slices.Delete(out, j, j+1)
				}
			}
		}
	}
	return out
}

func union(a, b model.Rect) model.Rect {
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	return model.Rect{X: x, Y: y, W: max(a.X+a.W, b.X+b.W) - x, H: max(a.Y+a.H, b.Y+b.H) - y}
}

// attachRules reads the matched rules of the elements the analysis asked for
// and returns how many could not be read.
func (e *Engine) attachRules(ctx context.Context, sides [2]*capturedSide, out *analyze.Output) (failed int, err error) {
	rules := make([][2][]model.Rule, len(out.Wanted))
	var errs [2]int
	for i, s := range sides {
		if s.learn == nil {
			continue
		}
		var ids []int64
		for _, w := range out.Wanted {
			if node := [2]int{w.Ref, w.Tgt}[i]; node >= 0 && node < len(s.page.Nodes) && len(w.Properties) > 0 {
				ids = append(ids, s.page.Nodes[node].BackendID)
			}
		}
		// Without them the rules count as not read.
		if err := s.learn(ctx, ids); err != nil && ctx.Err() != nil {
			return 0, ctx.Err()
		}
	}
	err = both(ctx, func(ctx context.Context, i int) error {
		nodes := sides[i].page.Nodes
		for n, w := range out.Wanted {
			node := w.Ref
			if i == 1 {
				node = w.Tgt
			}
			if node < 0 || node >= len(nodes) || len(w.Properties) == 0 {
				continue
			}
			got, err := sides[i].asks().Rules(ctx, nodes[node].BackendID, w.Properties)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				errs[i]++
				continue
			}
			rules[n][i] = got
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for n, w := range out.Wanted {
		if w.Finding >= 0 && w.Finding < len(out.Findings) && (rules[n][0] != nil || rules[n][1] != nil) {
			e.steps.attachRules(&out.Findings[w.Finding], rules[n][0], rules[n][1])
		}
	}
	return errs[0] + errs[1], nil
}

func summarize(c *imaging.Result, out *analyze.Output) model.Summary {
	s := model.Summary{
		Similarity: similarity(c.Changed, c.Compared), RawSimilarity: similarity(c.Raw, c.RawTotal),
		ChangedPixels: c.Changed, RawChanged: c.Raw, ComparedPixels: c.Compared, IgnoredPixels: c.Ignored,
		Regions: len(c.Regions), Findings: len(out.Findings), Implementation: out.ImplementationTotal,
		Identical: len(c.Regions) == 0 && c.Changed == 0 && c.Compared > 0,
		BySeverity: map[model.Severity]int{
			model.SeverityHigh: 0, model.SeverityMedium: 0, model.SeverityLow: 0, model.SeverityInfo: 0,
		},
	}
	for _, f := range out.Findings {
		s.BySeverity[f.Severity]++
	}
	return s
}

func similarity(changed, total int) float64 {
	if total <= 0 {
		return 1
	}
	return max(0, 1-float64(changed)/float64(total))
}

// noNulls gives consumers of the JSON empty lists instead of null.
func noNulls(r *model.Report) {
	orEmpty(&r.Findings)
	orEmpty(&r.Regions)
	orEmpty(&r.Bands)
	orEmpty(&r.Unmatched)
	orEmpty(&r.Implementation)
	orEmpty(&r.Ignored)
	orEmpty(&r.Unstable)
	orEmpty(&r.Warnings)
	crumbs := func(refs ...*model.ElementRef) {
		for _, e := range refs {
			if e != nil {
				orEmpty(&e.Breadcrumb)
			}
		}
	}
	for i := range r.Suppressed {
		orEmpty(&r.Suppressed[i].Regions)
		crumbs(r.Suppressed[i].Element)
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		orEmpty(&f.Regions)
		orEmpty(&f.Styles)
		orEmpty(&f.Cause.Evidence)
		crumbs(f.Reference, f.Target)
		for _, o := range f.Occurrences {
			crumbs(o.Reference, o.Target)
		}
		if f.Fix != nil {
			orEmpty(&f.Fix.Declarations)
		}
	}
	for i := range r.Unmatched {
		crumbs(&r.Unmatched[i].Element)
	}
	for _, n := range r.Implementation {
		crumbs(n.Reference, n.Target)
	}
}

func orEmpty[T any](s *[]T) {
	if *s == nil {
		*s = []T{}
	}
}
