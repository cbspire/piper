package remediate

import (
	"slices"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
)

func at(from, to int, by string, f *model.Finding) defect {
	return defect{rows: [2]int{from, to}, by: by, find: f}
}

// A fix that another rule overrides is tried with !important, and one that the
// browser drops is not measured at all.
func TestFixWithoutEffect(t *testing.T) {
	weak, dropped := safe(".w", ".w {\n  width: 1px;\n}"), safe(".d", ".d {\n  padding-top: -6px;\n}")
	lab := &fakeLab{
		pages: []fakePage{{defects: []defect{at(0, 20, "width: 1px !important;", finding("w", 1, weak)), at(30, 60, "never", finding("d", 1, dropped))}}},
		probe: func(_ int, css string, f *model.Fix) *engine.Probe {
			if strings.Contains(f.CSS, "width: 1px !important") {
				return &engine.Probe{Touched: 1, Right: 1, Seen: true}
			}
			return &engine.Probe{}
		},
	}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "ok .w {\n  width: 1px !important;\n}")
	if len(log.Skipped) != 1 || log.Skipped[0].Class != ClassNoEffect || log.Skipped[0].CSS != dropped.CSS {
		t.Errorf("%+v", log.Skipped)
	}
}

func TestInvisibleFixTakesNoIteration(t *testing.T) {
	f := safe(".h", ".h { display: flex; }")
	lab := &fakeLab{
		pages: []fakePage{{defects: []defect{at(0, 20, "never", finding("h", 1, f))}}},
		probe: func(int, string, *model.Fix) *engine.Probe { return &engine.Probe{Touched: 4, Right: 4} },
	}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log)
	if len(log.Skipped) != 1 || log.Skipped[0].Class != ClassInvisible {
		t.Errorf("%+v", log.Skipped)
	}
}

// What breaks elements that are right on another page is seen without pixels,
// and is kept where it breaks nothing.
func TestConflictIsFoundBeforeATrial(t *testing.T) {
	f := safe(".c", ".c { color: red; }")
	lab := &fakeLab{
		pages: []fakePage{{defects: []defect{at(0, 20, ".c", finding("c", 1, f))}}, {}},
		probe: func(view int, _ string, f *model.Fix) *engine.Probe {
			if view == 1 && f.Media == "" {
				return &engine.Probe{Touched: 3, Broken: 3, Seen: true, Example: "color on .c"}
			}
			return &engine.Probe{Touched: 1 - view, Right: 1 - view, Seen: view == 0}
		},
	}
	log := runLoop(t, lab, pagesOf(1, model.Mobile, model.Desktop), 0)
	expect(t, log, "ok @media (max-width: 767px) {\n  .c { color: red; }\n}")
	if len(log.Skipped) != 1 || log.Skipped[0].Class != ClassConflict || !strings.Contains(log.Skipped[0].Reason, "color on .c") {
		t.Errorf("%+v", log.Skipped)
	}
	if len(log.Iterations[0].Pages) != 1 {
		t.Error("a page where nothing changes was measured")
	}

	log = runLoop(t, lab, pagesOf(2), 0) // the same width on both: no media query tells them apart
	expect(t, log)
}

// A correct fix moves what is still different to new places.
func TestDifferencesThatOnlyMoved(t *testing.T) {
	f := safe(".m", ".m { margin-top: 0px; }")
	run := func(right, broken int, harmed [2]int) *Log {
		lab := &fakeLab{
			pages: []fakePage{{defects: []defect{at(0, 40, ".m", finding("m", 1, f))}, harms: []harm{{rows: harmed, css: ".m"}}}},
			probe: func(int, string, *model.Fix) *engine.Probe {
				return &engine.Probe{Touched: 1, Right: right, Seen: true}
			},
			judge: func(_ int, _ *engine.LabState, places []model.Rect) engine.Verdict {
				if len(places) == 0 {
					return engine.Verdict{}
				}
				return engine.Verdict{Broken: broken, Example: "p has 90 changed pixels and had 0"}
			},
		}
		return runLoop(t, lab, pagesOf(1), 0)
	}
	log := run(1, 0, [2]int{60, 70})
	expect(t, log, "ok "+f.CSS)
	if !log.Improved || !log.Valid || len(log.Iterations[0].Evidence) == 0 {
		t.Errorf("%+v", log)
	}
	log = run(1, 1, [2]int{60, 70}) // an element that was right is not any more
	expect(t, log, "no "+f.CSS)
	if it := log.Iterations[0]; it.Class != ClassElsewhere || !slices.ContainsFunc(it.Evidence, func(s string) bool { return strings.Contains(s, "had 0") }) {
		t.Errorf("%+v", it)
	}
	expect(t, run(1, 0, [2]int{60, 90}), "no "+f.CSS) // too many, whatever they are
}

// Two fixes that are refused alone and right together.
func TestIncompleteFixesAreJoined(t *testing.T) {
	pair := func(crumbs []string) *Log {
		a, b := finding("a", 1, safe(".a", ".a { width: 1px; }")), finding("b", 1, safe(".b", ".b { gap: 2px; }"))
		a.Target.Breadcrumb, b.Target.Breadcrumb = []string{"body", "main", "section", "div"}, crumbs
		lab := &fakeLab{
			pages: []fakePage{{
				defects: []defect{{rows: [2]int{0, 30}, by: ".a", after: ".b", find: a}, {rows: [2]int{40, 60}, by: ".b", after: ".a", find: b}},
				harms:   []harm{{rows: [2]int{70, 75}, css: ".a", not: ".b"}, {rows: [2]int{70, 75}, css: ".b", not: ".a"}},
			}},
			probe: func(int, string, *model.Fix) *engine.Probe { return &engine.Probe{Touched: 1, Right: 1, Seen: true} },
			judge: func(int, *engine.LabState, []model.Rect) engine.Verdict {
				return engine.Verdict{OwnBefore: 100, OwnAfter: 10}
			},
		}
		return runLoop(t, lab, pagesOf(1), 0)
	}
	log := pair([]string{"body", "main", "section", "p"})
	expect(t, log, "no .a { width: 1px; }", "no .b { gap: 2px; }", "ok .a { width: 1px; }\n.b { gap: 2px; }")
	if it := log.Iterations; it[0].Class != ClassPartial || it[1].Class != ClassPartial || len(it[2].Bundle) != 2 || log.After != 1 {
		t.Errorf("%+v", log)
	}
	// Another part of the page has nothing to do with it.
	expect(t, pair([]string{"body", "footer", "div", "div", "p"}), "no .a { width: 1px; }", "no .b { gap: 2px; }")
}

// The alternatives of a cause that failed wait for the causes that were not
// tried yet.
func TestAlternativesWait(t *testing.T) {
	large := finding("large", 1, safe(".x", ".x { width: 1px; }"), safe(".y", ".y { width: 1px; }"), safe(".z", ".z { width: 1px; }"))
	small := finding("small", 1, safe(".s", ".s { width: 1px; }"))
	lab := &fakeLab{pages: []fakePage{{defects: []defect{at(0, 30, ".z", large), at(40, 60, ".s", small)}}}}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "no .x { width: 1px; }", "ok .s { width: 1px; }", "no .y { width: 1px; }", "ok .z { width: 1px; }")
}

// The same fix is not measured again on a page that did not change.
func TestNoRetryUnderTheSameConditions(t *testing.T) {
	lab := &fakeLab{pages: []fakePage{
		{defects: []defect{at(0, 30, "never", finding("a", 1, safe(".a", ".a { width: 1px; }")))}},
		{defects: []defect{at(0, 20, ".b", finding("b", 1, safe(".b", ".b { width: 1px; }")))}},
	}}
	expect(t, runLoop(t, lab, pagesOf(2), 0), "no .a { width: 1px; }", "ok .b { width: 1px; }")
}

// What is invisible now can matter once the patch it depends on is there.
func TestRefusedFixIsReadAgain(t *testing.T) {
	align, flex := safe(".i", ".i { align-items: center; }"), safe(".i", ".i { display: flex; }")
	lab := &fakeLab{
		pages: []fakePage{{defects: []defect{
			{rows: [2]int{0, 40}, by: "align-items", after: "display: flex", find: finding("align", 1, align)},
			at(50, 60, "display: flex", finding("flex", 1, flex)),
		}}},
		probe: func(_ int, css string, f *model.Fix) *engine.Probe {
			return &engine.Probe{Touched: 1, Right: 1, Seen: f.CSS == flex.CSS || strings.Contains(css, "display: flex")}
		},
	}
	log := runLoop(t, lab, pagesOf(1), 0)
	expect(t, log, "ok "+flex.CSS, "ok "+align.CSS)
	if len(log.Skipped) != 0 || log.After != 1 {
		t.Errorf("%+v", log)
	}
}

func TestForced(t *testing.T) {
	f := safe(".a", "@media (max-width: 9px) {\n  .a {\n    background: url(\"data:a;b\");\n    color: red !important;\n  }\n}")
	want := "@media (max-width: 9px) {\n  .a {\n    background: url(\"data:a;b\") !important;\n    color: red !important;\n  }\n}"
	if got := forced(&f).CSS; got != want {
		t.Error(got)
	}
}
