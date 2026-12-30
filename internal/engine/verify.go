package engine

import (
	"context"
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/model"
)

var (
	// ErrNoFinding is returned by Verify for an unknown finding.
	ErrNoFinding = errors.New("no such finding")
	// ErrNoCSS is returned by Verify when there is nothing to try.
	ErrNoCSS = errors.New("there is no proposed fix: give the CSS to try")
	// ErrTargetChanged is returned by Verify when the target is not the page
	// that was compared.
	ErrTargetChanged = errors.New("the target changed since the comparison: run it again. If the page needs credentials, they must be given again, because they are not stored")
)

// changedSince is the fraction of the page that can differ from the stored
// screenshot, for parts that no two visits have in common. A finding whose own
// area changed is not tried.
const changedSince = 0.01

func fixable(f *model.Finding) bool { return f.Fix.Usable() }

// unsafeFix is ErrNoCSS for a finding whose fix is never tried.
type unsafeFix struct{ scope *model.Scope }

func (e unsafeFix) Error() string {
	s := fmt.Sprintf("the fix is not proposed: its selector matches %d elements and only %d have the difference", e.scope.Matches, e.scope.Affected)
	if e.scope.Note != "" {
		s += " (" + e.scope.Note + ")"
	}
	return s + ". Give narrower CSS to try"
}

func (unsafeFix) Is(target error) bool { return target == ErrNoCSS }

// FixError explains why the fix of a finding cannot be used, or is nil. The
// error is ErrNoCSS.
func FixError(f *model.Finding) error {
	switch {
	case fixable(f):
		return nil
	case f.Fix != nil && f.Fix.Scope != nil && !f.Fix.Scope.Safe && strings.TrimSpace(f.Fix.CSS) != "":
		return unsafeFix{f.Fix.Scope}
	}
	return ErrNoCSS
}

// verifyOpen tries the fixes in the session of a comparison.
func (e *Engine) verifyOpen(ctx context.Context, ref image.Image, tgt *capturedSide, findings []model.Finding, c *imaging.Result, o imaging.Options, ignored, still []model.Rect, same []cover, limits model.Options) (*model.CombinedFix, []string, error) {
	var ts []*trial
	for i := range findings {
		if fixable(&findings[i]) {
			ts = append(ts, &trial{finding: &findings[i], area: newArea(&findings[i], c.Regions, c.Bands, o.Scale)})
		}
	}
	if len(ts) == 0 {
		return nil, nil, nil
	}
	v := e.verifier(ref, tgt.sess, o, ignored, still)
	v.cover(same)
	if err := v.begin(ctx, tgt.shot); err != nil {
		return nil, nil, err
	}
	out, err := v.run(ctx, ts, nil, limits.VerifyBudget, limits.MaxVerify, func(int, int) {})
	return out.combined, out.warnings, err
}

// verifier needs the ignored areas on the reference, because a fix can move
// the content of the target.
func (e *Engine) verifier(ref image.Image, sess session, o imaging.Options, ignored, still []model.Rect) *verifier {
	o.IgnoreReference, o.IgnoreTarget = toDeviceAll(ignored, o.Scale), nil
	o.SkipStudy, o.MaskOnly = true, true // only the pixels are counted
	return &verifier{steps: e.steps, ref: ref, sess: sess, opts: o, still: toDeviceAll(still, o.Scale)}
}

// VerifyRequest tries fixes of a finished comparison in a new browser session.
type VerifyRequest struct {
	Report            *model.Report // the results are written here
	Reference, Target image.Image   // the screenshots of the report
	Findings          []string      // empty for every finding with a fix
	CSS               string        // instead of the proposed fix; needs exactly one finding
	Limit             int           // 0 for the limit of the comparison
	Budget            time.Duration // 0 for the budget of the comparison
	Credentials       model.Credentials
	Progress          func(done, total int) // can be nil
}

// VerifyResult is the outcome of Verify.
type VerifyResult struct {
	Tried    []string            // in the order they were tried
	Improved int                 // resolved or improved
	Warnings []string            // also added to the report
	Own      *model.Verification // of VerifyRequest.CSS; it is not written in the report
}

// Verify opens the target again, checks that it still is the page that was
// compared, and tries the fixes. The accepted fixes of other findings stay
// applied, as during a comparison. CSS of the caller is measured alone.
func (e *Engine) Verify(ctx context.Context, q VerifyRequest) (res *VerifyResult, err error) {
	defer recovered(&err)
	rep := q.Report
	var chosen []*model.Finding
	for i := range rep.Findings {
		f := &rep.Findings[i]
		if slices.Contains(q.Findings, f.ID) || len(q.Findings) == 0 && fixable(f) {
			chosen = append(chosen, f)
		}
	}
	for _, id := range q.Findings {
		if !slices.ContainsFunc(chosen, func(f *model.Finding) bool { return f.ID == id }) {
			return nil, ErrNoFinding
		}
	}
	own := strings.TrimSpace(q.CSS) != ""
	switch {
	case own && len(q.Findings) != 1:
		return nil, errors.New("your own CSS needs one finding to be measured on")
	case len(q.CSS) > maxCSS:
		return nil, fmt.Errorf("the CSS is longer than %d KB", maxCSS>>10)
	case len(q.Findings) == 1 && !own && !fixable(chosen[0]):
		return nil, FixError(chosen[0])
	}
	if !own {
		chosen = slices.DeleteFunc(chosen, func(f *model.Finding) bool { return !fixable(f) })
	}
	if len(chosen) == 0 {
		return &VerifyResult{}, nil
	}
	if strings.Contains(rep.Target.URL, "="+redactedMark) {
		return nil, errors.New("the URL of the target had a secret that is not stored: run the comparison again with --verify")
	}
	if err := ValidateURL(rep.Target.URL); err != nil {
		return nil, fmt.Errorf("target: %w", err)
	}
	o := rep.Options
	o.Target = q.Credentials
	if q.Limit > 0 {
		o.MaxVerify = q.Limit
	}
	if q.Budget > 0 {
		o.VerifyBudget = q.Budget
	}
	if err := ValidateOptions(o); err != nil {
		return nil, err
	}
	if o.Timeout < o.VerifyBudget+2*time.Minute { // the page has to load too
		o.Timeout = o.VerifyBudget + 2*time.Minute
	}
	if q.Progress == nil {
		q.Progress = func(int, int) {}
	}
	red := newRedactor(o)
	defer func() { err = red.error(err) }()

	release, err := e.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	runCtx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	defer func() { err = explainContext(ctx, runCtx, o.Timeout, err) }()

	br, err := e.launch(runCtx, o)
	if err != nil {
		return nil, fmt.Errorf("cannot start Chromium: %w", err)
	}
	defer br.Close()
	sess, err := br.Open(runCtx, rep.Target.URL, o, q.Credentials)
	if err != nil {
		return nil, fmt.Errorf("target: %w", err)
	}
	defer sess.Close()
	page, shot, err := sess.Capture(runCtx)
	if err != nil {
		return nil, fmt.Errorf("target: %w", err)
	}

	dpr := o.Viewport.DPR
	still := mergeRects(wholeTexts(page, page.Unstable))
	for _, r := range rep.Ignored {
		still = append(still, toTarget(r, rep.Bands)...)
	}
	for _, a := range rep.Unstable {
		if a.Side == "target" {
			still = append(still, a.Rect)
		}
	}
	v := e.verifier(q.Reference, sess, imaging.Options{
		Threshold: o.Threshold, AntiAliasing: o.AntiAliasing, MinRegionArea: o.MinRegionArea, Scale: dpr, Hints: bandHints(rep.Bands, dpr),
	}, rep.Ignored, still)
	v.cover(covers(rep.Unstable))
	size := q.Target.Bounds()
	if n := v.drift(q.Target, shot, size.Union(shot.Bounds())); float64(n) > changedSince*float64(size.Dx()*size.Dy()) {
		return nil, ErrTargetChanged
	}
	if err := v.begin(runCtx, shot); err != nil {
		return nil, fmt.Errorf("target: %w", err)
	}
	newTrial := func(f *model.Finding) *trial {
		return &trial{finding: f, area: newArea(f, rep.Regions, rep.Bands, dpr)}
	}
	res = &VerifyResult{}
	var ts []*trial
	for _, f := range chosen {
		t := newTrial(f)
		// The area can be small in a page that did not change as a whole.
		if n, all := v.changedIn(t, q.Target, shot); n > max(o.MinRegionArea, all/20) {
			if own || len(chosen) == 1 {
				return nil, ErrTargetChanged
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf("The fix of %s was not tried: that part of the target changed since the comparison.", f.ID))
			continue
		}
		ts = append(ts, t)
	}

	if own {
		o, err := v.apply(runCtx, ts[0], q.CSS, image.Rectangle{})
		if err != nil {
			return nil, err
		}
		if v.live != nil {
			v.undo = append(v.undo, v.live)
		}
		restored, noise, err := v.finish(runCtx)
		if err != nil {
			return nil, err
		}
		o.result.Restored = restored
		if noise != nil {
			v.distrust(ts[0], &o.result, noise)
		}
		o.result.Error = red.text(o.result.Error)
		res.Tried, res.Own = []string{ts[0].finding.ID}, &o.result
		if helps(o.result) {
			res.Improved = 1
		}
		return res, nil
	}

	var already []*trial
	if c := rep.CombinedFix; c != nil {
		for _, id := range c.Findings {
			for i := range rep.Findings {
				if f := &rep.Findings[i]; f.ID == id && fixable(f) && !slices.Contains(chosen, f) {
					already = append(already, newTrial(f))
				}
			}
		}
	}
	out, err := v.run(runCtx, ts, already, o.VerifyBudget, o.MaxVerify, q.Progress)
	if err != nil {
		return nil, err
	}
	rep.CombinedFix = out.combined
	res.Tried, res.Improved = out.tried, out.improved
	res.Warnings = append(res.Warnings, out.warnings...)
	rep.Warnings = append(slices.DeleteFunc(rep.Warnings, aboutVerification), res.Warnings...)
	noNulls(rep)
	red.report(rep)
	return res, nil
}

// aboutVerification finds the warnings that a new verification replaces.
func aboutVerification(s string) bool {
	return strings.Contains(s, " not tried: ") || strings.HasPrefix(s, "The target did not go back")
}
