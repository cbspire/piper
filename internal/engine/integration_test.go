package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/fixtures"
	"github.com/cbspire/piper/internal/model"
)

// TestFixtures runs the whole pipeline in Chromium on every pair of pages and
// checks that it finds the cause that the pair was made with.
func TestFixtures(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	base, stop := fixtures.Serve()
	defer stop()
	e := New(Config{Concurrency: 3, AllowInternal: []string{strings.TrimPrefix(base, "http://")}, Version: "test"})

	t.Run("cases", func(t *testing.T) { // waits for the parallel ones before the server stops
		for _, c := range fixtures.Cases() {
			t.Run(c.Name, func(t *testing.T) {
				t.Parallel()
				if c.Expect.MobileOnly {
					if rep := compareCase(t, e, base, c, model.Desktop); !rep.Summary.Identical {
						t.Errorf("desktop is not identical: %s", describe(rep))
					}
					checkCase(t, c, compareCase(t, e, base, c, model.Mobile))
					return
				}
				checkCase(t, c, compareCase(t, e, base, c, model.Desktop))
			})
		}
	})
}

// TestVerifyInANewSession tries fixes on a report that is already finished, as
// the web interface and the agents do.
func TestVerifyInANewSession(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	base, stop := fixtures.Serve()
	defer stop()
	e := New(Config{AllowInternal: []string{strings.TrimPrefix(base, "http://")}})
	c := fixtures.Get("color")
	o := model.DefaultOptions()
	res, err := e.Compare(context.Background(), Request{Reference: base + c.Reference, Target: base + c.Target, Options: o})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Report
	if len(rep.Findings) == 0 || rep.Findings[0].Cause.Status == model.CauseConfirmed || rep.CombinedFix != nil {
		t.Fatalf("nothing to verify, or confirmed without a measure: %s", describe(rep))
	}
	q := VerifyRequest{Report: rep, Reference: res.Images[model.ArtifactReference], Target: res.Images[model.ArtifactTarget], Findings: []string{rep.Findings[0].ID}}
	for css, want := range map[string]string{
		c.Expect.Fix: "resolved", ".nothing { color: red }": "unchanged", "body { background: black !important }": "regressed",
	} {
		q.CSS = css
		v, err := e.Verify(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if v.Own.Status != want || !v.Own.Restored {
			t.Errorf("%q: %+v, want %s", css, v.Own, want)
		}
	}
	q.CSS, q.Findings = "", nil
	v, err := e.Verify(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if f := rep.Findings[0]; v.Improved != 1 || f.Fix.Verification.Status != "resolved" || f.Cause.Status != model.CauseConfirmed || rep.CombinedFix == nil || rep.CombinedFix.AfterPixels != 0 {
		t.Errorf("%+v %s", v, describe(rep))
	}
	q.Target = res.Images[model.ArtifactReference] // as if the target had been corrected
	if _, err := e.Verify(context.Background(), q); !errors.Is(err, ErrTargetChanged) {
		t.Errorf("another target: %v", err)
	}
}

// TestSamePagesSameReport compares pages that do not change twice: only the
// identifiers and the times can be different.
func TestSamePagesSameReport(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	base, stop := fixtures.Serve()
	defer stop()
	e := New(Config{Concurrency: 3, AllowInternal: []string{strings.TrimPrefix(base, "http://")}})
	t.Run("cases", func(t *testing.T) {
		for _, name := range []string{"dynamic", "parent-shift", "repeated-components", "fix-verification"} {
			c := fixtures.Get(name)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				first, second := timeless(t, compareCase(t, e, base, c, model.Desktop)), timeless(t, compareCase(t, e, base, c, model.Desktop))
				if first != second {
					a, b := strings.Split(first, "\n"), strings.Split(second, "\n")
					for i := range min(len(a), len(b)) {
						if a[i] != b[i] {
							t.Fatalf("line %d:\n%s\n%s", i, a[i], b[i])
						}
					}
					t.Fatal("one report is longer")
				}
			})
		}
	})
}

func timeless(t *testing.T, r *model.Report) string {
	t.Helper()
	r.ID, r.Group, r.CreatedAt, r.Duration = "", "", time.Time{}, 0
	r.Reference.CapturedAt, r.Target.CapturedAt = time.Time{}, time.Time{}
	for i := range r.Findings {
		f := &r.Findings[i]
		fixes := []*model.Fix{f.Fix}
		for j := range f.Alternatives {
			fixes = append(fixes, &f.Alternatives[j])
		}
		for _, x := range fixes {
			if x != nil && x.Verification != nil {
				x.Verification.VerifiedAt = time.Time{}
			}
		}
	}
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func compareCase(t *testing.T, e *Engine, base string, c fixtures.Case, v model.Viewport) *model.Report {
	t.Helper()
	o := model.DefaultOptions()
	o.Viewport, o.Verify = v, true
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := e.Compare(ctx, Request{Reference: base + c.Reference, Target: base + c.Target, Options: o})
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("PIPER_TEST_VERBOSE") != "" {
		t.Log(describe(res.Report))
	}
	last := model.Band{ReferenceY: -1, TargetY: -1}
	for _, b := range res.Report.Bands { // the views rely on the page order
		if b.ReferenceY >= 0 && b.ReferenceY < last.ReferenceY || b.TargetY >= 0 && b.TargetY < last.TargetY {
			t.Errorf("bands out of order: %v", res.Report.Bands)
		}
		last = model.Band{ReferenceY: max(last.ReferenceY, b.ReferenceY), TargetY: max(last.TargetY, b.TargetY)}
	}
	return res.Report
}

func checkCase(t *testing.T, c fixtures.Case, rep *model.Report) {
	t.Helper()
	t.Log(describe(rep))
	x := c.Expect
	if x.Unstable != "" && !hasWarning(rep, "changing between two captures") {
		t.Errorf("no warning about the unstable area: %v", rep.Warnings)
	}
	if x.Same {
		if !rep.Summary.Identical || len(rep.Findings) != 0 {
			t.Errorf("not identical: %s", describe(rep))
		}
		return
	}
	if rep.Summary.Identical || len(rep.Findings) == 0 {
		t.Fatalf("nothing found: %s", describe(rep))
	}
	for _, w := range rep.Warnings {
		if strings.Contains(w, "could not") {
			t.Errorf("warning: %s", w)
		}
	}
	f := expectedFinding(x, rep)
	if f == nil {
		t.Fatalf("no finding for %s %s %s: %s", x.Category, x.Selector, x.Property, describe(rep))
	}
	checkOrder(t, x, rep, f)
	if x.Repeated > 1 && len(f.Occurrences)+1 != x.Repeated {
		t.Errorf("%d occurrences, want %d", len(f.Occurrences)+1, x.Repeated)
	}
	if x.Moved > 0 && f.Cascaded == 0 {
		t.Errorf("the displaced elements are not attributed to the cause")
	}
	for _, other := range rep.Findings {
		if other.Fix != nil && other.Fix.Scope == nil {
			t.Errorf("%s: the scope of the fix was not checked", other.ID)
		}
		if v := verificationOf(&other); v != nil {
			if !v.Restored {
				t.Errorf("%s: the page was not restored", other.ID)
			}
			confirmed := other.Cause.Status == model.CauseConfirmed
			if v.Status == "resolved" && !confirmed || confirmed && v.Status != "resolved" && v.Status != "improved" {
				t.Errorf("%s: %s with a fix that measured %s", other.ID, other.Cause.Status, v.Status)
			}
		} else if other.Cause.Status == model.CauseConfirmed {
			t.Errorf("%s: confirmed without a measure", other.ID)
		}
	}
	if x.Fix == "" {
		return
	}
	v := verificationOf(f)
	if v == nil {
		t.Fatalf("the fix was not tried: %s", describe(rep))
	}
	if v.Status != "resolved" || v.AfterPixels >= v.BeforePixels || f.Cause.Status != model.CauseConfirmed {
		t.Errorf("the fix did not resolve it: %s", describe(rep))
	}
}

// checkOrder checks what the report puts first, leaves out and proposes.
func checkOrder(t *testing.T, x fixtures.Expect, rep *model.Report, f *model.Finding) {
	t.Helper()
	if !strings.Contains(f.Title, x.Title) {
		t.Errorf("%q does not say %q", f.Title, x.Title)
	}
	if x.First && f.ID != rep.Findings[0].ID {
		t.Errorf("%s is not the first finding: %s", f.ID, describe(rep))
	}
	if x.Findings > 0 && len(rep.Findings) != x.Findings {
		t.Errorf("%d findings, want %d: %s", len(rep.Findings), x.Findings, describe(rep))
	}
	if f.Impact < x.MinImpact {
		t.Errorf("impact %d, want at least %d: %s", f.Impact, x.MinImpact, describe(rep))
	}
	if x.Suppressed != "" && !slices.ContainsFunc(rep.Suppressed, func(s model.Suppressed) bool {
		return s.Element != nil && strings.Contains(s.Element.Selector+s.Element.HTML, strings.TrimPrefix(x.Suppressed, "."))
	}) {
		t.Errorf("%s is not suppressed: %+v", x.Suppressed, rep.Suppressed)
	}
	if x.Writes != "" && (f.Fix == nil || !slices.ContainsFunc(f.Fix.Declarations, func(d model.Declaration) bool { return d.Value == x.Writes })) {
		t.Errorf("the fix does not say %s: %+v", x.Writes, f.Fix)
	}
	for _, other := range rep.Findings {
		if x.Never != "" && mentionsProperty(&other, x.Never) {
			t.Errorf("%s is about %s: %s", other.ID, x.Never, describe(rep))
		}
	}
}

func verificationOf(f *model.Finding) *model.Verification {
	if f.Fix == nil {
		return nil
	}
	return f.Fix.Verification
}

// expectedFinding looks for the category, the responsible element and the
// property that the fixture was made with.
func expectedFinding(x fixtures.Expect, rep *model.Report) *model.Finding {
	for i := range rep.Findings {
		f := &rep.Findings[i]
		if x.Category != "" && string(f.Category) != x.Category {
			continue
		}
		if x.Property != "" && !mentionsProperty(f, x.Property) || !mentionsElement(f, x.Selector) {
			continue
		}
		return f
	}
	return nil
}

// mentionsElement compares the last part of the selector: the report has its
// own unique selectors for the same elements.
func mentionsElement(f *model.Finding, selector string) bool {
	last := selector[strings.LastIndex(selector, " ")+1:]
	all := f.Cause.Selector
	if f.Fix != nil {
		all += " " + f.Fix.Selector
	}
	for _, e := range []*model.ElementRef{f.Reference, f.Target} {
		if e != nil {
			all += " " + e.Selector + " " + e.HTML
		}
	}
	return strings.Contains(all, last) || strings.Contains(all, `class="`+strings.TrimPrefix(last, ".")+`"`)
}

// mentionsProperty accepts the property in the cause, in the differences or in
// the fix.
func mentionsProperty(f *model.Finding, property string) bool {
	if f.Cause.Property == property {
		return true
	}
	for _, d := range f.Styles {
		if d.Property == property {
			return true
		}
	}
	if f.Fix != nil {
		for _, d := range f.Fix.Declarations {
			// A longhand can be fixed with its shorthand.
			if d.Property == property || strings.HasPrefix(property, d.Property+"-") {
				return true
			}
		}
	}
	return false
}

func describe(rep *model.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d changed pixels, %d regions, warnings %q", rep.Summary.ChangedPixels, len(rep.Regions), rep.Warnings)
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "\n  %s [%s] %s | cause %s: %s %s | %s | impact %d, +%d occurrences, %d cascaded, regions %v", f.ID, f.Category, f.Title,
			f.Cause.Status, f.Cause.Selector, f.Cause.Property, f.Cause.Declaration, f.Impact, len(f.Occurrences), f.Cascaded, f.Regions)
		if f.Fix != nil {
			fmt.Fprintf(&b, "\n     fix %q", f.Fix.CSS)
			if v := f.Fix.Verification; v != nil {
				fmt.Fprintf(&b, " -> %s, area %d to %d, page %d to %d, restored %v %s", v.Status, v.BeforePixels, v.AfterPixels, v.PageBefore, v.PageAfter, v.Restored, v.Error)
			}
		}
	}
	return b.String()
}
