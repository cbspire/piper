package capture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/domsnapshot"
	"github.com/chromedp/cdproto/heapprofiler"

	"github.com/cbspire/piper/internal/cssdiff"
	"github.com/cbspire/piper/internal/model"
)

// Capture returns the DOM snapshot and the full-page screenshot.
func (s *Session) Capture(ctx context.Context) (*model.Page, *image.NRGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()

	img, err := s.shoot(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	seen := maps.Clone(s.remember().seen)
	ix, p, err := s.document(ctx, true)
	if err != nil {
		return nil, nil, err
	}

	first := newFingerprint(img)
	second, err := s.shoot(ctx, &taken{img, seen})
	if err != nil {
		return nil, nil, err
	}
	changed := make([]bool, len(first.hash))
	if second != img && !first.mark(newFingerprint(second), changed) {
		s.warn("the page changed as a whole between two screenshots")
	}
	if s.early != nil && !first.mark(s.early, changed) {
		s.warn("the page was still moving while it was being prepared")
	}

	s.captured, s.asked = ix, nil
	p.CapturedAt, p.Unstable = time.Now(), first.areas(changed, s.viewport.DPR)
	p.Warnings = s.pageWarnings()
	s.collect(ctx)
	return p, img, nil
}

// collect frees what the page and the questions about it left behind. A page
// whose scripts stopped does not get to it by itself.
func (s *Session) collect(ctx context.Context) {
	defer s.browser.timings.Start("collect garbage")()
	call(ctx, s, heapprofiler.CollectGarbage, cdp.Empty{}) // of no consequence if it fails
}

// Snapshot reads the document again without a picture, the names for
// accessibility or what the page did in the meantime. Its nodes have the ids of
// the last Capture, which stays the one that HitTest and Rules refer to.
func (s *Session) Snapshot(ctx context.Context) (*model.Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()
	_, p, err := s.document(ctx, false)
	return p, err
}

// document reads the nodes of the page.
func (s *Session) document(ctx context.Context, names bool) (*index, *model.Page, error) {
	defer s.browser.timings.Start("read document")()
	m, err := s.metrics(ctx)
	if err != nil {
		return nil, nil, err
	}
	info, err := eval[struct {
		Width      float64
		URL, Title string
	}](ctx, s, "info()")
	if err != nil {
		return nil, nil, err
	}
	snap, err := call(ctx, s, domsnapshot.CaptureSnapshot, domsnapshot.CaptureSnapshotParams{
		ComputedStyles: snapshotProperties(), IncludePaintOrder: ref(true), IncludeDOMRects: ref(true),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read the document: %w", err)
	}
	if len(snap.Documents) == 0 {
		return nil, nil, fmt.Errorf("cannot read the document: empty snapshot")
	}
	tree, err := s.shadowTree(ctx, &snap)
	if err != nil {
		return nil, nil, err
	}
	ix := buildIndex(&snap, tree, m.scale/s.snapshotUnit(&snap, info.Width), model.Rect{
		W: float64(s.viewport.Width), H: math.Max(m.height*m.scale, float64(s.viewport.Height)),
	})
	if names {
		if err := s.names(ctx, ix); err != nil {
			return nil, nil, err
		}
	}
	return ix, &model.Page{
		URL: s.url, FinalURL: info.URL, Title: strings.TrimSpace(info.Title), Viewport: s.viewport,
		Width: m.width * m.scale, Height: m.height * m.scale, Browser: s.browser.version, Nodes: ix.nodes,
	}, nil
}

func (s *Session) pageWarnings() []string {
	refused := s.browser.proxy.Blocked()
	s.state.Lock()
	defer s.state.Unlock()
	out := slices.Clone(s.warnings)
	if s.status >= 400 {
		out = append(out, fmt.Sprintf("the page answered with HTTP status %d", s.status))
	}
	refused = slices.DeleteFunc(refused, func(h string) bool { return !s.hosts[h] })
	if len(refused) > 0 {
		slices.Sort(refused)
		out = append(out, "requests to internal addresses were blocked: "+strings.Join(refused, ", "))
	}
	return out
}

// shadowTree returns the DOM when the document has shadow roots. The snapshot
// is flattened: it puts slotted elements in their slots and leaves out what is
// not in a slot, which is what gets painted but not what selectors see.
func (s *Session) shadowTree(ctx context.Context, snap *domsnapshot.CaptureSnapshotResult) (*cdp.Node, error) {
	if !slices.ContainsFunc(snap.Documents, func(d *domsnapshot.DocumentSnapshot) bool {
		return d.Nodes.ShadowRootType != nil && len(d.Nodes.ShadowRootType.Index) > 0
	}) {
		return nil, nil
	}
	r, err := call(ctx, s, dom.GetDocument, dom.GetDocumentParams{Depth: ref(int64(-1)), Pierce: ref(true)})
	if err != nil {
		return nil, fmt.Errorf("cannot read the shadow roots: %w", err)
	}
	return r.Root, nil
}

// snapshotUnit returns how many snapshot units make a CSS pixel of the
// document: some versions of Chromium answer in device pixels.
func (s *Session) snapshotUnit(snap *domsnapshot.CaptureSnapshotResult, htmlWidth float64) float64 {
	d := snap.Documents[0]
	for i, n := range d.Layout.NodeIndex {
		if snap.Strings[d.Nodes.NodeName[n]] != "HTML" || htmlWidth <= 0 || len(d.Layout.Bounds[i]) < 4 {
			continue
		}
		if r := d.Layout.Bounds[i][2] / htmlWidth; math.Abs(r-s.viewport.DPR) < math.Abs(r-1) {
			return s.viewport.DPR
		}
		break
	}
	return 1
}

// names joins the accessibility tree to the nodes.
func (s *Session) names(ctx context.Context, ix *index) error {
	for i, frame := range ix.frames {
		var p accessibility.GetFullAXTreeParams
		if i > 0 {
			p.FrameID = frame
		}
		r, err := call(ctx, s, accessibility.GetFullAXTree, p)
		if err != nil {
			if i > 0 && ctx.Err() == nil {
				continue // the frame lives in another process
			}
			return fmt.Errorf("cannot read the accessibility tree: %w", err)
		}
		for _, n := range r.Nodes {
			k, ok := ix.byBackend[int64(n.BackendDOMNodeID)]
			if !ok || n.Ignored || ix.nodes[k].Kind == model.KindText {
				continue
			}
			ix.nodes[k].Role = axString(n.Role)
			ix.nodes[k].Name = collapse(axString(n.Name))
		}
	}
	return nil
}

func axString(v *accessibility.Value) string {
	if v == nil || len(v.Value) == 0 {
		return ""
	}
	var s string
	json.Unmarshal(v.Value, &s)
	return s
}

// extraProperties are needed to build the nodes, whether they are compared or
// not.
var extraProperties = []string{
	"display", "visibility", "opacity", "position", "overflow-x", "overflow-y", "clip", "clip-path",
	"content", "background-image", "transform",
	"border-left-width", "border-top-width", "padding-left", "padding-top",
}

func snapshotProperties() []string {
	out := slices.Clone(cssdiff.Properties)
	for _, p := range extraProperties {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// index is what the last Capture knew about the document.
type index struct {
	nodes     []model.Node
	byBackend map[int64]int
	frames    []cdp.FrameID
	raw       []rawNode
	root      int // raw index of the main html element
}

// rawNode is a DOM node, rendered or not.
type rawNode struct {
	backend  int64
	parent   int // in the flattened tree, which is the one that gets painted
	up       int // in the DOM: an element, a document or a shadow root
	tree     int // the document or shadow root it belongs to
	name     string
	marks    marks
	elements []int // child elements, as in Element.children
	shadow   int   // raw index of the shadow root, or -1
	frame    int   // raw index of the html element of the framed document, or -1
	node     int   // index in nodes, or -1
}

type computed struct {
	style   map[string]string // shared by the nodes that have the same one
	display string
	hidden  bool
	opacity float64
	pos     string
	clips   bool
	clipped bool // the clip or clip-path properties leave nothing
	anchors bool // containing block for absolutely positioned descendants
	content string
	image   string
	insetX  float64
	insetY  float64
}

type builder struct {
	*index
	snap   *domsnapshot.CaptureSnapshotResult
	scale  float64
	props  []string
	shared map[string]*computed
	docs   []*document
	scopes map[int]*scope // by document or shadow root
}

type document struct {
	*domsnapshot.DocumentSnapshot
	base     int // raw index of its first node
	children [][]int
	layout   []int // first layout index for each node, or -1
	lines    map[int][]model.Rect
	frame    map[int]int
	pseudo   map[int]string
	current  map[int]string
	input    map[int]string
	baseURL  *url.URL
	hidden   []bool // without layout, itself and all its descendants
}

// inherited is the context a node gets from its ancestors.
type inherited struct {
	parent   int
	opacity  float64
	fixed    bool
	gone     bool // an ancestor leaves nothing to see
	clip     model.Rect
	absClip  model.Rect // for absolutely positioned descendants
	pageClip model.Rect // for fixed descendants
	style    *computed
	dx, dy   float64
}

func buildIndex(snap *domsnapshot.CaptureSnapshotResult, tree *cdp.Node, scale float64, visible model.Rect) *index {
	b := &builder{
		index: &index{byBackend: map[int64]int{}, root: -1},
		snap:  snap, scale: scale, props: snapshotProperties(), shared: map[string]*computed{},
		scopes: map[int]*scope{},
	}
	for _, d := range snap.Documents {
		b.docs = append(b.docs, b.load(d))
	}
	for _, d := range b.docs {
		for n, to := range d.frame {
			if to > 0 && to < len(b.docs) {
				b.raw[d.base+n].frame = b.docs[to].html()
			}
		}
	}
	if tree != nil {
		b.relink(tree)
	}
	b.root = b.docs[0].html()
	b.document(0, inherited{parent: -1, opacity: 1, clip: visible, absClip: visible, pageClip: visible})
	return b.index
}

func (b *builder) str(i domsnapshot.StringIndex) string {
	if i < 0 || int(i) >= len(b.snap.Strings) {
		return ""
	}
	return b.snap.Strings[i]
}

func (b *builder) rare(r *domsnapshot.RareStringData) map[int]string {
	out := map[int]string{}
	if r != nil {
		for i, n := range r.Index {
			out[int(n)] = b.str(r.Value[i])
		}
	}
	return out
}

func (b *builder) load(ds *domsnapshot.DocumentSnapshot) *document {
	n := len(ds.Nodes.NodeType)
	d := &document{
		DocumentSnapshot: ds, base: len(b.raw), children: make([][]int, n), layout: make([]int, n),
		lines: map[int][]model.Rect{}, frame: map[int]int{}, hidden: make([]bool, n),
		pseudo:  b.rare(ds.Nodes.PseudoType),
		current: b.rare(ds.Nodes.CurrentSourceURL), input: b.rare(ds.Nodes.InputValue),
	}
	d.baseURL, _ = url.Parse(b.str(ds.BaseURL))
	if r := ds.Nodes.ContentDocumentIndex; r != nil {
		for i, k := range r.Index {
			d.frame[int(k)] = int(r.Value[i])
		}
	}
	for i := range n {
		d.layout[i], d.hidden[i] = -1, true
		p := int(ds.Nodes.ParentIndex[i])
		raw := rawNode{
			backend: int64(ds.Nodes.BackendNodeID[i]), parent: -1, up: -1, tree: d.base, shadow: -1, frame: -1, node: -1,
			name: strings.ToLower(b.str(ds.Nodes.NodeName[i])),
		}
		if p >= 0 {
			raw.parent, raw.up = d.base+p, d.base+p
			d.children[p] = append(d.children[p], i)
			if ds.Nodes.NodeType[i] == 1 && d.pseudo[i] == "" {
				b.raw[raw.parent].elements = append(b.raw[raw.parent].elements, d.base+i)
				raw.marks = marksOf(func(name string) string { return b.attr(d, i, name) })
			}
		}
		b.raw = append(b.raw, raw)
	}
	for l, k := range ds.Layout.NodeIndex {
		if d.layout[k] < 0 {
			d.layout[k] = l
		}
		for p := int(k); p >= 0 && d.hidden[p]; p = int(ds.Nodes.ParentIndex[p]) {
			d.hidden[p] = false
		}
	}
	for i, l := range ds.TextBoxes.LayoutIndex {
		k := int(ds.Layout.NodeIndex[l])
		d.lines[k] = append(d.lines[k], b.rect(ds.TextBoxes.Bounds[i]))
	}
	return d
}

func (d *document) html() int {
	for i, t := range d.Nodes.NodeType {
		if t == 1 && d.Nodes.ParentIndex[i] == 0 {
			return d.base + i
		}
	}
	return -1
}

func (b *builder) rect(r domsnapshot.Rectangle) model.Rect {
	if len(r) < 4 {
		return model.Rect{}
	}
	return model.Rect{X: r[0] * b.scale, Y: r[1] * b.scale, W: r[2] * b.scale, H: r[3] * b.scale}
}

func (b *builder) document(k int, in inherited) {
	d := b.docs[k]
	html := d.html()
	if html < 0 {
		return
	}
	b.frames = append(b.frames, cdp.FrameID(b.str(d.FrameID)))
	b.element(d, html-d.base, in)
}

// skipped elements never paint, whatever their style says.
var skipped = map[string]bool{
	"head": true, "script": true, "style": true, "link": true, "meta": true, "title": true,
	"template": true, "noscript": true, "base": true, "param": true, "source": true, "track": true,
}

func (b *builder) element(d *document, n int, in inherited) {
	raw := &b.raw[d.base+n]
	if skipped[raw.name] {
		return
	}
	kind, tag := model.KindElement, raw.name
	switch p := d.pseudo[n]; p {
	case "":
	case "before", "after":
		kind, tag = model.KindPseudo, "::"+p
	default:
		return
	}

	c := b.computedOf(d, n)
	node := model.Node{BackendID: raw.backend, Parent: in.parent, Kind: kind, Tag: tag}
	if kind == model.KindElement {
		node.Attrs = b.attributes(d, n)
		node.Selector = b.selector(d.base + n)
	} else {
		if c != nil {
			node.Text = contentText(c.content)
		}
		if in.parent >= 0 {
			node.Selector = b.nodes[in.parent].Selector + tag
		}
	}

	down := in
	down.style = c
	switch {
	case c == nil && d.hidden[n]:
		// display: none. The root of the hidden part is enough.
		node.Style = map[string]string{"display": "none"}
		b.add(d.base+n, node)
		return
	case c == nil:
		node.Style = map[string]string{"display": "contents"}
		down.style = in.style
	default:
		node.Style = c.style
		node.Rect = shift(b.rect(d.Layout.Bounds[d.layout[n]]), in.dx, in.dy)
		if l := d.layout[n]; l < len(d.Layout.PaintOrders) {
			node.Paint = int(d.Layout.PaintOrders[l])
		}
		b.effects(c, &node, &in, &down, tag == "html" || tag == "body")
	}
	node.Image = b.imageOf(d, n, c)
	down.parent = b.add(d.base+n, node)

	if tag == "svg" {
		return // one picture; Image identifies it
	}
	if to := raw.frame; to >= 0 && c != nil {
		inner := down
		inner.dx = node.Rect.X + c.insetX*b.scale
		inner.dy = node.Rect.Y + c.insetY*b.scale
		k := d.frame[n]
		inner.dx -= b.docs[k].ScrollOffsetX * b.scale
		inner.dy -= b.docs[k].ScrollOffsetY * b.scale
		inner.clip = intersect(down.clip, node.Rect)
		inner.absClip, inner.pageClip = inner.clip, inner.clip
		b.scopeOf(b.docs[k].base).prefix = node.Selector + " >>> "
		b.document(k, inner)
	}
	b.children(d, n, down)
}

func (b *builder) children(d *document, n int, in inherited) {
	order := slices.Clone(d.children[n])
	rank := func(i int) int {
		switch {
		case d.pseudo[i] == "after":
			return 2
		case d.pseudo[i] != "":
			return 0
		}
		return 1
	}
	slices.SortStableFunc(order, func(x, y int) int { return rank(x) - rank(y) })
	for _, k := range order {
		switch d.Nodes.NodeType[k] {
		case 1:
			b.element(d, k, in)
		case 3:
			b.text(d, k, in)
		}
	}
}

func (b *builder) text(d *document, n int, in inherited) {
	text := collapse(b.str(d.Nodes.NodeValue[n]))
	lines := d.lines[n]
	if text == "" || len(lines) == 0 || in.style == nil || in.parent < 0 {
		return
	}
	node := model.Node{
		BackendID: b.raw[d.base+n].backend, Parent: in.parent, Kind: model.KindText, Text: text,
		Style: in.style.style, Fixed: in.fixed, Selector: b.nodes[in.parent].Selector,
	}
	for _, r := range joinLines(lines) {
		node.LineRects = append(node.LineRects, shift(r, in.dx, in.dy))
	}
	node.Rect = node.LineRects[0]
	for _, r := range node.LineRects[1:] {
		node.Rect = union(node.Rect, r)
	}
	if l := d.layout[n]; l >= 0 && l < len(d.Layout.PaintOrders) {
		node.Paint = int(d.Layout.PaintOrders[l])
	}
	node.Visible = !in.gone && !in.style.hidden && in.opacity > 0.01 && !empty(intersect(in.clip, node.Rect))
	b.add(d.base+n, node)
}

func (b *builder) add(raw int, n model.Node) int {
	i := len(b.nodes)
	b.nodes = append(b.nodes, n)
	if n.Parent >= 0 {
		b.nodes[n.Parent].Children = append(b.nodes[n.Parent].Children, i)
	}
	b.raw[raw].node = i
	b.byBackend[n.BackendID] = i
	return i
}

// effects fills Visible and Fixed, and what the descendants get.
func (b *builder) effects(c *computed, node *model.Node, in, down *inherited, root bool) {
	clip := in.clip
	switch c.pos {
	case "fixed":
		clip = in.pageClip
		down.fixed = true
	case "sticky":
		down.fixed = true
	case "absolute":
		clip = in.absClip
	}
	down.opacity = in.opacity * c.opacity
	small := node.Rect.W <= 1 && node.Rect.H <= 1 && c.clips // text only for screen readers
	down.gone = in.gone || c.clipped || small
	node.Fixed = down.fixed
	node.Visible = !down.gone && !c.hidden && down.opacity > 0.01 && !empty(intersect(clip, node.Rect))

	down.clip = clip
	if c.clips && !root {
		down.clip = intersect(clip, node.Rect)
	}
	if c.anchors {
		down.absClip = down.clip
	}
}

func (b *builder) computedOf(d *document, n int) *computed {
	l := d.layout[n]
	if l < 0 || l >= len(d.Layout.Styles) || len(d.Layout.Styles[l]) < len(b.props) {
		return nil
	}
	values := d.Layout.Styles[l]
	key := make([]byte, 0, 8*len(values))
	for _, v := range values {
		key = append(key, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	}
	if c, ok := b.shared[string(key)]; ok {
		return c
	}
	all := make(map[string]string, len(b.props))
	for i, p := range b.props {
		all[p] = b.str(domsnapshot.StringIndex(values[i]))
	}
	c := &computed{
		display: all["display"], hidden: all["visibility"] != "visible" && all["visibility"] != "", opacity: 1,
		pos: all["position"], content: all["content"], image: backgroundURL(all["background-image"]),
		clips:   clipping(all["overflow-x"]) || clipping(all["overflow-y"]),
		clipped: strings.HasPrefix(all["clip-path"], "inset(50%") || strings.HasPrefix(all["clip-path"], "inset(100%"),
		insetX:  pixels(all["border-left-width"]) + pixels(all["padding-left"]),
		insetY:  pixels(all["border-top-width"]) + pixels(all["padding-top"]),
	}
	if all["opacity"] != "" {
		c.opacity = pixels(all["opacity"])
	}
	if c.pos == "absolute" || c.pos == "fixed" {
		switch strings.ReplaceAll(all["clip"], " ", "") {
		case "rect(0px,0px,0px,0px)", "rect(1px,1px,1px,1px)":
			c.clipped = true
		}
	}
	c.anchors = c.pos != "static" || all["transform"] != "none"
	c.style = make(map[string]string, len(cssdiff.Properties))
	for _, p := range cssdiff.Properties {
		c.style[p] = all[p]
	}
	b.shared[string(key)] = c
	return c
}

func clipping(overflow string) bool { return overflow != "visible" && overflow != "" }

func pixels(v string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
	return f
}

// backgroundURL returns the first url() of a computed background-image.
func backgroundURL(v string) string {
	_, rest, ok := strings.Cut(v, `url("`)
	if !ok {
		return ""
	}
	var out strings.Builder
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '\\':
			i++
			if i < len(rest) {
				out.WriteByte(rest[i])
			}
		case '"':
			return shorten(out.String())
		default:
			out.WriteByte(rest[i])
		}
	}
	return ""
}

// shorten replaces the body of a data URL with its hash.
func shorten(u string) string {
	if !strings.HasPrefix(u, "data:") || len(u) <= 100 {
		return u
	}
	kind, _, _ := strings.Cut(strings.TrimPrefix(u, "data:"), ",")
	kind, _, _ = strings.Cut(kind, ";")
	return "data:" + kind + ";hash=" + digest(u)
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func contentText(v string) string {
	if v == "none" || v == "normal" {
		return ""
	}
	if strings.HasPrefix(v, `"`) && strings.HasSuffix(v, `"`) && len(v) >= 2 && strings.Count(v, `"`) == 2 {
		return v[1 : len(v)-1]
	}
	return v
}

func (b *builder) imageOf(d *document, n int, c *computed) string {
	raw := &b.raw[d.base+n]
	resolve := func(v string) string {
		if v == "" {
			return ""
		}
		if d.baseURL != nil && !strings.HasPrefix(v, "data:") {
			if u, err := d.baseURL.Parse(strings.TrimSpace(v)); err == nil {
				v = u.String()
			}
		}
		return shorten(v)
	}
	var own string
	switch raw.name {
	case "svg":
		var out strings.Builder
		b.outline(d, n, &out)
		return "svg:" + digest(out.String())
	case "img":
		if own = resolve(d.current[n]); own == "" {
			own = resolve(b.attr(d, n, "src"))
		}
	case "video":
		own = resolve(b.attr(d, n, "poster"))
	case "input":
		if strings.EqualFold(b.attr(d, n, "type"), "image") {
			own = resolve(b.attr(d, n, "src"))
		}
	}
	if own == "" && c != nil {
		own = c.image
	}
	return own
}

// outline writes the drawing of an inline SVG without what is private to one
// implementation, such as ids and classes.
func (b *builder) outline(d *document, n int, out *strings.Builder) {
	if d.Nodes.NodeType[n] == 3 {
		out.WriteString(collapse(b.str(d.Nodes.NodeValue[n])))
		return
	}
	if d.Nodes.NodeType[n] != 1 || d.pseudo[n] != "" {
		return
	}
	var attrs []string
	list := d.Nodes.Attributes[n]
	for i := 0; i+1 < len(list); i += 2 {
		name := strings.ToLower(b.str(domsnapshot.StringIndex(list[i])))
		switch {
		case name == "id", name == "class", name == "style", name == "role", name == "focusable", name == "width", name == "height",
			strings.HasPrefix(name, "xmlns"), strings.HasPrefix(name, "data-"), strings.HasPrefix(name, "aria-"):
			continue
		}
		attrs = append(attrs, name+"="+collapse(b.str(domsnapshot.StringIndex(list[i+1]))))
	}
	slices.Sort(attrs)
	out.WriteString("<" + b.raw[d.base+n].name + " " + strings.Join(attrs, " ") + ">")
	for _, k := range d.children[n] {
		b.outline(d, k, out)
	}
	out.WriteString("</>")
}

func (b *builder) attr(d *document, n int, name string) string {
	list := d.Nodes.Attributes[n]
	for i := 0; i+1 < len(list); i += 2 {
		if strings.EqualFold(b.str(domsnapshot.StringIndex(list[i])), name) {
			return b.str(domsnapshot.StringIndex(list[i+1]))
		}
	}
	return ""
}

var keptAttributes = map[string]bool{
	"id": true, "class": true, "href": true, "src": true, "alt": true, "title": true, "type": true, "name": true,
	"placeholder": true, "for": true, "role": true, "style": true, "lang": true, "dir": true, "value": true,
	"width": true, "height": true, "colspan": true, "rowspan": true, "disabled": true, "checked": true,
}

func (b *builder) attributes(d *document, n int) map[string]string {
	list := d.Nodes.Attributes[n]
	secret := b.raw[d.base+n].name == "input" &&
		(strings.EqualFold(b.attr(d, n, "type"), "password") || strings.EqualFold(b.attr(d, n, "type"), "hidden"))
	var out map[string]string
	set := func(k, v string) {
		if out == nil {
			out = map[string]string{}
		}
		if v = shorten(v); len(v) > 1000 {
			v = strings.ToValidUTF8(v[:1000], "")
		}
		out[k] = v
	}
	for i := 0; i+1 < len(list); i += 2 {
		k := strings.ToLower(b.str(domsnapshot.StringIndex(list[i])))
		if k == "value" && secret || !(keptAttributes[k] || strings.HasPrefix(k, "aria-") || slices.Contains(testAttributes, k)) {
			continue
		}
		set(k, b.str(domsnapshot.StringIndex(list[i+1])))
	}
	if v := d.input[n]; v != "" && !secret {
		set("value", v)
	}
	return out
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// joinLines merges the boxes of a text that are on the same line.
func joinLines(boxes []model.Rect) []model.Rect {
	var out []model.Rect
	for _, r := range boxes {
		if n := len(out); n > 0 && math.Abs(out[n-1].Y-r.Y) < 0.5*math.Min(out[n-1].H, r.H) {
			out[n-1] = union(out[n-1], r)
			continue
		}
		out = append(out, r)
	}
	return out
}

func shift(r model.Rect, dx, dy float64) model.Rect {
	r.X += dx
	r.Y += dy
	return r
}

func empty(r model.Rect) bool { return r.W <= 0 || r.H <= 0 }

func intersect(a, b model.Rect) model.Rect {
	x, y := math.Max(a.X, b.X), math.Max(a.Y, b.Y)
	return model.Rect{X: x, Y: y, W: math.Min(a.X+a.W, b.X+b.W) - x, H: math.Min(a.Y+a.H, b.Y+b.H) - y}
}

func union(a, b model.Rect) model.Rect {
	x, y := math.Min(a.X, b.X), math.Min(a.Y, b.Y)
	return model.Rect{X: x, Y: y, W: math.Max(a.X+a.W, b.X+b.W) - x, H: math.Max(a.Y+a.H, b.Y+b.H) - y}
}
