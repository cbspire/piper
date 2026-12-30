package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
)

// keptRemediations are the last ones that can be read. They are only in memory:
// they hold no screenshots, and a client saves the CSS and the log.
const keptRemediations = 20

// remediation is a run of the iterative remediation.
type remediation struct {
	ID        string       `json:"id"`
	Reference string       `json:"reference"`
	Target    string       `json:"target"`
	Status    store.Status `json:"status"`
	Stage     string       `json:"stage,omitempty"`
	Error     string       `json:"error,omitempty"`
	CreatedAt time.Time    `json:"createdAt"`

	Result *compact.SiteRemediation `json:"result,omitempty"`
	log    *remediate.Log
}

type remediations struct {
	mu   sync.Mutex
	list []*remediation // newest first
}

func (m *remediations) add(r *remediation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = slices.Insert(m.list, 0, r)
	kept := 0
	m.list = slices.DeleteFunc(m.list, func(r *remediation) bool {
		kept++
		return kept > keptRemediations && r.Status.Finished()
	})
}

// change edits one, unless it is finished.
func (m *remediations) change(id string, f func(*remediation)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.list {
		if r.ID == id && !r.Status.Finished() {
			f(r)
		}
	}
}

func (m *remediations) get(id string) (remediation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.list {
		if r.ID == id {
			return *r, nil
		}
	}
	return remediation{}, store.ErrNotFound
}

func (s *Server) startRemediation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reference     string           `json:"reference"`
		Target        string           `json:"target"`
		Pages         []string         `json:"pages"`
		ValidatePages []string         `json:"validatePages"`
		Viewports     []model.Viewport `json:"viewports"`
		MaxIterations int              `json:"maxIterations"`
		Options       json.RawMessage  `json:"options"`
		Credentials   struct {
			Reference model.Credentials `json:"reference"`
			Target    model.Credentials `json:"target"`
		} `json:"credentials"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.cfg.Remediate == nil {
		fail(w, http.StatusNotImplemented, "this server has no remediation")
		return
	}
	o, err := parseOptions(body.Options)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	o.Reference, o.Target = body.Credentials.Reference, body.Credentials.Target
	q := remediate.Request{ID: store.NewID(), Reference: body.Reference, Target: body.Target, Pages: body.Pages, ValidatePages: body.ValidatePages,
		Options: o, MaxIterations: body.MaxIterations}
	for _, v := range body.Viewports {
		q.Viewports = append(q.Viewports, service.NameViewport(v))
	}
	if len(q.Viewports) == 0 {
		q.Viewports = []model.Viewport{o.Viewport}
	}
	if err := q.Validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if q.Options.AllowInternal, err = service.AllowInternal(s.cfg.AllowInternal, o.AllowInternal, q.Reference, q.Target); err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.jobs.reserve(1); err != nil {
		s.failWith(w, err)
		return
	}
	ref, tgt := q.Shown()
	s.remediations.add(&remediation{ID: q.ID, Reference: ref, Target: tgt, Status: store.Queued, CreatedAt: time.Now().UTC()})
	q.Progress = func(stage string) {
		s.remediations.change(q.ID, func(r *remediation) { r.Status, r.Stage = store.Running, stage })
	}
	s.jobs.start(q.ID, func(ctx context.Context) {
		log, err := s.cfg.Remediate(ctx, q)
		s.remediations.change(q.ID, func(r *remediation) {
			r.Stage = ""
			switch {
			case ctx.Err() != nil:
				r.Status = store.Cancelled
			case err != nil:
				r.Status, r.Error = store.Failed, err.Error()
			default:
				short := compact.FromRemediation(log)
				r.Status, r.Result, r.log = store.Done, &short, log
			}
		})
	})
	rec, err := s.remediations.get(q.ID)
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusAccepted, rec)
}

func (s *Server) listRemediations(w http.ResponseWriter, r *http.Request) {
	s.remediations.mu.Lock()
	out := make([]remediation, 0, len(s.remediations.list))
	for _, r := range s.remediations.list {
		out = append(out, *r)
	}
	s.remediations.mu.Unlock()
	reply(w, http.StatusOK, map[string]any{"remediations": out})
}

func (s *Server) getRemediation(w http.ResponseWriter, r *http.Request) {
	rec, err := s.remediations.get(r.PathValue("id"))
	if err != nil {
		s.failWith(w, err)
		return
	}
	reply(w, http.StatusOK, rec)
}

// exportRemediation answers with one of the files that the command line writes.
func (s *Server) exportRemediation(w http.ResponseWriter, r *http.Request) {
	rec, err := s.remediations.get(r.PathValue("id"))
	if err == nil && rec.log == nil {
		err = store.ErrNotReady
	}
	if err != nil {
		s.failWith(w, err)
		return
	}
	var write func(io.Writer) error
	kind, ext := "", ""
	switch r.URL.Query().Get("format") {
	case "json":
		write, kind, ext = rec.log.JSON, "application/json", "json"
	case "markdown":
		write, kind, ext = rec.log.Markdown, "text/markdown", "md"
	case "css":
		if !rec.log.Improved {
			fail(w, http.StatusNotFound, "no reliable patch was found")
			return
		}
		write, kind, ext = func(w io.Writer) error { _, err := io.WriteString(w, rec.log.CSS); return err }, "text/css", "css"
	default:
		fail(w, http.StatusBadRequest, "format must be css, json or markdown")
		return
	}
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="piper-`+rec.ID+"."+ext+`"`)
	w.Header().Set("Cache-Control", "no-store")
	write(w)
}

func (s *Server) cancelRemediation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.remediations.get(id); err != nil {
		s.failWith(w, err)
		return
	}
	if s.jobs.stopOne(id) {
		s.remediations.change(id, func(r *remediation) { r.Status, r.Stage = store.Cancelled, "" })
	}
	s.getRemediation(w, r)
}
