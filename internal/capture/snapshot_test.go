package capture

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

const widgets = `<!doctype html><title>Widgets</title><meta name=viewport content="width=device-width"><style>
	body { margin: 0; font: 16px/20px sans-serif }
	#box { margin: 10.25px 0 0 20.5px; width: 200.5px; padding: 5px; color: rgb(1, 2, 3) }
	#box::before { content: "Before"; color: red } #box::after { content: "After" }
	#pic { display: block; background: url("dot.png") } #gone { display: none } #contents { display: contents }
	#faint { opacity: 0 } #quiet { visibility: hidden }
	.sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0, 0, 0, 0) }
	#clip { width: 100px; overflow: hidden; white-space: nowrap } #clip span { display: inline-block; width: 90px }
	#bar { position: fixed; top: 0; right: 0 }
	iframe { border: 3px solid; padding: 7px; width: 200px; height: 100px; display: block }
	</style>
	<div id=box data-testid=main>Hello   there
	  <b>big</b> friend, this text is long enough to need more than one line</div>
	<div id=pic>x</div><div id=gone><p>never</p></div><div id=contents><i>inside</i></div>
	<div id=faint><u>f</u></div><div id=quiet>q</div><span class=sr>Only for readers</span>
	<div id=clip><span class=one>1</span><span class=two>2</span><span class=three>3</span></div>
	<div id=bar><em>Fixed</em></div>
	<h2>A <a href="/x" class="css-1x2y3z link">link</a></h2><button aria-label="Close it"><svg id=i1 class=k viewBox="0 0 1 1"><path d="M0 0"/></svg></button>
	<button><svg class=z viewBox="0 0 1 1"><path d="M0 0"/></svg></button><button><svg viewBox="0 0 1 1"><path d="M1 1"/></svg></button>
	<input type=password value=hunter2 id=pw><input id=field value=typed>
	<ul><li>1</li><li>2</li><li id="x9f3kq81z">3</li></ul>
	<x-card id=card><span slot=nowhere>lost</span><span id=light>slotted</span><span>also</span></x-card>
	<iframe id=frame srcdoc="<style>body{margin:4px}</style><p id=framed style='margin:0'>In a <s>frame</s></p>"></iframe>
	<script>card.attachShadow({mode: 'open'}).innerHTML = '<style>p{margin:0}</style><p class=title>Shadow <q>x</q></p><slot></slot><p>two</p>';
	field.value = 'changed'</script>`

func TestSnapshot(t *testing.T) {
	t.Parallel()
	for _, v := range []model.Viewport{{Width: 800, Height: 600, DPR: 1}, model.Mobile} {
		o := quick()
		o.Viewport = v
		s := openHTML(t, widgets, o)
		p, _ := capturePage(t, s)
		text := func(content string) *model.Node {
			t.Helper()
			return find(t, p, func(n *model.Node) bool { return n.Kind == model.KindText && strings.Contains(n.Text, content) })
		}

		// The structure is sound.
		for i, n := range p.Nodes {
			if n.Parent >= i || (n.Parent < 0) != (i == 0) || n.Parent >= 0 && !slices.Contains(p.Nodes[n.Parent].Children, i) {
				t.Fatalf("node %d has parent %d", i, n.Parent)
			}
		}
		// Boxes agree with the browser.
		var boxes map[string]model.Rect
		raw, err := evaluate(t.Context(), s.target, `Object.fromEntries([...document.querySelectorAll('[id]')].filter(e => e.getClientRects().length && !e.closest('svg')).map(e => {
			const r = e.getBoundingClientRect(); return [e.id, {x: r.x + scrollX, y: r.y + scrollY, w: r.width, h: r.height}] }))`)
		if err != nil || json.Unmarshal(raw, &boxes) != nil || len(boxes) < 8 {
			t.Fatal(string(raw), err)
		}
		for id, want := range boxes {
			if got := byID(t, p, id).Rect; !near(got, want, 0.02) {
				t.Errorf("#%s: %v, want %v", id, got, want)
			}
		}

		box := byID(t, p, "box")
		if len(box.Style) != len(cssdiff.Properties) || box.Style["color"] != "rgb(1, 2, 3)" || !box.Visible || box.Fixed {
			t.Errorf("box: %+v", box)
		}
		var kinds []string
		for _, k := range box.Children {
			kinds = append(kinds, p.Nodes[k].Tag+p.Nodes[k].Text)
		}
		if got := strings.Join(kinds, "|"); got != "::beforeBefore|Hello there|b|friend, this text is long enough to need more than one line|::afterAfter" {
			t.Errorf("children of the box: %s", got)
		}
		if long := text("friend"); len(long.LineRects) < 2 || long.Rect.H < 39 || long.Style["color"] != "rgb(1, 2, 3)" {
			t.Errorf("long text: %v in %v", long.LineRects, long.Rect)
		}
		if got := byID(t, p, "pic").Image; !strings.HasSuffix(got, "/dot.png") || !strings.HasPrefix(got, "http://127") {
			t.Errorf("image %q", got)
		}
		if n := byID(t, p, "gone"); n.Visible || n.Style["display"] != "none" || len(n.Children) != 0 {
			t.Errorf("display none: %+v", n)
		}
		if n := byID(t, p, "contents"); n.Visible || n.Style["display"] != "contents" || !text("inside").Visible {
			t.Errorf("display contents: %+v", n)
		}
		for _, hidden := range []string{"f", "q", "Only for readers"} {
			if n := find(t, p, func(n *model.Node) bool { return n.Kind == model.KindText && n.Text == hidden }); n.Visible {
				t.Errorf("%q is visible", hidden)
			}
		}
		for class, want := range map[string]bool{"one": true, "two": true, "three": false} {
			if n := find(t, p, func(n *model.Node) bool { return n.Attrs["class"] == class }); n.Visible != want {
				t.Errorf(".%s: visible = %v", class, n.Visible)
			}
		}
		if n := text("Fixed"); !n.Fixed || !n.Visible || n.Paint <= box.Paint {
			t.Errorf("fixed: %+v", n)
		}

		// Accessibility, images and attributes.
		link := find(t, p, func(n *model.Node) bool { return n.Tag == "a" })
		if link.Role != "link" || link.Name != "link" || link.Attrs["href"] != "/x" {
			t.Errorf("link: %+v", link)
		}
		if n := find(t, p, func(n *model.Node) bool { return n.Tag == "h2" }); n.Role != "heading" || n.Name != "A link" {
			t.Errorf("heading: %q %q", n.Role, n.Name)
		}
		find(t, p, func(n *model.Node) bool { return n.Role == "button" && n.Name == "Close it" })
		var pictures []string
		for _, n := range p.Nodes {
			if n.Tag == "svg" {
				pictures = append(pictures, n.Image)
			}
			if n.Tag == "path" {
				t.Error("the parts of an svg are nodes")
			}
		}
		if len(pictures) != 3 || pictures[0] != pictures[1] || pictures[1] == pictures[2] || !strings.HasPrefix(pictures[0], "svg:") {
			t.Errorf("svg: %v", pictures)
		}
		if v, ok := byID(t, p, "pw").Attrs["value"]; ok {
			t.Errorf("password kept: %q", v)
		}
		if v := byID(t, p, "field").Attrs["value"]; v != "changed" {
			t.Errorf("value %q", v)
		}

		// Shadow root and frame, in the coordinates of the document.
		card := byID(t, p, "card")
		if n := text("Shadow"); math.Abs(n.Rect.Y-card.Rect.Y) > 2 || !strings.Contains(n.Selector, "#card >>> ") {
			t.Errorf("shadow text: %v in %v, %s", n.Rect, card.Rect, n.Selector)
		}
		if n := text("slotted"); !n.Visible {
			t.Error("the slotted text is not visible")
		}
		frame, framed := byID(t, p, "frame"), byID(t, p, "framed")
		if math.Abs(framed.Rect.X-frame.Rect.X-14) > 0.1 || math.Abs(framed.Rect.Y-frame.Rect.Y-14) > 0.1 {
			t.Errorf("framed %v in %v", framed.Rect, frame.Rect)
		}

		checkSelectors(t, s, p)
		if sel := byID(t, p, "x9f3kq81z").Selector; strings.Contains(sel, "x9f3") {
			t.Errorf("generated id used: %s", sel)
		}
		if link.Selector != "a.link" && link.Selector != "a" {
			t.Errorf("link selector %s", link.Selector)
		}
	}
}

// checkSelectors asks the browser whether each selector finds one element, at
// the place of its node.
func checkSelectors(t *testing.T, s *Session, p *model.Page) {
	t.Helper()
	var list []string
	var nodes []*model.Node
	for i := range p.Nodes {
		if n := &p.Nodes[i]; n.Kind == model.KindElement {
			list, nodes = append(list, n.Selector), append(nodes, n)
		}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	out, err := evaluate(t.Context(), s.target, string(raw)+`.map(s => { try { const r = window["`+s.key+`"].rects(s); return r.length ? r : (window["`+s.key+`"].present(s) ? [] : null) } catch (e) { return null } })`)
	if err != nil {
		t.Fatal(err)
	}
	var found [][]model.Rect
	if err := json.Unmarshal(out, &found); err != nil {
		t.Fatal(err)
	}
	for i, n := range nodes {
		switch {
		case found[i] == nil || len(found[i]) > 1:
			t.Errorf("%s matches %v", n.Selector, found[i])
		case len(found[i]) == 1 && !near(found[i][0], n.Rect, 0.05):
			t.Errorf("%s is at %v, want %v", n.Selector, found[i][0], n.Rect)
		}
	}
}

func TestStableNames(t *testing.T) {
	for name, want := range map[string]bool{
		"header": true, "site-header": true, "hero__title": true, "btn-primary": true, "h1": true, "col-12": true, "mainNav": true,
		"section2": true, "card--big": true,
		"": false, "css-1x2y3z": false, "sc-bdVaJa": false, "x9f3kq81z": false, "md:flex": false, "w-1/2": false, "is-active": false,
		"active": false, "post-1234567": false, "Button_root__3xK9f": false, ":r1:": false, "1abc": false, "elementor-element-7a1b2c3": false,
	} {
		if got := stable(name); got != want {
			t.Errorf("stable(%q) = %v", name, got)
		}
	}
}

func TestHitTest(t *testing.T) {
	t.Parallel()
	s := openHTML(t, `<!doctype html><style>
		body { margin: 0 } .row { height: 100px; position: relative } #bar { position: fixed; top: 0; left: 0; width: 100%; height: 50px; background: red }
		#foot { position: fixed; bottom: 0; right: 0; width: 100px; height: 50px; background: blue }
		#stick { position: sticky; top: 0; height: 40px; background: lime }
		#cover { position: absolute; inset: 0; pointer-events: none } #round { width: 100px; height: 100px; border-radius: 50%; background: red }
		</style><div id=bar></div><div id=foot></div><div id=stick>s</div><div id=list></div>
		<x-box id=host></x-box><div class=row id=last><button id=under>u</button><div id=cover></div></div><div id=round></div><div style="height:500px"></div>
		<script>list.innerHTML = Array.from({length: 40}, (_, i) => '<div class=row id=r' + i + '><span>' + i + '</span></div>').join('');
		host.attachShadow({mode: 'open'}).innerHTML = '<div id=in style="height:100px">x</div>';
		window.n = 0; addEventListener('scroll', () => n++);
		new IntersectionObserver((es) => es.forEach((e) => { e.target.style.color = e.isIntersecting ? 'red' : 'blue' })).observe(r20)</script>`, quick())
	if _, err := s.HitTest(t.Context(), []Point{{1, 1}}); err == nil {
		t.Error("HitTest works before Capture")
	}
	p, before := capturePage(t, s)
	names := map[int64]string{}
	for _, n := range p.Nodes {
		names[n.BackendID] = n.Attrs["id"]
	}
	at := func(id string, dx, dy float64) Point {
		r := byID(t, p, id).Rect
		return Point{r.X + dx, r.Y + dy}
	}
	for _, c := range []struct {
		name string
		at   Point
		want string // ids from the top
	}{
		{"below the fold", at("r30", 400, 50), "r30,list,,"},
		{"under the fixed bar", Point{400, 10}, "stick,bar,,"},
		{"fixed foot", Point{750, 580}, "r5,foot,list,,"},
		{"sticky", Point{400, 38}, "stick,bar,,"},
		{"row at the top of a scrolled view", at("r12", 400, 5), "r12,list,,"},
		{"shadow", at("in", 50, 50), "in,host,,"},
		{"no pointer events", at("under", 5, 5), "cover,under,last,,"},
		{"round corner", at("round", 2, 2), ","},
		{"round middle", at("round", 50, 50), "round,,"},
		{"outside", Point{-50, -50}, ""},
	} {
		hits, err := s.HitTest(t.Context(), []Point{at("r39", 1, 1), c.at, {400, 300}})
		if err != nil || len(hits) != 3 {
			t.Fatal(hits, err)
		}
		var got []string
		for _, id := range hits[1] {
			got = append(got, names[id])
		}
		if strings.Join(got, ",") != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	var many []Point
	for i := range 400 {
		many = append(many, Point{float64(i * 2), float64(i * 97 % 4500)})
	}
	if hits, err := s.HitTest(t.Context(), many); err != nil || len(hits) != 400 {
		t.Error(len(hits), err)
	}
	after, err := s.Screenshot(t.Context())
	if err != nil || differing(before, after) != 0 {
		t.Errorf("%d pixels changed (%v)", differing(before, after), err)
	}
	raw, _ := evaluate(t.Context(), s.target, "[scrollY, r20.style.color, document.adoptedStyleSheets.length, getComputedStyle(cover).pointerEvents].join()")
	if string(raw) != `"0,blue,1,none"` {
		t.Errorf("the page changed: %s", raw)
	}
}
