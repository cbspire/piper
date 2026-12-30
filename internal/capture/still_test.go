package capture

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

const stillPage = `<!doctype html><style>
	body{margin:0;color:#123} header{position:fixed;top:0;left:0;right:0;height:40px;background:#eee}
	.row{display:flex;gap:7px;margin:60px 10px} .card{width:150px;height:90px;background:#fed;position:relative;overflow:hidden}
	.card b{position:absolute;right:-20px;bottom:-10px;width:60px;height:50px;background:#c00} p{width:180px;line-height:20px}
	.over{margin-top:-30px;height:50px;background:#0c0} footer{height:900px}
	</style><header id=head>Head <a href=#>link</a></header>
	<div class=row><div class=card id=one>One<b></b></div><div class=card>Two<b></b></div></div>
	<p id=text>Some words that <em id=em>take more than one line</em> and go on after it.</p><div class=over></div>
	<footer><span id=foot>Foot</span></footer>`

// A page that is closed gives the answers of the open one.
func TestStill(t *testing.T) {
	t.Parallel()
	s := openHTML(t, stillPage, quick())
	p, _ := capturePage(t, s)
	var points []Point
	for y := 1.3; y < p.Height; y += 11 {
		for x := 1.7; x < 420; x += 9 {
			points = append(points, Point{x, y})
		}
	}
	one, em := byID(t, p, "one").BackendID, byID(t, p, "em").BackendID
	still, err := s.Still(t.Context(), []int64{one})
	if err != nil {
		t.Fatal(err)
	}
	live, err := s.HitTest(t.Context(), points)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := still.HitTest(t.Context(), points)
	if err != nil {
		t.Fatal(err)
	}
	wrong := 0
	for i := range points {
		if !reflect.DeepEqual(live[i], kept[i]) {
			wrong++
			t.Logf("at %v: %v instead of %v", points[i], kept[i], live[i])
		}
	}
	if wrong > len(points)/200 {
		t.Errorf("%d of %d points are different", wrong, len(points))
	}

	props := []string{"color", "width", "background-color", "margin-top"}
	same := func(id int64) {
		t.Helper()
		want, err := s.Rules(t.Context(), id, props)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := still.Rules(t.Context(), id, props); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("the rules are %+v, %v instead of %+v", got, err, want)
		}
	}
	same(one)
	if _, err := still.Rules(t.Context(), em, props); !errors.Is(err, ErrNotKept) {
		t.Errorf("the rules of a node that was not kept: %v", err)
	}
	again := openHTML(t, stillPage, quick())
	if err := still.Learn(t.Context(), again, []int64{em}); err != nil {
		t.Fatal(err)
	}
	got, err := still.Rules(t.Context(), em, props)
	want, _ := s.Rules(t.Context(), em, props)
	for _, l := range [][]model.Rule{got, want} {
		for i := range l {
			l[i].Source = "" // the two pages have two addresses
		}
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("the rules of another visit are %+v, %v instead of %+v", got, err, want)
	}

	// An element at the same place that looks different is another one.
	foot := byID(t, p, "foot").BackendID
	other := openHTML(t, strings.Replace(stillPage, "<span id=foot>", "<span id=foot style=color:red>", 1), quick())
	if err := still.Learn(t.Context(), other, []int64{foot}); err != nil {
		t.Fatal(err)
	}
	if _, err := still.Rules(t.Context(), foot, props); !errors.Is(err, ErrNotKept) {
		t.Errorf("the rules of another element were taken: %v", err)
	}
}
