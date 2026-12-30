package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/report"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

const (
	maxBody      = 1 << 20
	maxViewports = 8
	maxList      = 500
)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	api := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.authenticated(w, r) {
				h(w, r)
			}
		})
	}
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/session", s.login)
	api("POST /api/comparisons", s.create)
	api("GET /api/comparisons", s.list)
	api("GET /api/comparisons/{id}", s.get)
	api("GET /api/comparisons/{id}/report", s.report)
	api("GET /api/comparisons/{id}/artifacts/{name}", s.artifact)
	api("GET /api/comparisons/{id}/export", s.export)
	api("POST /api/comparisons/{id}/cancel", s.cancel)
	api("DELETE /api/comparisons/{id}", s.delete)
	api("POST /api/comparisons/{id}/verify", s.verifyAll)
	api("POST /api/comparisons/{id}/findings/{finding}/verify", s.verify)
	api("POST /api/remediations", s.startRemediation)
	api("GET /api/remediations", s.listRemediations)
	api("GET /api/remediations/{id}", s.getRemediation)
	api("GET /api/remediations/{id}/export", s.exportRemediation)
	api("POST /api/remediations/{id}/cancel", s.cancelRemediation)
	api("GET /api/projects", s.projects)
	api("POST /api/projects", s.createProject)
	api("DELETE /api/projects/{id}", s.deleteProject)
	api("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "no such endpoint") })
	mux.HandleFunc("/", s.frontend)
	return s.guard(mux)
}

func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// failWith maps the known errors to their status.
func (s *Server) failWith(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, engine.ErrNoFinding):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrNotReady), errors.Is(err, store.ErrBusy), errors.Is(err, store.ErrVerifying), errors.Is(err, engine.ErrTargetChanged):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, engine.ErrNoCSS):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errQueueFull):
		w.Header().Set("Retry-After", "10")
		fail(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, errStopping):
		fail(w, http.StatusServiceUnavailable, err.Error())
	default:
		s.cfg.Log.Error("request failed", "error", err)
		fail(w, http.StatusInternalServerError, "internal error, see the log of the server")
	}
}

// readJSON decodes a bounded JSON body. Requiring the content type also keeps
// out the forms that any site can submit without a preflight.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "the content type must be application/json")
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "the request is too large")
		} else {
			fail(w, http.StatusBadRequest, "the request could not be read")
		}
		return false
	}
	if err := decodeStrict(body, v); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func decodeStrict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("more than one value")
	}
	return nil
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"version": s.cfg.Version, "chromium": "", "authRequired": s.cfg.Token != ""}
	// The interface needs this before signing in, but not the local paths.
	if s.cfg.Token == "" || s.signedIn(r) {
		out["chromium"] = s.cfg.Browser()
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) signedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && s.sessions.valid(c.Value)
}

type creation struct {
	Reference   string           `json:"reference"`
	Target      string           `json:"target"`
	Project     string           `json:"project"`
	Viewports   []model.Viewport `json:"viewports"`
	Options     json.RawMessage  `json:"options"`
	Credentials struct {
		Reference model.Credentials `json:"reference"`
		Target    model.Credentials `json:"target"`
	} `json:"credentials"`
}

func parseOptions(raw json.RawMessage) (model.Options, error) {
	o := model.DefaultOptions()
	if len(raw) > 0 {
		if err := decodeStrict(raw, &o); err != nil {
			return o, fmt.Errorf("options: %w", err)
		}
	}
	return o, nil
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var body creation
	if !readJSON(w, r, &body) {
		return
	}
	o, err := parseOptions(body.Options)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	o.Reference, o.Target = body.Credentials.Reference, body.Credentials.Target
	for side, u := range map[string]string{"reference": body.Reference, "target": body.Target} {
		if err := engine.ValidateURL(u); err != nil {
			fail(w, http.StatusBadRequest, side+": "+err.Error())
			return
		}
	}
	if body.Project != "" {
		known, err := s.cfg.Store.Projects(r.Context())
		if err != nil {
			s.failWith(w, err)
			return
		}
		if !slices.ContainsFunc(known, func(p store.Project) bool { return p.ID == body.Project }) {
			fail(w, http.StatusBadRequest, "project: there is none with this id")
			return
		}
	}
	if o.AllowInternal, err = service.AllowInternal(s.cfg.AllowInternal, o.AllowInternal, body.Reference, body.Target); err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	if len(body.Viewports) == 0 {
		body.Viewports = []model.Viewport{o.Viewport}
	}
	if len(body.Viewports) > maxViewports {
		fail(w, http.StatusBadRequest, fmt.Sprintf("at most %d viewports", maxViewports))
		return
	}
	requests := make([]engine.Request, len(body.Viewports))
	group := store.NewID()
	for i, v := range body.Viewports {
		o.Viewport = service.NameViewport(v)
		if err := engine.ValidateOptions(o); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		requests[i] = engine.Request{ID: store.NewID(), Group: group, Reference: body.Reference, Target: body.Target, Options: o}
	}

	if err := s.jobs.reserve(len(requests)); err != nil {
		s.failWith(w, err)
		return
	}
	// The client may go away: what was accepted is recorded anyway.
	ctx := context.WithoutCancel(r.Context())
	records := make([]*store.Record, 0, len(requests))
	for _, q := range requests {
		rec := service.NewRecord(q, body.Project)
		if err := s.cfg.Store.Create(ctx, rec); err != nil {
			for _, done := range records {
				s.cfg.Store.Finish(ctx, done.ID, store.Failed, "the comparison could not be started")
			}
			s.jobs.release(len(requests))
			s.failWith(w, err)
			return
		}
		records = append(records, rec)
	}
	for _, q := range requests {
		s.jobs.compare(q)
	}
	reply(w, http.StatusAccepted, map[string]any{"group": group, "comparisons": records})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxList {
			fail(w, http.StatusBadRequest, fmt.Sprintf("limit must be between 1 and %d", maxList))
			return
		}
		limit = n
	}
	l, err := s.cfg.Store.List(r.Context(), limit, r.URL.Query().Get("project"))
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"comparisons": l})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	rec, err := s.cfg.Store.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusOK, rec)
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	rep, err := s.cfg.Store.Report(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusOK, rep)
}

func (s *Server) artifact(w http.ResponseWriter, r *http.Request) {
	f, err := s.cfg.Store.Artifact(r.Context(), r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		s.failWith(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable") // never rewritten
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rep, err := s.cfg.Store.Report(r.Context(), id)
	if err != nil {
		s.failWith(w, err)
		return
	}
	var b bytes.Buffer
	format := r.URL.Query().Get("format")
	err = service.Export(r.Context(), &b, s.cfg.Store, rep, format)
	if errors.Is(err, service.ErrFormat) {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		s.failWith(w, err)
		return
	}
	kind := map[string]string{"json": "application/json", "html": "text/html", "markdown": "text/markdown", "text": "text/plain"}[format]
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="piper-%s.%s"`, id, service.Extension(format)))
	w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b.Bytes())
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.cfg.Store.Get(r.Context(), id)
	if err != nil {
		s.failWith(w, err)
		return
	}
	if rec.Stage == "verifying" && rec.Status.Finished() {
		if !s.jobs.stopOne(id) {
			fail(w, http.StatusConflict, "another Piper process verifies this comparison")
			return
		}
	} else if !rec.Status.Finished() {
		if !s.jobs.stopOne(id) {
			// It ended in the meantime, or another process runs it.
			if rec, err = s.cfg.Store.Get(r.Context(), id); err == nil && !rec.Status.Finished() {
				fail(w, http.StatusConflict, "another Piper process runs this comparison")
				return
			}
		} else if err = s.cfg.Store.Finish(r.Context(), id, store.Cancelled, ""); err == nil {
			rec, err = s.cfg.Store.Get(r.Context(), id)
		}
		if err != nil {
			s.failWith(w, err)
			return
		}
	}
	reply(w, http.StatusOK, rec)
}

func (s *Server) delete(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Store.Delete(r.Context(), r.PathValue("id")); err != nil {
		s.failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CSS         string            `json:"css"`
		Credentials model.Credentials `json:"credentials"` // of the target; they are not stored
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.jobs.reserve(1); err != nil {
		s.failWith(w, err)
		return
	}
	defer s.jobs.release(1)

	// It takes as long as a page load and two screenshots, and stops with the
	// request or with the server.
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(31 * time.Minute))
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(s.jobs.ctx, cancel)()

	res, rep, err := service.Verify(ctx, s.cfg.Engine, s.cfg.Store, service.Verification{
		ID: r.PathValue("id"), Findings: []string{r.PathValue("finding")}, CSS: body.CSS, Credentials: body.Credentials})
	var known *service.VerifyError
	switch {
	case s.jobs.ctx.Err() != nil:
		s.failWith(w, errStopping)
	case errors.As(err, &known):
		fail(w, http.StatusBadGateway, known.Error())
	case err != nil:
		s.failWith(w, err)
	case res.Own != nil:
		reply(w, http.StatusOK, res.Own)
	default:
		for _, f := range rep.Findings {
			if f.ID == r.PathValue("finding") && f.Fix != nil && f.Fix.Verification != nil {
				reply(w, http.StatusOK, f.Fix.Verification)
				return
			}
		}
		fail(w, http.StatusBadGateway, "the fix was not tried: "+strings.Join(res.Warnings, " "))
	}
}

// verifyAll tries the fixes in the background. The comparison stays done, with
// the stage "verifying", and then has an updated report or an error.
func (s *Server) verifyAll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Findings    []string          `json:"findings"`
		Credentials model.Credentials `json:"credentials"` // of the target; they are not stored
	}
	if !readJSON(w, r, &body) {
		return
	}
	id, ctx := r.PathValue("id"), context.WithoutCancel(r.Context())
	rep, err := s.cfg.Store.Report(ctx, id)
	if err != nil {
		s.failWith(w, err)
		return
	}
	for _, f := range body.Findings {
		if !slices.ContainsFunc(rep.Findings, func(g model.Finding) bool { return g.ID == f }) {
			s.failWith(w, engine.ErrNoFinding)
			return
		}
	}
	if err := s.jobs.reserve(1); err != nil {
		s.failWith(w, err)
		return
	}
	if err := s.cfg.Store.BeginVerification(ctx, id); err != nil {
		s.jobs.release(1)
		s.failWith(w, err)
		return
	}
	rec, err := s.cfg.Store.Get(ctx, id)
	s.jobs.verify(service.Verification{ID: id, Findings: body.Findings, Credentials: body.Credentials})
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusAccepted, rec)
}

func (s *Server) projects(w http.ResponseWriter, r *http.Request) {
	l, err := s.cfg.Store.Projects(r.Context())
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"projects": l})
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string          `json:"name"`
		Reference string          `json:"reference"`
		Target    string          `json:"target"`
		Options   json.RawMessage `json:"options"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	body.Name = report.Clean(body.Name)
	if body.Name == "" || len(body.Name) > 200 {
		fail(w, http.StatusBadRequest, "the name must have between 1 and 200 characters")
		return
	}
	for side, u := range map[string]string{"reference": body.Reference, "target": body.Target} {
		if err := engine.ValidateURL(u); err != nil {
			fail(w, http.StatusBadRequest, side+": "+err.Error())
			return
		}
		if engine.RedactURL(u) != u {
			fail(w, http.StatusBadRequest, side+": the URL has a secret in it, and secrets are never stored")
			return
		}
	}
	o, err := parseOptions(body.Options)
	if err == nil {
		o.Viewport = service.NameViewport(o.Viewport)
		err = engine.ValidateOptions(o)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	p := &store.Project{Name: body.Name, Reference: body.Reference, Target: body.Target, Options: o}
	if err := s.cfg.Store.SaveProject(r.Context(), p); err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusCreated, p)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Store.DeleteProject(r.Context(), r.PathValue("id")); err != nil {
		s.failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const notBuilt = `<!DOCTYPE html>
<html lang="en"><meta charset="utf-8"><title>Piper</title>
<h1>Piper</h1>
<p>The API is running, but this binary was built without the web interface.</p>
<p>Build it with <code>pnpm install &amp;&amp; pnpm build</code> in <code>web/</code>, then build the binary again.</p>
</html>
`

// assetTypes are fixed here because Go asks the system, and the Windows registry
// can call JavaScript text/plain. With nosniff the browser then refuses it.
var assetTypes = map[string]string{
	".css": "text/css; charset=utf-8",
	".js":  "text/javascript; charset=utf-8",
	".svg": "image/svg+xml",
}

// frontend serves the built files, and index.html for the routes of the
// application. fs.FS refuses paths that leave its root.
func (s *Server) frontend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.cfg.Assets == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, notBuilt)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	fi, err := fs.Stat(s.cfg.Assets, name)
	switch {
	case err == nil && !fi.IsDir() && name != "index.html":
		cache := "no-cache"
		if strings.HasPrefix(name, "assets/") { // the names have a hash
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		if t := assetTypes[path.Ext(name)]; t != "" {
			w.Header().Set("Content-Type", t)
		}
		http.ServeFileFS(w, r, s.cfg.Assets, name)
		return
	case path.Ext(name) != "" && name != "index.html" && !strings.HasPrefix(name, "c/"):
		http.NotFound(w, r) // a missing file, not a route
		return
	}
	b, err := fs.ReadFile(s.cfg.Assets, "index.html")
	if err != nil {
		s.failWith(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(b)
}
