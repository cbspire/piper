package match

import (
	"fmt"
	"reflect"
	"testing"

	. "github.com/cbspire/piper/internal/match/pagetest"
	"github.com/cbspire/piper/internal/model"
)

func TestAnchors(t *testing.T) {
	page := func(extra string, kids ...*El) *model.Page {
		return Page(append([]*El{E("section", "a", "", E("h2", "", "", T("Opening hours")), E("p", "", "", T("We open at nine")), E("p", "", "", T("Read more"))),
			E("div", "", "height: "+extra)}, kids...)...)
	}
	last := E("section", "b", "", E("h2", "", "", T("Where we are")), E("p", "", "", T("Read more")), Img("https://a.test/map.png", 300, 200))
	got := Anchors(page("10px", last), page("310px", last))
	if len(got) != 4 {
		t.Fatalf("%d anchors, want the four unique ones: %+v", len(got), got)
	}
	for i, a := range got {
		want := 0.0
		if i >= 2 {
			want = 300
		}
		if a.TgtY-a.RefY != want || a.H <= 0 {
			t.Errorf("anchor %d: %+v", i, a)
		}
		if i > 0 && (a.RefY < got[i-1].RefY || a.TgtY < got[i-1].TgtY) {
			t.Errorf("not in order: %+v", got)
		}
	}
	if !got[0].Section || got[3].Section {
		t.Errorf("sections: %+v", got)
	}
	for range 20 {
		if !reflect.DeepEqual(got, Anchors(page("10px", last), page("310px", last))) {
			t.Fatal("not the same every time")
		}
	}
	if Anchors(nil, page("1px")) != nil {
		t.Error("anchors without a page")
	}
}

func TestAnchorsThatCrossAreLeftOut(t *testing.T) {
	list := func(order ...int) *model.Page {
		var kids []*El
		for _, i := range order {
			kids = append(kids, E("p", "", "", T(fmt.Sprintf("Paragraph number %d", i))))
		}
		return Page(kids...)
	}
	if got := Anchors(list(0, 1, 2, 3, 4, 5), list(5, 0, 1, 2, 3, 4)); len(got) != 5 {
		t.Errorf("%+v", got)
	}
}

func BenchmarkAnchors5k(b *testing.B) {
	var kids []*El
	for i := range 2500 {
		kids = append(kids, E("p", "", "", T(fmt.Sprintf("Paragraph number %d", i))))
	}
	p := Page(kids...)
	for b.Loop() {
		Anchors(p, p)
	}
}
