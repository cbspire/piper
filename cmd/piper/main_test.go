package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/netguard"
	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/service"
)

type fakeEngine struct {
	mu       sync.Mutex
	requests []engine.Request
	config   engine.Config
	report   func(*model.Report)
	err      error
	block    func()
	asked    engine.VerifyRequest
	status   string
}

func (f *fakeEngine) Compare(ctx context.Context, r engine.Request) (*engine.Result, error) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.mu.Unlock()
	r.Progress("capturing")
	if f.block != nil {
		f.block()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.err != nil {
		return nil, f.err
	}
	o := r.Options
	o.Reference, o.Target = model.Credentials{}, model.Credentials{}
	rep := &model.Report{ID: r.ID, Group: r.Group, Options: o, Reference: model.Side{URL: r.Reference}, Target: model.Side{URL: r.Target}, Summary: model.Summary{Similarity: 1, Identical: true}}
	if f.report != nil {
		f.report(rep)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	return &engine.Result{Report: rep, Images: map[string]image.Image{model.ArtifactReference: img, model.ArtifactTarget: img}}, nil
}

func (f *fakeEngine) Verify(_ context.Context, q engine.VerifyRequest) (*engine.VerifyResult, error) {
	f.asked = q
	if f.err != nil {
		return nil, f.err
	}
	v := &model.Verification{Status: f.status, BeforePixels: 20, Restored: true}
	out := &engine.VerifyResult{}
	if f.status == "resolved" {
		out.Improved = 1
	}
	if q.CSS != "" {
		v.CSS, out.Own, out.Tried = q.CSS, v, q.Findings
		return out, nil
	}
	for i := range q.Report.Findings {
		if x := &q.Report.Findings[i]; x.Fix != nil && (len(q.Findings) == 0 || q.Findings[0] == x.ID) {
			x.Fix.Verification = v
			out.Tried = append(out.Tried, x.ID)
			q.Progress(1, 1)
		}
	}
	return out, nil
}

func different(r *model.Report) {
	r.Summary = model.Summary{Similarity: 0.98, Findings: 1, ChangedPixels: 20}
	r.Findings = []model.Finding{{ID: "f1", Title: "Colour differs", Severity: model.SeverityMedium, Cause: model.Cause{Summary: "color is red"}, Fix: &model.Fix{CSS: ".a{color:blue}"}}}
}

type rig struct {
	t        *testing.T
	engine   *fakeEngine
	env      map[string]string
	out, err bytes.Buffer
	stdin    io.Reader
	ctx      context.Context

	asked remediate.Request
	log   *remediate.Log
}

func (r *rig) remediate(_ context.Context, q remediate.Request) (*remediate.Log, error) {
	r.asked = q
	q.Progress("loading the pages")
	return r.log, r.engine.err
}

func newRig(t *testing.T) *rig {
	return &rig{t: t, engine: &fakeEngine{status: "resolved"}, env: map[string]string{"PIPER_DATA": filepath.Join(t.TempDir(), "data")}, ctx: context.Background()}
}

func (r *rig) run(args ...string) int {
	r.out.Reset()
	r.err.Reset()
	a := &app{stdin: r.stdin, stdout: &r.out, stderr: &r.err, getenv: func(k string) string { return r.env[k] },
		newEngine:  func(c engine.Config) service.Engine { r.engine.config = c; return r.engine },
		remediator: func(service.Engine, string) remediate.Runner { return r.remediate }}
	return a.main(r.ctx, args)
}

func (r *rig) want(code int, args ...string) {
	r.t.Helper()
	if got := r.run(args...); got != code {
		r.t.Errorf("%v: exit code %d, want %d\n%s%s", args, got, code, r.out.String(), r.err.String())
	}
}

const (
	ref = "https://reference.example/"
	tgt = "https://target.example/"
)

func TestExitCodes(t *testing.T) {
	r := newRig(t)
	r.want(0, "compare", ref, tgt)
	r.want(0, "compare", ref, tgt, "--fail-on", "any")

	r.engine.report = different
	for _, c := range []struct {
		code int
		args []string
	}{
		{1, nil},
		{1, []string{"--fail-on", "any"}}, {1, []string{"--fail-on", "low"}}, {1, []string{"--fail-on", "medium"}},
		{0, []string{"--fail-on", "high"}}, {0, []string{"--fail-on", "none"}},
		{0, []string{"--max-diff", "3"}}, {1, []string{"--max-diff", "1"}}, {1, []string{"--max-diff", "0"}},
		{1, []string{"--max-diff", "3", "--fail-on", "medium"}},
	} {
		r.want(c.code, append([]string{"compare", ref, tgt, "--no-save"}, c.args...)...)
	}

	r.engine.err = errors.New("target: no answer")
	r.want(3, "compare", ref, tgt)
	if !strings.Contains(r.err.String(), "desktop: target: no answer") {
		t.Error(r.err.String())
	}
	r.engine.err = fmt.Errorf("target: %w", netguard.ErrBlocked)
	r.want(3, "compare", ref, "http://localhost:3000/")
	if !strings.Contains(r.err.String(), "--allow-internal localhost:3000") {
		t.Error(r.err.String())
	}

	r.engine.err = nil
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx, r.engine.block = ctx, cancel
	r.want(130, "compare", ref, tgt)
}

func TestUsageErrors(t *testing.T) {
	r := newRig(t)
	for _, args := range [][]string{
		{}, {"nope"}, {"compare"}, {"compare", ref}, {"compare", ref, tgt, "extra"}, {"compare", "file:///etc/passwd", tgt},
		{"compare", ref, tgt, "--nope"}, {"compare", ref, tgt, "--viewport", "5"}, {"compare", ref, tgt, "--viewport", "9999x9999"},
		{"compare", ref, tgt, "--format", "pdf"}, {"compare", ref, tgt, "--format", "json,text"}, {"compare", ref, tgt, "--threshold", "2"},
		{"compare", ref, tgt, "--fail-on", "x"}, {"compare", ref, tgt, "--max-diff", "-1"}, {"compare", ref, tgt, "--max-diff", "NaN"},
		{"compare", ref, tgt, "--header", "nocolon"}, {"compare", ref, tgt, "--cookie", "x"}, {"compare", ref, tgt, "--ignore-region", "1,2,3"},
		{"compare", ref, tgt, "--timeout", "1ms"}, {"compare", ref, tgt, "--concurrency", "0"}, {"compare", ref, tgt, "--header", "Host: x"},
		{"show"}, {"show", "a", "--severity", "x"}, {"show", "a", "f1", "--limit", "3"}, {"show", "a", "--limit", "0"}, {"show", "a", "b", "c"},
		{"compare", ref, tgt, "--json", "--format", "json"}, {"compare", ref, tgt, "--verify-budget", "0s"}, {"fix"}, {"export", "a", "--json", "--output", "-"},
		{"verify"}, {"verify", "a", "--css", "-"}, {"verify", "a", "f1", "--severity", "low"}, {"verify", "a", "--limit", "-1"},
		{"screenshot"}, {"screenshot", "a", "f1", "--full"}, {"screenshot", "a", "--side", "mask"}, {"screenshot", "a", "--rect", "1,2"}, {"screenshot", "a", "--output", "-"}, {"list", "--limit", "0"},
		{"serve", "--addr", "0.0.0.0:1"}, {"serve", "--addr", ":1"}, {"mcp", "--http", "127.0.0.1:0"}, {"mcp", "extra"},
	} {
		r.want(2, args...)
	}
	if len(r.engine.requests) != 0 {
		t.Error("something was started")
	}
	r.want(2, "compare", ref, tgt, "--header", "topsecretvalue")
	if strings.Contains(r.err.String(), "topsecretvalue") {
		t.Error("a malformed header was printed")
	}
}

func TestHelp(t *testing.T) {
	r := newRig(t)
	r.want(0, "help")
	for _, c := range commands {
		if !strings.Contains(r.out.String(), c.name) {
			t.Errorf("%s is not in the help", c.name)
		}
	}
	for _, c := range commands {
		r.want(0, c.name, "--help")
		first := r.out.String()
		r.want(0, "help", c.name)
		if first != r.out.String() || !strings.Contains(first, "Usage: piper "+c.name) || r.err.Len() > 0 {
			t.Errorf("%s: %s%s", c.name, first, r.err.String())
		}
	}
	r.want(0, "version")
	r.want(0, "--version")
}

func TestFlagsAnywhere(t *testing.T) {
	for _, args := range [][]string{
		{"-x", "1", "a", "b"}, {"a", "-x", "1", "b"}, {"a", "b", "--x=1"}, {"-x", "1", "--", "a", "b"},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		x := fs.Int("x", 0, "")
		got, err := parse(fs, args, "A", "B")
		if err != nil || *x != 1 || strings.Join(got, " ") != "a b" {
			t.Errorf("%v: %v %d %v", args, got, *x, err)
		}
	}
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	if got, err := parse(fs, []string{"a", "--", "-b"}, "A", "B"); err != nil || got[1] != "-b" {
		t.Errorf("after --: %v %v", got, err)
	}
}

func TestCompareOptions(t *testing.T) {
	r := newRig(t)
	file := filepath.Join(t.TempDir(), "headers")
	os.WriteFile(file, []byte("# comment\nAccept-Language: en\n\nreference Authorization: Bearer r\ntarget Cookie: a=1; b=2\n"), 0o600)
	r.want(0, "compare", "--viewport", "desktop,800x600@2", ref, "--viewport", "mobile", tgt, "--ignore", ".a, .b", "--ignore-region", "1,2,3,4", "--hide", "#c",
		"--verify", "--verify-budget", "2m", "--wait", "2s", "--headers-file", file, "--target-header", "X-Env: beta:1", "--cookie", "c=d=e", "--allow-internal", "db:1,db:2", "--no-sandbox", "--no-save")
	if len(r.engine.requests) != 3 {
		t.Fatalf("%d comparisons", len(r.engine.requests))
	}
	o := r.engine.requests[0].Options
	if !o.Verify || o.VerifyBudget.Minutes() != 2 || o.WaitExtra.Seconds() != 2 || len(o.IgnoreSelectors) != 1 || o.IgnoreRegions[0] != (model.Rect{X: 1, Y: 2, W: 3, H: 4}) || len(o.AllowInternal) != 2 {
		t.Errorf("%+v", o)
	}
	if o.Reference.Headers["Authorization"] != "Bearer r" || o.Target.Headers["Authorization"] != "" || o.Target.Headers["X-Env"] != "beta:1" ||
		o.Reference.Headers["Accept-Language"] != "en" || len(o.Target.Cookies) != 3 || len(o.Reference.Cookies) != 1 || o.Target.Cookies[2].Value != "d=e" {
		t.Errorf("reference %+v, target %+v", o.Reference, o.Target)
	}
	if !r.engine.config.NoSandbox || !strings.Contains(r.err.String(), "without its sandbox") {
		t.Error("no warning about the sandbox")
	}
}

func TestOutput(t *testing.T) {
	r := newRig(t)
	r.engine.report = different
	dir := filepath.Join(t.TempDir(), "out")
	r.want(1, "compare", ref, tgt, "--output", dir, "--format", "json,html,markdown,text", "--no-save")
	for _, f := range []string{"report.json", "report.html", "report.md", "report.txt", "reference.png", "target.png"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || fi.Size() == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	if !strings.Contains(r.out.String(), "Colour differs") {
		t.Error("no summary")
	}
	r.want(1, "compare", ref, tgt, "--output", dir, "--viewport", "desktop,mobile,1440x901", "--no-save", "--quiet")
	for _, d := range []string{"desktop", "mobile", "1440x901"} {
		if _, err := os.Stat(filepath.Join(dir, d, "report.html")); err != nil {
			t.Error(err)
		}
	}
	if r.out.Len()+r.err.Len() != 0 {
		t.Errorf("not quiet: %s%s", r.out.String(), r.err.String())
	}

	r.want(1, "compare", ref, tgt, "--format", "json", "--no-save")
	var rep model.Report
	if err := json.Unmarshal(r.out.Bytes(), &rep); err != nil || len(rep.Findings) != 1 {
		t.Errorf("standard output is not only JSON: %v", err)
	}
	r.want(1, "compare", ref, tgt, "--format", "json", "--viewport", "desktop,mobile", "--no-save")
	var all []model.Report
	if err := json.Unmarshal(r.out.Bytes(), &all); err != nil || len(all) != 2 {
		t.Errorf("several viewports: %v", err)
	}
}

func TestHistory(t *testing.T) {
	r := newRig(t)
	r.want(0, "list")
	r.engine.report = different
	r.want(1, "compare", "https://u:pw@reference.example/?token=abcdefgh", tgt)
	id := r.engine.requests[0].ID
	r.want(0, "list")
	if s := r.out.String(); !strings.Contains(s, id) || strings.Contains(s, "abcdefgh") || strings.Contains(s, "pw@") {
		t.Errorf("list: %s", s)
	}
	if !strings.Contains(r.out.String(), id) {
		t.Errorf("list: %s", r.out.String())
	}
	r.want(0, "show", id)
	if !strings.Contains(r.out.String(), "Colour differs") {
		t.Error(r.out.String())
	}
	r.want(0, "show", id, "f1")
	if !strings.Contains(r.out.String(), "color is red") {
		t.Error(r.out.String())
	}
	r.want(3, "show", "aaaaaaaaaa")
	r.want(3, "show", "../../etc")

	file := filepath.Join(t.TempDir(), "r.html")
	r.want(0, "export", id, "--output", file)
	r.want(3, "export", id, "--output", file)
	r.want(0, "export", id, "--output", file, "--force")
	r.want(0, "export", id, "--format", "markdown", "--output", "-")
	if !strings.HasPrefix(r.out.String(), "### Visual comparison") {
		t.Error(r.out.String())
	}

	r.want(0, "verify", id)
	if !strings.Contains(r.err.String(), "1 of 1 fixes tried") {
		t.Errorf("progress: %s", r.err.String())
	}
	r.want(0, "verify", id, "f1", "--target-header", "Authorization: Bearer t")
	if r.engine.asked.CSS != "" || r.engine.asked.Credentials.Headers["Authorization"] != "Bearer t" {
		t.Errorf("%+v", r.engine.asked)
	}
	r.stdin = strings.NewReader("a{}")
	r.want(0, "verify", id, "f1", "--css", "-")
	if r.engine.asked.CSS != "a{}" {
		t.Errorf("css: %q", r.engine.asked.CSS)
	}
	r.engine.status = "unchanged"
	r.want(1, "verify", id, "f1")
	r.engine.status = "failed"
	r.want(3, "verify", id, "f1")
}

// TestAgentWorkflow follows "piper help agents": only standard output, and only
// JSON.
func TestAgentWorkflow(t *testing.T) {
	r := newRig(t)
	r.engine.report = func(rep *model.Report) {
		different(rep)
		rep.Findings[0].Regions = []string{"r1"}
		rep.Findings[0].Target = &model.ElementRef{Selector: "#b", HTML: strings.Repeat("x", 5000), Rect: model.Rect{W: 4, H: 4}}
		rep.Findings[0].Fix.Selector, rep.Findings[0].Fix.Declarations = ".a", []model.Declaration{{Property: "color", Value: "blue"}}
		rep.Regions = []model.Region{{ID: "r1", Target: &model.Rect{X: 2, Y: 2, W: 2, H: 2}}}
		for i := 2; i <= 30; i++ {
			rep.Findings = append(rep.Findings, model.Finding{ID: fmt.Sprint("f", i), Severity: model.SeverityLow, Category: model.CategoryLayout})
		}
	}
	answer := func(code int, v any, args ...string) {
		t.Helper()
		r.want(code, append(args, "--json")...)
		if r.err.Len() > 0 {
			t.Errorf("%v: standard error: %s", args, r.err.String())
		}
		if !strings.HasPrefix(r.out.String(), `{"schema":"piper.compact/1",`) || strings.Count(r.out.String(), "\n") != 1 {
			t.Errorf("%v: %.200s", args, r.out.String())
		}
		if err := json.Unmarshal(r.out.Bytes(), v); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	var made struct {
		Saved       bool
		Comparisons []compact.Comparison
	}
	answer(1, &made, "compare", ref, tgt, "--viewport", "desktop,mobile")
	if !made.Saved || len(made.Comparisons) != 2 || len(made.Comparisons[0].Top) != 5 || made.Comparisons[0].Status != "done" || r.engine.requests[0].Options.Verify {
		t.Errorf("compare: %+v", made)
	}
	id := made.Comparisons[0].ID

	var list struct {
		Comparisons []compact.Comparison
		Truncated   bool
	}
	answer(0, &list, "list", "--limit", "1")
	if len(list.Comparisons) != 1 || !list.Truncated {
		t.Errorf("list: %+v", list)
	}
	var page struct {
		Comparison compact.Comparison
		compact.Page
	}
	answer(0, &page, "show", id)
	if page.Total != 30 || len(page.Differences) != 20 || page.NextOffset != 20 || page.Comparison.ID != id {
		t.Errorf("show: %+v", page)
	}
	page.Page = compact.Page{}
	answer(0, &page, "show", id, "--severity", "high,low", "--category", "layout", "--offset", "20")
	if page.Total != 29 || len(page.Differences) != 9 || page.NextOffset != 0 {
		t.Errorf("filters: %+v", page.Page)
	}
	var raw struct{ compact.Raw }
	answer(0, &raw, "show", id, "--regions")
	if raw.Total != 1 || raw.Regions[0].ID != "r1" {
		t.Errorf("regions: %+v", raw)
	}
	answer(0, &raw, "show", id, "--suppressed")
	r.want(2, "show", id, "--suppressed", "--severity", "low")
	var one compact.Inspection
	answer(0, &one, "show", id, "f1")
	if len(one.Target.HTML) > 700 || !one.Truncated || one.Proposed.CSS != ".a{color:blue}" {
		t.Errorf("inspect: %+v", one)
	}

	dir := t.TempDir()
	var shot struct {
		Path          string
		Width, Height int
	}
	answer(0, &shot, "screenshot", id, "f1", "--padding", "0", "--output", filepath.Join(dir, "a.png"))
	if fi, err := os.Stat(shot.Path); err != nil || fi.Size() == 0 || shot.Width != 2 {
		t.Errorf("screenshot: %+v %v", shot, err)
	}

	var verified compact.Verified
	answer(0, &verified, "verify", id, "--severity", "medium", "--limit", "3", "--verify-budget", "10s")
	if verified.Improved != 1 || verified.Results[0].Finding != "f1" || r.engine.asked.Limit != 3 || r.engine.asked.Budget.Seconds() != 10 {
		t.Errorf("verify: %+v, asked %+v", verified, r.engine.asked)
	}
	var fixes compact.Remediation
	answer(0, &fixes, "fix", id)
	if len(fixes.Fixes) != 1 || fixes.Fixes[0].Verification.Status != "resolved" || fixes.Fixes[0].Changes[0].Value != "blue" {
		t.Errorf("the verification was not stored: %+v", fixes)
	}
	r.want(0, "fix", id)
	if r.out.String() != "/* f1, resolved */\n.a{color:blue}\n" {
		t.Errorf("css: %q", r.out.String())
	}
	r.stdin = strings.NewReader("b{}")
	answer(0, &verified, "verify", id, "f1", "--css", "-")
	if verified.Own == nil {
		t.Errorf("own css: %+v", verified)
	}
	var file struct{ Path string }
	answer(0, &file, "export", id, "--output", filepath.Join(dir, "r.html"))

	// Errors are JSON too, alone on standard error.
	failure := func(code int, name string, args ...string) {
		t.Helper()
		r.want(code, append(args, "--json")...)
		var e struct{ Error, Code string }
		if err := json.Unmarshal(r.err.Bytes(), &e); err != nil || e.Code != name || e.Error == "" {
			t.Errorf("%v: %s, want %s", args, r.err.String(), name)
		}
	}
	failure(2, "usage", "show")
	failure(2, "usage", "nope")
	failure(2, "usage", "show", id, "--nope")
	failure(3, "not_found", "show", "aaaaaaaaaa")
	failure(3, "not_found", "show", id, "f99")
	failure(3, "not_found", "screenshot", id, "r9")
	failure(3, "other_side", "screenshot", id, "r1", "--side", "reference")
	failure(3, "exists", "screenshot", id, "f1", "--output", filepath.Join(dir, "a.png"))
	failure(3, "no_fix", "fix", id, "f2")
	r.engine.status = "failed"
	failure(3, "not_measured", "verify", id)
	r.engine.err = engine.ErrTargetChanged
	failure(3, "target_changed", "verify", id)
	r.engine.err = fmt.Errorf("target: %w", netguard.ErrBlocked)
	failure(3, "blocked", "compare", ref, tgt)

	r.want(0, "help", "agents")
	for _, c := range []string{"compare", "show", "screenshot", "verify", "fix"} {
		if !strings.Contains(r.out.String(), "piper "+c) {
			t.Errorf("%s is not in the guide", c)
		}
	}
}

func TestServeStops(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.ctx = ctx
	r.env["PIPER_TOKEN"] = "0123456789abcdef"
	// The context is over, so opening the history already stops.
	if code := r.run("serve", "--addr", "127.0.0.1:0"); code != exitInterrupted && code != exitOK {
		t.Errorf("serve: %d %s", code, r.err.String())
	}
}

func TestRemediate(t *testing.T) {
	r := newRig(t)
	good := &remediate.Log{Schema: remediate.Schema, Improved: true, Valid: true, Before: 0.9, After: 0.98, CSS: "/* 1 */\n.a { color: red; }\n",
		Iterations: []*remediate.Iteration{{Number: 1, Title: "Colour", CSS: ".a { color: red; }", Accepted: true}}}
	r.log = good
	dir := filepath.Join(t.TempDir(), "out")
	r.want(0, "remediate", ref, tgt, "--page", "/a", "--page", "/b", "--validate-page", "/c", "--viewport", "desktop,mobile", "--hide", ".cookie", "--max-iterations", "7", "--output", dir, "--json")
	if q := r.asked; len(q.Pages) != 2 || q.ValidatePages[0] != "/c" || len(q.Viewports) != 2 || q.MaxIterations != 7 || q.Options.HideSelectors[0] != ".cookie" {
		t.Errorf("%+v", q)
	}
	var out compact.SiteRemediation
	if err := json.Unmarshal(r.out.Bytes(), &out); err != nil || !out.Improved || out.CSS != good.CSS || out.Output != dir || !strings.HasPrefix(r.out.String(), `{"schema":"piper.compact/1"`) {
		t.Errorf("%v %s", err, r.out.String())
	}
	for _, name := range remediationFiles {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || len(b) == 0 {
			t.Errorf("%s: %v", name, err)
		}
	}
	r.want(3, "remediate", ref, tgt, "--output", dir) // the files are there
	r.log = &remediate.Log{Before: 0.9, After: 0.9, StopReason: "no other fix gives a reliable improvement"}
	r.want(1, "remediate", ref, tgt, "--output", dir, "--force")
	if _, err := os.Stat(filepath.Join(dir, "patch.css")); err == nil {
		t.Error("the patch of the earlier run is still there")
	}
	r.want(1, "remediate", ref, tgt)
	r.want(2, "remediate", ref)
	r.want(2, "remediate", ref, tgt, "--page", "https://other.example/")
	r.want(2, "remediate", ref, tgt, "--max-iterations", "0")
	r.want(2, "remediate", ref, tgt, "--viewport", "huge")
	r.engine.err = errors.New("no answer")
	r.want(3, "remediate", ref, tgt)
}
