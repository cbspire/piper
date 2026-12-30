// Package service is what the interfaces share: running comparisons with their
// place in the history, verifying stored fixes, exporting, and deciding which
// internal hosts a remote caller can have opened.
package service

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/report"
	"github.com/cbspire/piper/internal/store"
)

// Engine is implemented by engine.Engine.
type Engine interface {
	Compare(ctx context.Context, r engine.Request) (*engine.Result, error)
	Verify(ctx context.Context, r engine.VerifyRequest) (*engine.VerifyResult, error)
}

// NewRecord describes a request in the history, without the secrets of its URLs.
func NewRecord(q engine.Request, project string) *store.Record {
	return &store.Record{
		ID: q.ID, Group: q.Group, Project: project, Viewport: q.Options.Viewport, Status: store.Queued, Stage: "queued",
		Reference: engine.RedactURL(q.Reference), Target: engine.RedactURL(q.Target),
	}
}

// Run executes a comparison that has a record in the store, and records the
// stages and the outcome.
func Run(ctx context.Context, e Engine, s *store.Store, r engine.Request, log *slog.Logger) (*engine.Result, error) {
	db := context.WithoutCancel(ctx) // the outcome is written also after a cancellation
	next := r.Progress
	r.Progress = func(stage string) {
		status := store.Running
		if stage == "queued" {
			status = store.Queued
		}
		if err := s.Progress(db, r.ID, status, stage); err != nil {
			log.Warn("progress not recorded", "id", r.ID, "error", err)
		}
		if next != nil {
			next(stage)
		}
	}
	res, err := e.Compare(ctx, r)
	if err == nil {
		err = s.Save(ctx, res.Report, res.Images)
	}
	if err == nil {
		return res, nil
	}
	status, message := store.Failed, err.Error()
	if ctx.Err() != nil {
		status, message = store.Cancelled, ""
	} else {
		log.Warn("comparison failed", "id", r.ID, "error", err)
	}
	if ferr := s.Finish(db, r.ID, status, message); ferr != nil {
		log.Error("outcome not recorded", "id", r.ID, "error", ferr)
	}
	return nil, err
}

// VerifyError is a verification that could not run, with a message for the user.
type VerifyError struct{ Err error }

func (e *VerifyError) Error() string { return e.Err.Error() }
func (e *VerifyError) Unwrap() error { return e.Err }

// Verification asks to try the fixes of a stored comparison.
type Verification struct {
	ID         string
	Findings   []string         // empty for every finding with a fix
	Severities []model.Severity // only these, when Findings is empty
	CSS        string           // instead of the proposed fix, for one finding
	Limit      int              // 0 for the default
	Budget     time.Duration    // 0 for the default
	// Credentials of the target: they are not stored with the comparison.
	Credentials model.Credentials
	Progress    func(done, total int)
}

// Verify tries fixes and stores the results. It returns the updated report.
// The effect of CSS given by the caller is returned and not stored: it says
// nothing about the proposed fix.
func Verify(ctx context.Context, e Engine, s *store.Store, q Verification) (*engine.VerifyResult, *model.Report, error) {
	if q.CSS == "" {
		if err := s.BeginVerification(ctx, q.ID); err != nil {
			return nil, nil, err
		}
	}
	return VerifyBegun(ctx, e, s, q)
}

// VerifyBegun is Verify after BeginVerification, for a caller that had to
// answer in between.
func VerifyBegun(ctx context.Context, e Engine, s *store.Store, q Verification) (res *engine.VerifyResult, rep *model.Report, err error) {
	if q.CSS == "" {
		defer func() {
			message := ""
			if err != nil && !errors.Is(err, engine.ErrNoFinding) && !errors.Is(err, engine.ErrNoCSS) {
				message = err.Error()
			}
			if ctx.Err() != nil {
				message = "the verification was cancelled"
			}
			err = errors.Join(err, s.EndVerification(context.WithoutCancel(ctx), q.ID, message))
		}()
	}
	if rep, err = s.Report(ctx, q.ID); err != nil {
		return nil, nil, err
	}
	if len(q.Findings) == 0 && len(q.Severities) > 0 {
		for _, f := range rep.Findings {
			if f.Fix != nil && f.Fix.CSS != "" && slices.Contains(q.Severities, f.Severity) {
				q.Findings = append(q.Findings, f.ID)
			}
		}
		if len(q.Findings) == 0 {
			return &engine.VerifyResult{}, rep, nil
		}
	}
	r := engine.VerifyRequest{Report: rep, Findings: q.Findings, CSS: q.CSS, Limit: q.Limit, Budget: q.Budget, Credentials: q.Credentials, Progress: q.Progress}
	for name, img := range map[string]*image.Image{model.ArtifactReference: &r.Reference, model.ArtifactTarget: &r.Target} {
		*img, err = s.Image(ctx, q.ID, name)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, &VerifyError{errors.New("the screenshots were not kept, so there is nothing to measure against")}
		}
		if err != nil {
			return nil, nil, err
		}
	}
	res, err = e.Verify(ctx, r)
	if errors.Is(err, engine.ErrNoFinding) || errors.Is(err, engine.ErrNoCSS) || errors.Is(err, engine.ErrTargetChanged) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, &VerifyError{err}
	}
	if q.CSS == "" && len(res.Tried)+len(res.Warnings) > 0 {
		if err := s.UpdateReport(ctx, rep); err != nil {
			return nil, nil, err
		}
	}
	return res, rep, nil
}

// ErrFormat is returned by Export for an unknown format.
var ErrFormat = errors.New("format must be json, html, markdown or text")

// Extension of the files of a format, empty when it is unknown.
func Extension(format string) string {
	return map[string]string{"json": "json", "html": "html", "markdown": "md", "text": "txt"}[format]
}

// Export writes a stored report in a format.
func Export(ctx context.Context, w io.Writer, s *store.Store, rep *model.Report, format string) error {
	images := map[string][]byte{}
	if format == "html" {
		for _, name := range store.Artifacts {
			b, err := s.ArtifactBytes(ctx, rep.ID, name)
			if err == nil {
				images[name] = b
			} else if !errors.Is(err, store.ErrNotFound) { // over the size limit when it was saved
				return err
			}
		}
	}
	return Render(w, rep, images, format)
}

// Render writes a report with its images, stored or not.
func Render(w io.Writer, rep *model.Report, images map[string][]byte, format string) error {
	switch format {
	case "json":
		return report.JSON(w, rep)
	case "markdown":
		return report.Markdown(w, rep)
	case "text":
		return report.Text(w, rep)
	case "html":
		return report.HTML(w, rep, images)
	}
	return ErrFormat
}

// AllowInternal decides which internal hosts a remote request can reach.
//
// Whoever calls the API is not necessarily the person who started the server:
// it can be a colleague, an agent, or a script. If the request alone could open
// internal hosts, anybody with access to the API could read whatever the
// machine reaches, such as an admin page on localhost or a cloud metadata
// service. So a request only gets hosts that the operator listed with
// --allow-internal, and anything else is refused rather than dropped, to say
// why. The hosts of the two URLs are added by themselves when they are listed:
// typing the URL is asking for it. Other comparisons do not get access to them.
func AllowInternal(operator, asked []string, urls ...string) ([]string, error) {
	granted := func(h string) bool {
		host := h
		if name, _, err := net.SplitHostPort(h); err == nil {
			host = name
		}
		for _, a := range operator {
			if strings.EqualFold(a, h) || strings.EqualFold(strings.Trim(a, "[]"), strings.Trim(host, "[]")) {
				return true
			}
		}
		return false
	}
	var out []string
	for _, h := range asked {
		if !granted(h) {
			return nil, fmt.Errorf("%s is not allowed: Piper must be started with --allow-internal for it", report.Clean(h))
		}
		out = append(out, h)
	}
	for _, raw := range urls {
		if h := HostPort(raw); h != "" && granted(h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// HostPort returns the host and the port, also when it is the default one.
func HostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return net.JoinHostPort(u.Hostname(), port)
}

var viewportRE = regexp.MustCompile(`^(\d{1,5})[xX×](\d{1,5})(?:@(\d(?:\.\d{1,3})?)x?)?$`)

// ParseViewport reads "desktop", "mobile", "WxH" or "WxH@DPR".
func ParseViewport(s string) (model.Viewport, error) {
	switch s = strings.TrimSpace(s); strings.ToLower(s) {
	case "desktop", "":
		return model.Desktop, nil
	case "mobile":
		return model.Mobile, nil
	}
	m := viewportRE.FindStringSubmatch(s)
	if m == nil {
		return model.Viewport{}, fmt.Errorf("viewport %q: use desktop, mobile, WIDTHxHEIGHT or WIDTHxHEIGHT@DPR", s)
	}
	v := model.Viewport{DPR: 1}
	v.Width, _ = strconv.Atoi(m[1])
	v.Height, _ = strconv.Atoi(m[2])
	if m[3] != "" {
		v.DPR, _ = strconv.ParseFloat(m[3], 64)
	}
	return NameViewport(v), nil
}

// NameViewport fills the ratio and the name when they are missing.
func NameViewport(v model.Viewport) model.Viewport {
	if v.DPR == 0 {
		v.DPR = 1
	}
	if v.Name == "" {
		v.Name = fmt.Sprintf("%dx%d", v.Width, v.Height)
	}
	return v
}
