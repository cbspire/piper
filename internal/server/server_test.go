package server

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/store"
)

const (
	token  = "0123456789abcdef"
	create = `{"reference":"https://reference.example/?token=abcdefgh","target":"https://target.example/"}`
)

type fakeEngine struct {
	compare  func(ctx context.Context, r engine.Request) error
	verify   func(ctx context.Context) error
	requests chan engine.Request
}

func (f *fakeEngine) Compare(ctx context.Context, r engine.Request) (*engine.Result, error) {
	f.requests <- r
	r.Progress("capturing")
	if f.compare != nil {
		if err := f.compare(ctx, r); err != nil {
			return nil, err
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	return &engine.Result{
		Report: &model.Report{ID: r.ID, Schema: model.SchemaVersion, Options: r.Options, Findings: []model.Finding{
			{ID: "f1", Title: "<script>x</script>", Cause: model.Cause{Status: model.CauseProbable}, Fix: &model.Fix{CSS: "a{}"}}, {ID: "f2"}}},
		Images: map[string]image.Image{model.ArtifactReference: img, model.ArtifactTarget: img},
	}, nil
}

func (f *fakeEngine) Verify(ctx context.Context, q engine.VerifyRequest) (*engine.VerifyResult, error) {
	id := "f1"
	if len(q.Findings) > 0 {
		id = q.Findings[0]
	}
	if id != "f1" && id != "f2" {
		return nil, engine.ErrNoFinding
	}
	if id == "f2" && q.CSS == "" {
		return nil, engine.ErrNoCSS
	}
	if f.verify != nil {
		if err := f.verify(ctx); err != nil {
			return nil, err
		}
	}
	v := &model.Verification{Status: "resolved", CSS: q.CSS}
	if q.CSS != "" {
		return &engine.VerifyResult{Own: v, Improved: 1, Tried: q.Findings}, nil
	}
	q.Report.Findings[0].Cause.Status = model.CauseConfirmed
	q.Report.Findings[0].Fix.Verification = v
	return &engine.VerifyResult{Improved: 1, Tried: []string{"f1"}}, nil
}

type rig struct {
	t      *testing.T
	s      *Server
	engine *fakeEngine
	host   string
	header http.Header
}

func newRig(t *testing.T, change func(*Config)) *rig {
	t.Helper()
	st, err := store.Open(context.Background(), store.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	e := &fakeEngine{requests: make(chan engine.Request, 100)}
	c := Config{Engine: e, Store: st, Version: "test", Browser: func() string { return "/bin/chromium" }}
	if change != nil {
		change(&c)
	}
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); st.Close() })
	return &rig{t: t, s: s, engine: e, host: "127.0.0.1:7373", header: http.Header{}}
}

func (r *rig) do(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(method, "http://"+r.host+path, strings.NewReader(body))
	req.Host = r.host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range r.header {
		req.Header[k] = v
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	r.s.Handler().ServeHTTP(w, req)
	return w
}

func (r *rig) want(code int, w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	r.t.Helper()
	if w.Code != code {
		r.t.Errorf("got %d %s, want %d", w.Code, w.Body, code)
	}
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("%v in %s", err, w.Body)
	}
	return v
}

type created struct {
	Group       string
	Comparisons []store.Record
}

func (r *rig) wait(id string, want store.Status) store.Record {
	r.t.Helper()
	for range 500 {
		rec := decode[store.Record](r.t, r.do("GET", "/api/comparisons/"+id, ""))
		if rec.Status == want {
			return rec
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatalf("%s never became %s", id, want)
	return store.Record{}
}

func TestComparisonLifecycle(t *testing.T) {
	r := newRig(t, nil)
	body := `{"reference":"https://u:pw@reference.example/?token=abcdefgh","target":"https://target.example/","viewports":[{"width":800,"height":600},{"name":"mobile","width":390,"height":844,"dpr":2,"mobile":true}],
		"options":{"threshold":0.2},"credentials":{"target":{"headers":{"Authorization":"Bearer x"}}}}`
	c := decode[created](t, r.want(202, r.do("POST", "/api/comparisons", body)))
	if len(c.Comparisons) != 2 || c.Comparisons[0].Group != c.Group || c.Comparisons[0].Viewport.Name != "800x600" || c.Comparisons[0].Viewport.DPR != 1 {
		t.Fatalf("%+v", c)
	}
	if u := c.Comparisons[0].Reference; u != "https://reference.example/?token=REDACTED" {
		t.Errorf("stored url: %s", u)
	}
	q := <-r.engine.requests
	if q.Reference != "https://u:pw@reference.example/?token=abcdefgh" || q.Options.Threshold != 0.2 || q.Options.MinRegionArea != 4 || q.Options.Target.Headers["Authorization"] != "Bearer x" {
		t.Errorf("request: %+v", q)
	}
	id := c.Comparisons[0].ID
	r.wait(id, store.Done)
	r.wait(c.Comparisons[1].ID, store.Done)
	base := "/api/comparisons/" + id
	if rep := decode[model.Report](t, r.want(200, r.do("GET", base+"/report", ""))); rep.ID != id {
		t.Errorf("report: %+v", rep)
	}
	img := r.want(200, r.do("GET", base+"/artifacts/reference.png", ""))
	if img.Header().Get("Content-Type") != "image/png" || img.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("artifact headers: %v", img.Header())
	}
	for _, p := range []string{"/artifacts/report.json", "/artifacts/..%2f..%2fpiper.db", "/artifacts/mask.png"} {
		r.want(404, r.do("GET", base+p, ""))
	}
	r.want(404, r.do("GET", "/api/comparisons/..%2f..%2fx/report", ""))
	for _, f := range []string{"json", "html", "markdown"} {
		w := r.want(200, r.do("GET", base+"/export?format="+f, ""))
		if !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("%s is not a download", f)
		}
	}
	r.want(400, r.do("GET", base+"/export?format=exe", ""))
	if l := decode[created](t, r.do("GET", "/api/comparisons?limit=1", "")); len(l.Comparisons) != 1 {
		t.Errorf("list: %d", len(l.Comparisons))
	}
	r.want(400, r.do("GET", "/api/comparisons?limit=-1", ""))

	if v := decode[model.Verification](t, r.want(200, r.do("POST", base+"/findings/f1/verify", "{}"))); v.Status != "resolved" {
		t.Errorf("verification: %+v", v)
	}
	if rep := decode[model.Report](t, r.do("GET", base+"/report", "")); rep.Findings[0].Fix.Verification == nil || rep.Findings[0].Cause.Status != model.CauseConfirmed {
		t.Error("verification of the proposed fix, or the status of its cause, not stored")
	}
	r.want(200, r.do("POST", base+"/findings/f2/verify", `{"css":"b{}"}`)) // no fix proposed
	r.want(400, r.do("POST", base+"/findings/f2/verify", "{}"))            // and nothing to try
	r.want(404, r.do("POST", base+"/findings/f7/verify", "{}"))
	r.engine.verify = func(context.Context) error { return errors.New("no connection") }
	r.want(502, r.do("POST", base+"/findings/f1/verify", "{}"))

	r.want(204, r.do("DELETE", base, ""))
	r.want(404, r.do("GET", base, ""))
}

func TestVerifyInTheBackground(t *testing.T) {
	r := newRig(t, nil)
	hold, verifying := make(chan struct{}), make(chan struct{}, 9)
	r.engine.verify = func(ctx context.Context) error {
		verifying <- struct{}{}
		select {
		case <-hold:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	id := decode[created](t, r.want(202, r.do("POST", "/api/comparisons", create))).Comparisons[0].ID
	r.wait(id, store.Done)
	base := "/api/comparisons/" + id
	idle := func() store.Record {
		t.Helper()
		for range 500 {
			if rec := decode[store.Record](t, r.do("GET", base, "")); rec.Stage == "" {
				return rec
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the verification never ended")
		return store.Record{}
	}

	r.want(404, r.do("POST", "/api/comparisons/aaaaaaaaaa/verify", "{}"))
	r.want(404, r.do("POST", base+"/verify", `{"findings":["f9"]}`))
	rec := decode[store.Record](t, r.want(202, r.do("POST", base+"/verify", `{"findings":["f1"]}`)))
	if rec.Status != store.Done || rec.Stage != "verifying" {
		t.Errorf("record %+v", rec)
	}
	<-verifying
	r.want(200, r.do("GET", base+"/report", "")) // the report can be read meanwhile
	r.want(409, r.do("POST", base+"/verify", "{}"))
	hold <- struct{}{}
	if rec := idle(); rec.Error != "" {
		t.Errorf("error %q", rec.Error)
	}
	rep := decode[model.Report](t, r.want(200, r.do("GET", base+"/report", "")))
	if rep.Findings[0].Cause.Status != model.CauseConfirmed || rep.Findings[0].Fix.Verification == nil {
		t.Errorf("not stored: %+v", rep.Findings[0])
	}

	// Like a running comparison, it is cancelled before it is deleted.
	r.want(202, r.do("POST", base+"/verify", "{}"))
	<-verifying
	r.want(409, r.do("DELETE", base, ""))
	r.want(200, r.do("POST", base+"/cancel", ""))
	if rec := idle(); rec.Status != store.Done {
		t.Errorf("cancelled: %+v", rec)
	}
	r.want(204, r.do("DELETE", base, ""))

	r.engine.verify = func(context.Context) error { return engine.ErrTargetChanged }
	id = decode[created](t, r.want(202, r.do("POST", "/api/comparisons", create))).Comparisons[0].ID
	r.wait(id, store.Done)
	base = "/api/comparisons/" + id
	r.want(202, r.do("POST", base+"/verify", "{}"))
	if rec := idle(); rec.Status != store.Done || !strings.Contains(rec.Error, "changed") {
		t.Errorf("record %+v", rec)
	}
	r.want(409, r.do("POST", base+"/findings/f1/verify", "{}"))
}

func TestValidation(t *testing.T) {
	r := newRig(t, nil)
	for body, code := range map[string]int{
		`{"reference":"file:///etc/passwd","target":"https://target.example"}`:                                             400,
		`{"reference":"https://reference.example"}`:                                                                        400,
		`{"reference":"https://reference.example","target":"https://target.example","viewports":[{"width":1,"height":1}]}`: 400,
		`{"reference":"https://reference.example","target":"https://target.example","options":{"timeout":1}}`:              400,
		`{"reference":"https://reference.example","target":"https://target.example","options":{"nope":1}}`:                 400,
		`{"reference":"https://reference.example","target":"https://target.example","project":"../x"}`:                     400,
		`{"reference":"https://reference.example","target":"https://target.example","options":{"allowInternal":["db"]}}`:   403,
		`{`: 400, `{} {}`: 400, `{"a":"` + strings.Repeat("x", maxBody) + `"}`: 413,
	} {
		if w := r.do("POST", "/api/comparisons", body); w.Code != code {
			t.Errorf("%.120s: got %d %s, want %d", body, w.Code, w.Body, code)
		}
	}
	r.want(415, r.do("POST", "/api/comparisons", create, "Content-Type", "text/plain"))
	r.want(404, r.do("GET", "/api/nope", ""))
	if len(r.engine.requests) != 0 {
		t.Error("something was started")
	}
}

func TestHostAndOrigin(t *testing.T) {
	r := newRig(t, nil)
	for host, code := range map[string]int{
		"localhost:7373": 200, "127.0.0.1": 200, "[::1]:7373": 200,
		"rebind.example:7373": 403, "127.0.0.1.rebind.example": 403, "": 403, "10.0.0.1": 403,
	} {
		r.host = host
		req := httptest.NewRequest("GET", "http://127.0.0.1/api/health", nil)
		req.Host = host
		w := httptest.NewRecorder()
		r.s.Handler().ServeHTTP(w, req)
		if w.Code != code {
			t.Errorf("host %q: %d", host, w.Code)
		}
	}
	r.host = "localhost:7373"
	for _, h := range [][2]string{
		{"Origin", "https://evil.example"}, {"Origin", "null"}, {"Origin", "http://localhost:1"},
		{"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"},
	} {
		r.want(403, r.do("POST", "/api/comparisons", create, h[0], h[1]))
	}
	r.want(202, r.do("POST", "/api/comparisons", create, "Origin", "http://localhost:7373"))
	r.want(202, r.do("POST", "/api/comparisons", create, "Sec-Fetch-Site", "same-origin"))
	for _, h := range []string{"Content-Security-Policy", "X-Frame-Options", "Referrer-Policy"} {
		if r.do("GET", "/", "").Header().Get(h) == "" {
			t.Errorf("no %s", h)
		}
	}
}

func TestToken(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Token = token; c.Addr = "0.0.0.0:7373" })
	r.host = "piper.example"
	h := decode[map[string]any](t, r.want(200, r.do("GET", "/api/health", "")))
	if h["authRequired"] != true || h["chromium"] != "" {
		t.Errorf("health: %v", h)
	}
	for _, p := range []string{"/api/comparisons", "/api/projects", "/api/comparisons/aaaaaaaa/report", "/api/x"} {
		r.want(401, r.do("GET", p, ""))
	}
	r.want(401, r.do("POST", "/api/comparisons", create))
	r.want(200, r.do("GET", "/api/comparisons", "", "Authorization", "Bearer "+token))
	r.want(401, r.do("GET", "/api/comparisons", "", "Cookie", cookieName+"="+token))

	w := r.want(204, r.do("POST", "/api/session", `{"token":"`+token+`"}`))
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || strings.Contains(c.Value, token) {
		t.Errorf("cookie: %+v", c)
	}
	r.want(200, r.do("GET", "/api/comparisons", "", "Cookie", c.Name+"="+c.Value))

	for range 10 {
		r.want(401, r.do("POST", "/api/session", `{"token":"wrong"}`))
	}
	r.want(429, r.do("POST", "/api/session", `{"token":"`+token+`"}`))
	r.want(429, r.do("GET", "/api/comparisons", "", "Authorization", "Bearer "+token))
	r.want(200, r.do("GET", "/api/comparisons", "", "Cookie", c.Name+"="+c.Value)) // who is signed in is not locked out
}

func TestCheckAddr(t *testing.T) {
	for _, c := range []struct {
		addr, token string
		ok          bool
	}{
		{"127.0.0.1:7373", "", true}, {"localhost:0", "", true}, {"[::1]:1", "", true},
		{"0.0.0.0:7373", "", false}, {":7373", "", false}, {"192.168.1.2:80", "", false}, {"piper.example:80", "", false},
		{"0.0.0.0:7373", "short", false}, {"127.0.0.1:7373", "short", false}, {"0.0.0.0:7373", token, true}, {"nonsense", token, false},
	} {
		if err := CheckAddr(c.addr, c.token); (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.addr, c.token, err)
		}
	}
}

func TestCancelAndQueueLimit(t *testing.T) {
	r := newRig(t, func(c *Config) { c.QueueLimit = 2 })
	r.engine.compare = func(ctx context.Context, _ engine.Request) error { <-ctx.Done(); return ctx.Err() }
	a := decode[created](t, r.want(202, r.do("POST", "/api/comparisons", create))).Comparisons[0].ID
	r.want(202, r.do("POST", "/api/comparisons", create))
	r.want(429, r.do("POST", "/api/comparisons", create))
	r.want(409, r.do("GET", "/api/comparisons/"+a+"/report", ""))
	r.want(409, r.do("DELETE", "/api/comparisons/"+a, ""))
	rec := decode[store.Record](t, r.want(200, r.do("POST", "/api/comparisons/"+a+"/cancel", "")))
	if rec.Status != store.Cancelled {
		t.Errorf("cancelled: %+v", rec)
	}
	for range 500 { // the place is free once the job has ended
		if w := r.do("POST", "/api/comparisons", create); w.Code == 202 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the place was not released")
}

func TestFailureIsRecorded(t *testing.T) {
	r := newRig(t, nil)
	r.engine.compare = func(context.Context, engine.Request) error { return errors.New("target: no answer") }
	id := decode[created](t, r.do("POST", "/api/comparisons", create)).Comparisons[0].ID
	if rec := r.wait(id, store.Failed); rec.Error != "target: no answer" {
		t.Errorf("%+v", rec)
	}
}

func TestShutdownCancelsBrowsers(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Addr = "127.0.0.1:0" })
	r.engine.compare = func(ctx context.Context, _ engine.Request) error { <-ctx.Done(); return ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, done := make(chan net.Addr, 1), make(chan error, 1)
	go func() { done <- r.s.Run(ctx, func(a net.Addr) { addr <- a }) }()
	res, err := http.Post("http://"+(<-addr).String()+"/api/comparisons", "application/json", strings.NewReader(create))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var c created
	json.Unmarshal(b, &c)
	<-r.engine.requests
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop")
	}
	if rec, _ := r.s.cfg.Store.Get(context.Background(), c.Comparisons[0].ID); rec.Status != store.Cancelled {
		t.Errorf("%+v", rec)
	}
}

func TestProjects(t *testing.T) {
	r := newRig(t, nil)
	p := decode[store.Project](t, r.want(201, r.do("POST", "/api/projects", `{"name":"Shop","reference":"https://reference.example","target":"https://target.example","options":{"threshold":0.3}}`)))
	if p.ID == "" || p.Options.Threshold != 0.3 || p.Options.NavTimeout == 0 {
		t.Errorf("%+v", p)
	}
	r.want(400, r.do("POST", "/api/projects", `{"name":"Shop","reference":"https://u:p@reference.example","target":"https://target.example"}`))
	r.want(400, r.do("POST", "/api/projects", `{"name":"","reference":"https://reference.example","target":"https://target.example"}`))
	c := decode[created](t, r.want(202, r.do("POST", "/api/comparisons", strings.Replace(create, "{", `{"project":"`+p.ID+`",`, 1))))
	if c.Comparisons[0].Project != p.ID {
		t.Errorf("project of the comparison: %+v", c)
	}
	r.want(400, r.do("POST", "/api/comparisons", strings.Replace(create, "{", `{"project":"Shop",`, 1)))
	if l := decode[created](t, r.do("GET", "/api/comparisons?project="+p.ID, "")); len(l.Comparisons) != 1 {
		t.Errorf("by project: %+v", l)
	}
	l := decode[struct{ Projects []store.Project }](t, r.do("GET", "/api/projects", ""))
	if len(l.Projects) != 1 {
		t.Errorf("%+v", l)
	}
	r.want(204, r.do("DELETE", "/api/projects/"+p.ID, ""))
	r.want(404, r.do("DELETE", "/api/projects/"+p.ID, ""))
}

func TestFrontend(t *testing.T) {
	r := newRig(t, nil)
	if w := r.want(200, r.do("GET", "/", "")); !strings.Contains(w.Body.String(), "without the web interface") {
		t.Error("no explanation")
	}
	r = newRig(t, func(c *Config) {
		c.Assets = fstest.MapFS{"index.html": {Data: []byte("app")}, "assets/a-1.js": {Data: []byte("js")}, "theme.js": {Data: []byte("theme")}}
	})
	for p, want := range map[string]string{"/": "app", "/index.html": "app", "/c/abc": "app", "/c/a.b": "app", "/theme.js": "theme", "/assets/a-1.js": "js"} {
		if w := r.want(200, r.do("GET", p, "")); w.Body.String() != want {
			t.Errorf("%s: %s", p, w.Body)
		}
	}
	for p, kind := range map[string]string{"/theme.js": "text/javascript", "/c/abc": "text/html"} {
		w := r.do("GET", p, "")
		if !strings.HasPrefix(w.Header().Get("Content-Type"), kind) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self';") {
			t.Errorf("%s: %v", p, w.Header())
		}
	}
	r.want(404, r.do("GET", "/assets/b.js", ""))
	r.want(405, r.do("POST", "/", "{}"))
}

func TestRequireToken(t *testing.T) {
	if _, err := RequireToken("short", http.NotFoundHandler()); err == nil {
		t.Error("short token accepted")
	}
	h, err := RequireToken(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	if err != nil {
		t.Fatal(err)
	}
	do := func(auth, origin string) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:7374/", nil)
		r.Header.Set("Authorization", auth)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if do("Bearer "+token, "") != 204 || do("", "") != 401 || do("Bearer "+token, "https://evil.example") != 403 {
		t.Error("wrong decision")
	}
	for range 10 {
		do("Bearer nope", "")
	}
	if c := do("Bearer "+token, ""); c != 429 {
		t.Errorf("not limited: %d", c)
	}
}
