package mcpserver

import (
	"context"
	"errors"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/service"
	"github.com/cbspire/piper/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type remediateSiteIn struct {
	Reference       string   `json:"reference" jsonschema:"URL of the page that looks right"`
	Target          string   `json:"target" jsonschema:"URL of the page to correct"`
	Pages           []string `json:"pages,omitempty" jsonschema:"paths of other pages of both sites, such as /about"`
	ValidatePages   []string `json:"validatePages,omitempty" jsonschema:"paths of pages that suggest no fix, but where a fix must do no harm"`
	Viewports       []string `json:"viewports,omitempty" jsonschema:"desktop (default), mobile, WIDTHxHEIGHT or WIDTHxHEIGHT@DPR; up to 16 pages, counting each viewport"`
	MaxIterations   int      `json:"maxIterations,omitempty" jsonschema:"how many fixes to try, default 40"`
	HideSelectors   []string `json:"hideSelectors,omitempty" jsonschema:"CSS selectors to hide before the capture, such as a cookie banner"`
	IgnoreSelectors []string `json:"ignoreSelectors,omitempty" jsonschema:"CSS selectors whose area is not compared"`
	AllowInternal   []string `json:"allowInternal,omitempty" jsonschema:"internal hosts the pages need, as host or host:port; refused unless Piper was started with them"`
}

func (t *tools) remediateSite(ctx context.Context, req *mcp.CallToolRequest, in remediateSiteIn) (*mcp.CallToolResult, compact.SiteRemediation, error) {
	var none compact.SiteRemediation
	if t.cfg.Remediate == nil {
		return nil, none, errors.New("this server has no remediation")
	}
	o, err := t.options(PageOptions{Reference: in.Reference, Target: in.Target, HideSelectors: in.HideSelectors, IgnoreSelectors: in.IgnoreSelectors, AllowInternal: in.AllowInternal})
	if err != nil {
		return nil, none, err
	}
	q := remediate.Request{ID: store.NewID(), Reference: in.Reference, Target: in.Target, Pages: in.Pages, ValidatePages: in.ValidatePages, Options: o, MaxIterations: in.MaxIterations}
	if len(in.Viewports) == 0 {
		q.Viewports = []model.Viewport{model.Desktop}
	}
	for _, s := range in.Viewports {
		v, err := service.ParseViewport(s)
		if err != nil {
			return nil, none, err
		}
		q.Viewports = append(q.Viewports, v)
	}
	if err := q.Validate(); err != nil {
		return nil, none, err
	}
	release, err := t.reserve()
	if err != nil {
		return nil, none, err
	}
	defer release()
	steps := 0.0
	if token := req.Params.GetProgressToken(); token != nil && req.Session != nil {
		q.Progress = func(s string) {
			steps++
			_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: steps, Message: s})
		}
	}
	log, err := t.cfg.Remediate(ctx, q)
	if err != nil {
		return nil, none, err
	}
	return nil, compact.FromRemediation(log), nil
}
