package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/server"
	"github.com/cbspire/piper/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeEngine struct {
	mu       sync.Mutex
	requests []engine.Request
	block    bool
	started  chan struct{}
}

func (f *fakeEngine) Compare(ctx context.Context, r engine.Request) (*engine.Result, error) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.mu.Unlock()
	for _, s := range []string{"queued", "capturing", "comparing", "analyzing", "verifying"} {
		r.Progress(s)
	}
	if f.block {
		close(f.started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if r.Options.Viewport.Width == 666 {
		return nil, errors.New("target: no answer")
	}
	rep := &model.Report{ID: r.ID, Options: r.Options, Summary: model.Summary{Similarity: 0.9, Findings: 30, Matched: 5},
		Regions: []model.Region{{ID: "r1", Reference: &model.Rect{X: 100, Y: 100, W: 20, H: 20}, Target: &model.Rect{X: 100, Y: 150, W: 20, H: 20}, ChangedPixels: 9}, {ID: "r2", Target: &model.Rect{W: 5, H: 5}}}}
	for i := range 30 {
		status := []string{"resolved", "regressed", "unchanged"}[i%3]
		rep.Findings = append(rep.Findings, model.Finding{
			ID: fmt.Sprint("f", i+1), Title: "Button colour", Severity: model.SeverityHigh, Category: model.CategoryColor, Regions: []string{"r1"},
			Target: &model.ElementRef{Selector: "#b", HTML: "<b>" + strings.Repeat("x", 5000)},
			Cause:  model.Cause{Status: model.CauseConfirmed, Rules: []model.Rule{{Selector: ".b", Property: "color", Value: "red", Active: true}}},
			Fix:    &model.Fix{CSS: ".b {\n  color: blue;\n}", Verification: &model.Verification{Status: status}},
		})
	}
	rep.Findings[29].Severity = model.SeverityLow
	img := image.NewNRGBA(image.Rect(0, 0, 720, 1500))
	return &engine.Result{Report: rep, Images: map[string]image.Image{model.ArtifactReference: img, model.ArtifactTarget: img}}, nil
}

func (f *fakeEngine) Verify(_ context.Context, q engine.VerifyRequest) (*engine.VerifyResult, error) {
	v := &model.Verification{Status: "improved", CSS: q.CSS, Improvement: 0.5}
	if q.CSS != "" {
		return &engine.VerifyResult{Tried: q.Findings, Improved: 1, Own: v}, nil
	}
	q.Report.Findings[1].Fix.Verification = v
	return &engine.VerifyResult{Tried: []string{"f2"}, Improved: 1}, nil
}

type rig struct {
	t      *testing.T
	engine *fakeEngine
	store  *store.Store
	client *mcp.ClientSession
	mu     sync.Mutex
	stages []string
	asked  remediate.Request
}

func (r *rig) remediate(_ context.Context, q remediate.Request) (*remediate.Log, error) {
	r.asked = q
	q.Progress("loading the pages")
	return &remediate.Log{Improved: true, CSS: ".a { color: red; }", Before: 0.9, After: 0.99, Iterations: []*remediate.Iteration{{Number: 1, Accepted: true}}}, nil
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, engine: &fakeEngine{started: make(chan struct{})}, store: st}
	a, b := mcp.NewInMemoryTransports()
	ss, err := New(Config{Engine: r.engine, Remediate: r.remediate, Store: st, Version: "test", AllowInternal: []string{"localhost:3000"}}).Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.client, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, n *mcp.ProgressNotificationClientRequest) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.stages = append(r.stages, n.Params.Message)
		},
	}).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.client.Close(); ss.Wait(); st.Close() })
	return r
}

func (r *rig) call(name string, args map[string]any, out any) *mcp.CallToolResult {
	r.t.Helper()
	p := &mcp.CallToolParams{Name: name, Arguments: args}
	p.SetProgressToken("p1")
	res, err := r.client.CallTool(context.Background(), p)
	if err != nil {
		r.t.Fatalf("%s: %v", name, err)
	}
	if out != nil {
		if res.IsError {
			r.t.Fatalf("%s: %s", name, text(res))
		}
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			r.t.Fatal(err)
		}
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return ""
}

func pages(extra ...any) map[string]any {
	m := map[string]any{"reference": "https://reference.example/?token=abcdefgh", "target": "https://target.example"}
	for i := 0; i < len(extra); i += 2 {
		m[extra[i].(string)] = extra[i+1]
	}
	return m
}

func (r *rig) compared() string {
	var c compact.Comparison
	r.call("compare_pages", pages(), &c)
	return c.ID
}

func TestTools(t *testing.T) {
	r := newRig(t)
	l, err := r.client.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"compare_pages": false, "compare_viewports": false, "get_comparison": true, "list_differences": true, "inspect_difference": true,
		"get_screenshot": true, "get_remediation": true, "verify_remediation": false, "remediate_site": false, "export_report": false}
	if len(l.Tools) != len(want) {
		t.Errorf("%d tools", len(l.Tools))
	}
	for _, tool := range l.Tools {
		readOnly, ok := want[tool.Name]
		if !ok || tool.Annotations.ReadOnlyHint != readOnly || tool.Description == "" || tool.OutputSchema == nil {
			t.Errorf("%+v", tool)
		}
	}
}

func TestCompareAndRead(t *testing.T) {
	r := newRig(t)
	var c compact.Comparison
	r.call("compare_pages", pages("viewport", "mobile", "hideSelectors", []string{"#bar"}, "verify", true), &c)
	if c.Status != "done" || len(c.Top) != 5 || c.Findings != 30 || c.Viewport != "390x844@2" || c.Areas.Matched != 5 || strings.Contains(c.Reference, "abcdefgh") {
		t.Errorf("%+v", c)
	}
	if o := r.engine.requests[0].Options; !o.Verify || o.HideSelectors[0] != "#bar" || !o.Viewport.Mobile {
		t.Errorf("options: %+v", o)
	}

	var page compact.Page
	r.call("list_differences", map[string]any{"id": c.ID, "limit": 25}, &page)
	if page.Total != 30 || len(page.Differences) != 25 || page.NextOffset != 25 {
		t.Errorf("first page: %d of %d, next %d", len(page.Differences), page.Total, page.NextOffset)
	}
	page = compact.Page{}
	r.call("list_differences", map[string]any{"id": c.ID, "offset": 25}, &page)
	if len(page.Differences) != 5 || page.NextOffset != 0 {
		t.Errorf("last page: %+v", page)
	}
	page = compact.Page{}
	r.call("list_differences", map[string]any{"id": c.ID, "severity": "low"}, &page)
	if page.Total != 1 || page.Differences[0].ID != "f30" {
		t.Errorf("filter: %+v", page)
	}

	var d compact.Inspection
	res := r.call("inspect_difference", map[string]any{"id": c.ID, "finding": "f1"}, &d)
	if n := len([]rune(d.Target.HTML)); n > 601 || len(text(res)) > 5000 || d.TargetRules[0] != ".b { color: red }" {
		t.Errorf("html %d, answer %d, rules %v", n, len(text(res)), d.TargetRules)
	}
	if res := r.call("inspect_difference", map[string]any{"id": c.ID, "finding": "f99"}, nil); !res.IsError {
		t.Error("unknown finding accepted")
	}

	var fixes compact.Remediation
	r.call("get_remediation", map[string]any{"id": c.ID}, &fixes)
	if len(fixes.Fixes) != 10 || fixes.LeftOut != 20 {
		t.Errorf("fixes: %d, left out %d", len(fixes.Fixes), fixes.LeftOut)
	}
	fixes = compact.Remediation{}
	r.call("get_remediation", map[string]any{"id": c.ID, "verifiedOnly": true}, &fixes)
	if len(fixes.Fixes) != 10 {
		t.Errorf("verified: %d", len(fixes.Fixes))
	}
	var v compact.Verified
	r.call("verify_remediation", map[string]any{"id": c.ID, "finding": "f1", "css": "a{}"}, &v)
	if v.Own == nil || v.Own.Status != "improved" || len(v.Results) != 0 {
		t.Errorf("%+v", v)
	}
	v = compact.Verified{}
	r.call("verify_remediation", map[string]any{"id": c.ID}, &v)
	if v.Improved != 1 || len(v.Results) != 1 || v.Results[0].Finding != "f2" {
		t.Errorf("all: %+v", v)
	}
	fixes = compact.Remediation{}
	r.call("get_remediation", map[string]any{"id": c.ID, "verifiedOnly": true}, &fixes)
	if len(fixes.Fixes) != 11 {
		t.Errorf("the verification was not stored: %d", len(fixes.Fixes))
	}
	var got getComparisonOut
	r.call("get_comparison", map[string]any{}, &got)
	if len(got.Comparisons) != 1 || got.Comparisons[0].ID != c.ID {
		t.Errorf("recent: %+v", got)
	}
}

func TestViewports(t *testing.T) {
	r := newRig(t)
	var out compareViewportsOut
	r.call("compare_viewports", pages("viewports", []string{"desktop", "666x700"}), &out)
	if len(out.Comparisons) != 2 || out.Comparisons[0].Status != "done" || out.Comparisons[1].Status != "failed" || out.Comparisons[1].Error == "" {
		t.Errorf("%+v", out)
	}
	if res := r.call("compare_viewports", pages("viewports", []string{}), nil); !res.IsError {
		t.Error("no viewports accepted")
	}
}

func TestRefusals(t *testing.T) {
	r := newRig(t)
	for _, args := range []map[string]any{
		{"reference": "file:///etc/passwd", "target": "https://target.example"},
		pages("allowInternal", []string{"db:5432"}),
		pages("viewport", "1x1"),
		pages("waitMs", 999999),
	} {
		if res := r.call("compare_pages", args, nil); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
	if len(r.engine.requests) != 0 {
		t.Error("something was started")
	}
	r.call("compare_pages", map[string]any{"reference": "https://reference.example", "target": "http://localhost:3000"}, &compact.Comparison{})
	if a := r.engine.requests[0].Options.AllowInternal; len(a) != 1 || a[0] != "localhost:3000" {
		t.Errorf("allowed: %v", a)
	}
}

func TestScreenshot(t *testing.T) {
	r := newRig(t)
	id := r.compared()
	size := func(args map[string]any) (int, int, compact.Shot) {
		t.Helper()
		args["id"] = id
		var out compact.Shot
		res := r.call("get_screenshot", args, &out)
		for _, c := range res.Content {
			if i, ok := c.(*mcp.ImageContent); ok {
				img, err := png.Decode(bytes.NewReader(i.Data))
				if err != nil {
					t.Fatal(err)
				}
				return img.Bounds().Dx(), img.Bounds().Dy(), out
			}
		}
		t.Fatal("no image")
		return 0, 0, out
	}
	if w, h, out := size(map[string]any{}); w != 100 || h != 100 || out.Rect.Y != 110 {
		t.Errorf("finding in the target: %dx%d %+v", w, h, out)
	}
	if _, _, out := size(map[string]any{"image": "reference", "region": "r1", "padding": 0}); out.Rect != (model.Rect{X: 100, Y: 100, W: 20, H: 20}) {
		t.Errorf("region: %+v", out)
	}
	if w, h, out := size(map[string]any{"full": true, "maxSize": 300}); w != 144 || h != 300 || out.Scale != 0.2 {
		t.Errorf("full: %dx%d %+v", w, h, out)
	}
	for _, args := range []map[string]any{
		{"id": id, "image": "mask"}, {"id": id, "image": "diff"}, {"id": id, "image": "reference", "region": "r2"}, {"id": "../../x"},
		{"id": id, "rect": map[string]any{"x": 90000, "y": 0, "w": 5, "h": 5}},
	} {
		if res := r.call("get_screenshot", args, nil); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestExportStaysInTheDataDirectory(t *testing.T) {
	r := newRig(t)
	id := r.compared()
	var out exportOut
	r.call("export_report", map[string]any{"id": id, "format": "html"}, &out)
	r.call("export_report", map[string]any{"id": id, "format": "html"}, &out) // again
	if rel, err := filepath.Rel(r.store.Dir(), out.Path); err != nil || strings.HasPrefix(rel, "..") {
		t.Errorf("path: %s", out.Path)
	}
	if b, err := os.ReadFile(out.Path); err != nil || !bytes.Contains(b, []byte("data:image/png;base64,")) {
		t.Errorf("file: %v", err)
	}
	for _, args := range []map[string]any{{"id": "..", "format": "html"}, {"id": id, "format": "../x"}} {
		if res := r.call("export_report", args, nil); !res.IsError {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestProgressAndCancellation(t *testing.T) {
	r := newRig(t)
	r.compared()
	// Notifications arrive in order on the connection of the answer.
	r.client.Ping(context.Background(), nil)
	r.mu.Lock()
	if got := strings.Join(r.stages, " "); got != "queued capturing comparing analyzing verifying" {
		t.Errorf("stages: %s", got)
	}
	r.mu.Unlock()

	r.engine.block = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.client.CallTool(ctx, &mcp.CallToolParams{Name: "compare_pages", Arguments: pages()})
		close(done)
	}()
	<-r.engine.started
	cancel()
	<-done
	for {
		l, _ := r.store.List(context.Background(), 1, "")
		if l[0].Status == store.Cancelled {
			break
		}
	}
}

func TestHTTPNeedsTheToken(t *testing.T) {
	st, err := store.Open(context.Background(), store.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const token = "0123456789abcdef"
	h, err := server.RequireToken(token, Handler(New(Config{Engine: &fakeEngine{}, Store: st}), nil))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	res, err := http.Post(ts.URL, "application/json", strings.NewReader(`{}`))
	if err != nil || res.StatusCode != 401 {
		t.Errorf("without a token: %v %v", res, err)
	}
	client := &http.Client{Transport: bearer(token)}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ts.URL, HTTPClient: client}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if l, err := cs.ListTools(context.Background(), nil); err != nil || len(l.Tools) != 10 {
		t.Errorf("with the token: %v", err)
	}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestRemediateSite(t *testing.T) {
	r := newRig(t)
	var out compact.SiteRemediation
	r.call("remediate_site", map[string]any{"reference": "https://reference.example/", "target": "https://target.example/", "pages": []string{"/a"}, "viewports": []string{"desktop", "mobile"}}, &out)
	if !out.Improved || out.CSS != ".a { color: red; }" || len(r.asked.Viewports) != 2 || r.asked.Pages[0] != "/a" {
		t.Errorf("%+v %+v", out, r.asked)
	}
	for _, bad := range []map[string]any{
		{"reference": "ftp://reference.example/", "target": "https://target.example/"},
		{"reference": "https://reference.example/", "target": "https://target.example/", "pages": []string{"//other.example/"}},
		{"reference": "https://reference.example/", "target": "https://target.example/", "allowInternal": []string{"localhost:1"}},
	} {
		if res := r.call("remediate_site", bad, nil); !res.IsError {
			t.Errorf("accepted: %v", bad)
		}
	}
}
