package compact

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/store"
)

func fixed(id, status string) model.Finding {
	f := model.Finding{ID: id, Severity: model.SeverityLow, Category: model.CategoryColor, Fix: &model.Fix{CSS: id + "{}"}}
	if status != "" {
		f.Fix.Verification = &model.Verification{Status: status}
	}
	return f
}

func TestWrite(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, struct {
		A string `json:"a"`
	}{"<a>"}); err != nil || b.String() != `{"schema":"piper.compact/1","a":"<a>"}`+"\n" {
		t.Errorf("%q %v", b.String(), err)
	}
	b.Reset()
	if err := Write(&b, struct{}{}); err != nil || b.String() != `{"schema":"piper.compact/1"}`+"\n" {
		t.Errorf("%q %v", b.String(), err)
	}
}

func TestRemedies(t *testing.T) {
	rep := &model.Report{Findings: []model.Finding{
		fixed("f1", "resolved"), fixed("f2", "regressed"), fixed("f3", ""), fixed("f4", "improved"), fixed("f5", "failed"), fixed("f6", "unchanged"), {ID: "f7"},
	}, CombinedFix: &model.CombinedFix{CSS: "x{}", Findings: []string{"f4", "f1"}}}
	ids := func(q RemedyQuery) string {
		t.Helper()
		r, err := Remedies(rep, q)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, f := range r.Fixes {
			s = append(s, f.Finding)
		}
		return fmt.Sprint(strings.Join(s, " "), ", left out ", r.LeftOut)
	}
	for _, c := range []struct {
		q    RemedyQuery
		want string
	}{
		{RemedyQuery{Limit: 9}, "f1 f3 f4 f5, left out 2"}, // failed was not measured
		{RemedyQuery{Limit: 9, VerifiedOnly: true}, "f1 f4, left out 4"},
		{RemedyQuery{Limit: 1}, "f1, left out 5"},
		{RemedyQuery{Limit: 9, Finding: "f2"}, "f2, left out 0"},
	} {
		if got := ids(c.q); got != c.want {
			t.Errorf("%+v: %s, want %s", c.q, got, c.want)
		}
	}
	if _, err := Remedies(rep, RemedyQuery{Finding: "f7", Limit: 9}); !errors.Is(err, engine.ErrNoCSS) {
		t.Error(err)
	}
	if _, err := Remedies(rep, RemedyQuery{Finding: "f8", Limit: 9}); !errors.Is(err, engine.ErrNoFinding) {
		t.Error(err)
	}
	r, _ := Remedies(rep, RemedyQuery{Limit: 9})
	if css := r.CSS(); !strings.HasPrefix(css, "/* f4, improved */\nf4{}\n\n/* f1, resolved */") || !strings.Contains(css, "/* f3, not verified */") {
		t.Errorf("order of the stylesheet:\n%s", css)
	}
}

func TestLongTextIsCut(t *testing.T) {
	f := fixed("f1", "")
	f.Fix.CSS = strings.Repeat("é", 5000)
	rep := &model.Report{Findings: []model.Finding{f}}
	cut, _ := Remedies(rep, RemedyQuery{Limit: 1})
	whole, _ := Remedies(rep, RemedyQuery{Limit: 1, Whole: true})
	if !cut.Truncated || len(cut.Fixes[0].CSS) >= 10000 || whole.Fixes[0].CSS != f.Fix.CSS {
		t.Error("CSS was not cut, or cut when the whole was asked for")
	}
}

func TestListPages(t *testing.T) {
	rep := &model.Report{}
	for i := range 45 {
		rep.Findings = append(rep.Findings, model.Finding{ID: fmt.Sprint("f", i+1), Severity: model.SeverityLow})
	}
	seen := 0
	for offset := 0; ; {
		p := List(rep, Query{Offset: offset, Limit: 20})
		seen += len(p.Differences)
		if offset = p.NextOffset; offset == 0 {
			break
		}
	}
	if seen != 45 {
		t.Errorf("%d findings in all the pages", seen)
	}
}

// A fix that would change elements that are right is counted, never given.
func TestUnsafeFixes(t *testing.T) {
	f := fixed("f1", "resolved")
	f.Fix.Scope = &model.Scope{Matches: 40, Affected: 1, Note: "framework class"}
	ok := fixed("f2", "")
	ok.Fix.Scope = &model.Scope{Matches: 2, Affected: 2, Safe: true}
	rep := &model.Report{Findings: []model.Finding{f, ok}}
	if p := List(rep, Query{Fixable: true, Limit: 20}); p.Total != 1 || p.Differences[0].ID != "f2" {
		t.Errorf("fixable: %+v", p)
	}
	r, err := Remedies(rep, RemedyQuery{Limit: 9})
	if err != nil || len(r.Fixes) != 1 || r.Fixes[0].Finding != "f2" || r.Unsafe != 1 || strings.Contains(r.CSS(), "f1{}") {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := Remedies(rep, RemedyQuery{Finding: "f1", Limit: 9}); !errors.Is(err, engine.ErrNoCSS) || !strings.Contains(err.Error(), "40 elements and only 1") {
		t.Error(err)
	}
	if d, _ := Inspect(rep, "f1"); d.Proposed != nil || d.Fix != "unsafe" || d.Scope.Matches != 40 {
		t.Errorf("%+v", d)
	}
}

func TestWhatIsNotListed(t *testing.T) {
	rep := &model.Report{Suppressed: []model.Suppressed{{Reason: "a", By: "f1"}, {Reason: "b"}}, SuppressedAll: 9, Regions: make([]model.Region, 3)}
	if r := ListSuppressed(rep, 0, 1); r.Total != 9 || len(r.Suppressed) != 1 || r.NextOffset != 1 || !r.Truncated {
		t.Errorf("%+v", r)
	}
	if r := ListRegions(rep, 2, 5); r.Total != 3 || len(r.Regions) != 1 || r.NextOffset != 0 {
		t.Errorf("%+v", r)
	}
	if c := FromRecord(&store.Record{Summary: &model.Summary{Regions: 3}}); c.Regions != 3 {
		t.Errorf("%+v", c)
	}
}
