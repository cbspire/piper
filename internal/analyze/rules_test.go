package analyze

import (
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

func colourFinding(crumbs ...string) *model.Finding {
	f := &model.Finding{
		Target: &model.ElementRef{Selector: "#main > p", Breadcrumb: append([]string{"html", "body"}, crumbs...)},
		Styles: []model.StyleDiff{{Property: "color", Reference: "#222222", Target: "#ff0000"}},
		Cause:  model.Cause{Status: model.CauseProbable, Confidence: 0.8, Property: "color"},
		Fix:    &model.Fix{Selector: "#main > p", Declarations: []model.Declaration{{Property: "color", Value: "#222222", Previous: "#ff0000"}}},
	}
	f.Fix.CSS = render(f.Fix, false)
	return f
}

func TestAttachRules(t *testing.T) {
	f := colourFinding("main.page", "p.lead")
	f.Occurrences = []model.Occurrence{{Target: &model.ElementRef{Breadcrumb: []string{"html", "body", "main.page", "p.lead.big"}}}}
	AttachRules(f,
		[]model.Rule{{Selector: ".x", Property: "color", Value: "var(--ink)", Resolved: "#222", Active: true}},
		[]model.Rule{
			{Selector: "p", Property: "color", Value: "blue", Source: "https://a.test/css/site.css?v=2", Line: 3},
			{Selector: ".page .lead", Property: "color", Value: "var(--brand)", Resolved: "red", Active: true, Source: "https://a.test/css/site.css?v=2", Line: 12, Media: "(min-width: 600px)"},
			{Selector: ".page", Property: "margin", Value: "0", Active: true},
		})
	if f.Cause.Declaration != "site.css:12 @media (min-width: 600px) { .page .lead { color: var(--brand) } }" {
		t.Error(f.Cause.Declaration)
	}
	if f.Fix.Selector != ".page .lead" || f.Fix.Media != "(min-width: 600px)" || !strings.Contains(f.Fix.CSS, "color: #222;") || strings.Contains(f.Fix.CSS, "!important") {
		t.Errorf("%+v", f.Fix)
	}
	if !strings.Contains(f.Fix.Note, "--brand") || len(f.Cause.Rules) != 2 || len(f.Cause.Reference) != 1 {
		t.Errorf("%q %+v", f.Fix.Note, f.Cause)
	}
}

func TestAttachRulesKeepsTheElement(t *testing.T) {
	rule := func(sel string) []model.Rule {
		return []model.Rule{{Selector: sel, Property: "color", Value: "red", Active: true}}
	}
	f := colourFinding("main.page", "p.lead")
	f.Occurrences = []model.Occurrence{{Target: &model.ElementRef{Breadcrumb: []string{"html", "body", "p.other"}}}}
	AttachRules(f, nil, rule(".lead"))
	if f.Fix.Selector != "#main > p" {
		t.Error("the rule does not cover the other place:", f.Fix.Selector)
	}
	f = colourFinding("p")
	AttachRules(f, nil, rule("p"))
	if f.Fix.Selector != "#main > p" {
		t.Error("a rule for every paragraph is not safe:", f.Fix.Selector)
	}
	f = colourFinding("main#a", "p#b")
	f.Occurrences = []model.Occurrence{{Target: &model.ElementRef{Breadcrumb: []string{"p"}}}}
	AttachRules(f, nil, rule("#a #b.x"))
	if !strings.Contains(f.Fix.CSS, "!important") {
		t.Error("the fix cannot win:", f.Fix.CSS)
	}
	f = colourFinding("p.a")
	AttachRules(f, nil, rule("element.style"))
	if !strings.Contains(f.Fix.CSS, "!important") || !strings.Contains(f.Fix.Note, "style attribute") {
		t.Error(f.Fix.CSS, f.Fix.Note)
	}
	f = colourFinding("p.a")
	r := rule(".a")
	r[0].Important = true
	AttachRules(f, nil, r)
	if f.Fix.Selector != ".a" || !strings.Contains(f.Fix.CSS, "!important") {
		t.Error(f.Fix.CSS)
	}
	f = colourFinding("p.a")
	r = rule("body")
	r[0].Inherited = "body"
	AttachRules(f, nil, r)
	if f.Fix.Selector != "#main > p" || strings.Contains(f.Fix.CSS, "!important") || !strings.Contains(strings.Join(f.Cause.Evidence, " "), "inherited from body") {
		t.Errorf("%+v", f)
	}
	f = colourFinding("p.a")
	AttachRules(f, nil, nil)
	if f.Fix == nil || f.Cause.Declaration != "" {
		t.Errorf("%+v", f)
	}
}

func TestShorthandsAndUnits(t *testing.T) {
	f := &model.Finding{
		Target: &model.ElementRef{Breadcrumb: []string{"div.card"}}, Cause: model.Cause{Property: "padding-left"},
		Fix: &model.Fix{Selector: "div", Declarations: []model.Declaration{{Property: "padding-left", Value: "16px", Previous: "24px"}, {Property: "font-size", Value: "32px", Previous: "24px"}}},
	}
	AttachRules(f, []model.Rule{{Selector: "h1", Property: "font-size", Value: "2rem", Active: true}},
		[]model.Rule{{Selector: ".card", Property: "padding", Value: "24px", Active: true}, {Selector: ".card", Property: "font-size", Value: "1.5rem", Active: true}})
	if f.Fix.Selector != ".card" || f.Fix.Declarations[0].Value != "16px" || f.Fix.Declarations[1].Value != "2rem" {
		t.Errorf("%+v", f.Fix)
	}
}

func TestApplyVerification(t *testing.T) {
	for _, c := range []struct {
		v      model.Verification
		status model.CauseStatus
		lo, hi float64
	}{
		{model.Verification{Status: "resolved", BeforePixels: 100, AfterPixels: 1, Improvement: 0.99}, model.CauseConfirmed, 0.95, 1},
		{model.Verification{Status: "improved", BeforePixels: 100, AfterPixels: 15, Improvement: 0.85}, model.CauseConfirmed, 0.9, 1},
		{model.Verification{Status: "improved", BeforePixels: 100, AfterPixels: 60, Improvement: 0.4}, model.CauseProbable, 0.8, 0.9},
		{model.Verification{Status: "resolved", BeforePixels: 0, AfterPixels: 0, Improvement: 1}, model.CauseProbable, 0, 0.9},
		{model.Verification{Status: "unchanged", BeforePixels: 100, AfterPixels: 100}, model.CauseProbable, 0, 0.35},
		{model.Verification{Status: "regressed", BeforePixels: 100, AfterPixels: 300, Improvement: -2}, model.CauseProbable, 0, 0.2},
		{model.Verification{Status: "failed", Error: "no page"}, model.CauseProbable, 0.8, 0.8},
	} {
		f := colourFinding("p")
		ApplyVerification(f, c.v)
		if f.Cause.Status != c.status || f.Cause.Confidence < c.lo || f.Cause.Confidence > c.hi || f.Fix.Verification == nil || len(f.Cause.Evidence) != 1 {
			t.Errorf("%s: %+v", c.v.Status, f.Cause)
		}
		ApplyVerification(f, c.v)
		if len(f.Cause.Evidence) != 1 {
			t.Error("evidence of old verifications is kept")
		}
	}
	f := colourFinding("p")
	ApplyVerification(f, model.Verification{Status: "resolved", BeforePixels: 10, Improvement: 1})
	ApplyVerification(f, model.Verification{Status: "unchanged", BeforePixels: 10, AfterPixels: 10})
	if f.Cause.Status != model.CauseProbable {
		t.Error("still confirmed after a fix without effect")
	}
}

func TestSpecificityAndMatching(t *testing.T) {
	for sel, want := range map[string]int{
		"p": 1, ".a": 100, "#a": 10000, "ul li.a": 102, "a:hover": 101, "p::before": 2, ".a, #b": 10000, ":where(#x) p": 1, ":not(.a) b": 101,
		"*": 0, "[type=text]": 100, `.md\:w-1\/2`: 100, "div > .a + h1": 102,
	} {
		if got := specificity(sel); got != want {
			t.Errorf("%s = %d, want %d", sel, got, want)
		}
	}
	crumbs := []string{"html", "body.dark", "main#m", "ul.list.big", "li.item"}
	for sel, want := range map[string]bool{
		"li": true, ".list .item": true, ".list > li": true, "main > li": false, "#m li.item": true, ".big li, h1": true, "body > .item": false,
		".dark main > ul > li": true, "li:hover": false, ".ite": false, "p": false, "*": true,
	} {
		if got := matchesCrumbs(sel, crumbs); got != want {
			t.Errorf("%s = %v", sel, got)
		}
	}
}
