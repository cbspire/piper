package engine

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/model"
)

// shuffling serves a page with other related links on every request. The only
// difference between /reference and /target is the colour of the button. What a
// visit gets depends on the seed, the side and how often that side was visited,
// not on which request arrives first.
func shuffling(t *testing.T, heights bool, seed uint64) (base string) {
	words := strings.Fields("Amber Birch Cedar Dahlia Elder Fennel Ginger Hazel Iris Juniper")
	t.Logf("seed %d: the reference gets the variants %v, the target %v", seed, variants(seed)[0], variants(seed)[1])
	var visits [2]atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		colour := map[string]string{"/reference": "#0b69a3", "/target": "#b3261e"}[r.URL.Path]
		if colour == "" {
			http.NotFound(w, r)
			return
		}
		side := 0
		if r.URL.Path == "/target" {
			side = 1
		}
		order := variants(seed)[side]
		n := order[int(visits[side].Add(1)-1)%len(order)]
		if v, err := strconv.Atoi(r.URL.Query().Get("variant")); err == nil {
			n = v
		}
		links, count := "", 5
		if heights {
			count = 3 + n%4
		}
		for i := range count {
			word := words[(n*3+i*7)%len(words)]
			links += fmt.Sprintf(`<li class=item><a href="/%s">%s and other plants of number %d</a></li>`, word, word, n*(i+1))
		}
		fmt.Fprintf(w, `<!doctype html><meta charset=utf-8><title>Plants</title>
<style>body{margin:0;font:16px/24px sans-serif}main{padding:20px}.item{padding:6px 0;border-bottom:1px solid #ccc}ul{margin:0;padding:0;list-style:none}
.links{width:400px;padding:16px;background:#f3f1ea}.buy{display:inline-block;margin:40px 0;padding:12px 40px;color:#fff;background:%s}p{max-width:600px}footer{height:700px;background:#e4ebe2}</style>
<main><h1>A garden for every season</h1><p>Plants grown slowly, in soil that was never sprayed, and sent in paper.</p>
<section class=links><h2>Related</h2><ul class=related>%s</ul></section>
<a class=buy href="#buy">Order a box</a>
<h2>How it works</h2><p>Choose the size of the box, tell us how much light there is, and wait for spring.</p>
<p>Every box has a leaflet about watering, and a number to call when something goes wrong.</p></main><footer>Open all year</footer>`, colour, links)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// variants deals the numbers from 1 to 20 to the two sides, so that no visit
// ever repeats another one: every word and every height comes up among them.
func variants(seed uint64) (sides [2][]int) {
	for i, n := range rand.New(rand.NewPCG(seed, 0)).Perm(20) {
		sides[i%2] = append(sides[i%2], n+1)
	}
	return sides
}

func TestContentThatChangesBetweenVisits(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a browser")
	}
	if _, err := capture.FindChromium(""); err != nil {
		t.Skip(err)
	}
	// With this seed the target of both checks has one link more than the
	// reference, which once left the button and the space below it in a band
	// that started too late.
	seed := uint64(35)
	if v, err := strconv.ParseUint(os.Getenv("PIPER_SEED"), 10, 64); err == nil {
		seed = v
	}
	for _, heights := range []bool{false, true} {
		t.Run(fmt.Sprint("heights ", heights), func(t *testing.T) {
			base := shuffling(t, heights, seed)
			e := New(Config{Concurrency: 1, AllowInternal: []string{strings.TrimPrefix(base, "http://")}})
			o := model.DefaultOptions()
			o.Verify = true
			run := func(check bool) *Result {
				t.Helper()
				o.CheckStability = check
				res, err := e.Compare(context.Background(), Request{Reference: base + "/reference", Target: base + "/target", Options: o})
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			if n := len(run(false).Report.Findings); n < 2 {
				t.Errorf("%d findings without the check: the page proves nothing", n)
			}
			var reports []string
			for range 2 {
				res := run(true)
				rep := res.Report
				if len(rep.Findings) != 1 || rep.Findings[0].Cause.Property != "background-color" || rep.Findings[0].Cause.Status != model.CauseConfirmed || rep.CombinedFix.AfterPixels != 0 {
					t.Errorf("want only the button: %s", describe(rep))
				}
				sides := ""
				for _, a := range rep.Unstable {
					sides += a.Side + " " + a.Selector + " " + a.Reason + "; "
				}
				if strings.Count(sides, reasonVisits) != 2 || strings.Count(sides, "ul") != 2 || !hasWarning(rep, "changes between visits") {
					t.Errorf("areas %s, warnings %q", sides, rep.Warnings)
				}
				reports = append(reports, timeless(t, rep))
				if !heights { // the page of a new visit still is the one that was compared
					q := VerifyRequest{Report: rep, Reference: res.Images[model.ArtifactReference], Target: res.Images[model.ArtifactTarget]}
					if v, err := e.Verify(context.Background(), q); err != nil || v.Improved != 1 {
						t.Errorf("verify later: %+v %v", v, err)
					}
				}
			}
			if heights { // every visit has another height, and so do the positions
				return
			}
			if a, b := strings.Split(reports[0], "\n"), strings.Split(reports[1], "\n"); reports[0] != reports[1] {
				for i := range min(len(a), len(b)) {
					if a[i] != b[i] {
						t.Errorf("line %d: %s, %s", i, a[i], b[i])
					}
				}
				t.Fatal("not one report is longer")
			}
		})
	}
}

// tree makes a page from nested lists: a string is a text, the first one of a
// list is "tag.class".
func tree(p *model.Page, parent int, v []any, y *float64) {
	tag, class, _ := strings.Cut(v[0].(string), ".")
	i := len(p.Nodes)
	add := func(n model.Node, parent int) int {
		n.Parent, n.Visible = parent, true
		p.Nodes = append(p.Nodes, n)
		k := len(p.Nodes) - 1
		if parent >= 0 {
			p.Nodes[parent].Children = append(p.Nodes[parent].Children, k)
		}
		return k
	}
	add(model.Node{Kind: model.KindElement, Tag: tag, Attrs: map[string]string{"class": class}, Selector: tag + "." + class}, parent)
	top := *y
	for _, c := range v[1:] {
		if s, ok := c.(string); ok {
			add(model.Node{Kind: model.KindText, Text: s, Rect: model.Rect{Y: *y, W: 100, H: 10}}, i)
			*y += 10
		} else {
			tree(p, i, c.([]any), y)
		}
	}
	p.Nodes[i].Rect = model.Rect{Y: top, W: 100, H: *y - top}
}

func TestHolders(t *testing.T) {
	type l = []any
	visit := func(quote string, links ...string) *model.Page {
		p, y := &model.Page{Width: 100, Height: 300}, 0.0
		ul := l{"ul.links"}
		for _, s := range links {
			ul = append(ul, l{"li.", l{"a.", s}})
		}
		tree(p, -1, l{"body.", l{"h1.", "Title"}, l{"p.", "one"}, l{"p.quote", quote}, l{"p.", "two"},
			l{"section.side", l{"h2.", "Related"}, ul}, l{"footer.", "a", "b", "c", "d"}}, &y)
		return p
	}
	first := visit("q", "a", "b", "c")
	for _, c := range []struct {
		again *model.Page
		want  string
	}{
		{visit("q", "a", "b", "c"), ""},
		{visit("other", "a", "b", "c"), "p.quote"},
		{visit("q", "c", "a", "b"), "ul.links"},
		{visit("other", "b", "a", "c"), "p.quote ul.links"},
		{visit("q", "a", "b", "c", "d"), "ul.links"},
		{visit("q", "a"), "ul.links"},
	} {
		var got []string
		for _, n := range newVisits(first, c.again).holders() {
			got = append(got, first.Nodes[n[0]].Selector)
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("got %q, want %q", s, c.want)
		}
	}
}
