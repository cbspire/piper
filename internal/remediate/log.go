package remediate

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/capture"
	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/report"
)

// Schema versions the log.
const Schema = "piper.remediation/1"

// Log is everything a run did.
type Log struct {
	Schema    string    `json:"schema"`
	ID        string    `json:"id"`
	Tool      string    `json:"tool"`
	Browser   string    `json:"browser"`
	CreatedAt time.Time `json:"createdAt"`

	Improved   bool    `json:"improved"`   // the patch helps, and no page got worse with it
	Valid      bool    `json:"valid"`      // no page got worse when all were loaded again with the patch
	Before     float64 `json:"before"`     // mean similarity of the pages, 0 to 1
	After      float64 `json:"after"`      // with the patch, loaded again
	StopReason string  `json:"stopReason"` // why no other fix was tried

	Limit        int `json:"maxIterations"`
	Measurements int `json:"measurements"`        // of whole pages
	Glances      int `json:"partialMeasurements"` // refusals from a part of a page

	Pages      []*Page      `json:"pages"`
	Iterations []*Iteration `json:"iterations"`
	Skipped    []Skipped    `json:"skipped"` // fixes that are never tried
	CSS        string       `json:"css"`     // the consolidated patch

	Timings []capture.Timing `json:"-"` // differs from run to run, so it is not in the files
}

// Score of a page.
type Score struct {
	Similarity    float64 `json:"similarity"`    // after alignment
	RawSimilarity float64 `json:"rawSimilarity"` // same coordinates
	Changed       int     `json:"changedPixels"`
	Areas         int     `json:"areas"` // separate places that differ
}

func score(s *engine.LabState) Score {
	return Score{s.Similarity, s.RawSimilarity, s.Changed, len(s.Regions)}
}

// Page is one path at one viewport.
type Page struct {
	Path      string         `json:"path"`
	Reference string         `json:"reference"`
	Target    string         `json:"target"`
	Viewport  model.Viewport `json:"viewport"`
	Validate  bool           `json:"validateOnly"` // not used to find causes

	Noise          int          `json:"noise"` // pixels that change by themselves
	Before         Score        `json:"before"`
	After          Score        `json:"after"`
	FindingsBefore int          `json:"findingsBefore"`
	FindingsAfter  int          `json:"findingsAfter"`
	Regressions    []Regression `json:"regressions,omitempty"`
	Worse          string       `json:"worse,omitempty"`
	Warnings       []string     `json:"warnings,omitempty"`
}

func (p *Page) label() string { return p.Path + " at " + p.Viewport.Name }

// Iteration is one patch that was tried on top of the accepted ones.
type Iteration struct {
	Number   int          `json:"number"`
	Title    string       `json:"title"`
	Cause    string       `json:"cause"`
	Selector string       `json:"selector"`
	Media    string       `json:"media,omitempty"`
	CSS      string       `json:"css"`
	Accepted bool         `json:"accepted"`
	Pruned   bool         `json:"pruned,omitempty"` // accepted, and useless in the end
	Reason   string       `json:"reason"`
	Class    Class        `json:"class,omitempty"` // of a rejection
	Evidence []string     `json:"evidence,omitempty"`
	Bundle   []string     `json:"bundle,omitempty"` // titles of the fixes that were joined
	Before   float64      `json:"before"`           // mean similarity
	After    float64      `json:"after"`            // the same with the patch, where it was measured
	Pages    []PageEffect `json:"pages"`
	Resolved []PageTitle  `json:"resolved,omitempty"` // findings that are gone
	Revealed []PageTitle  `json:"revealed,omitempty"` // findings that could not be told apart before
}

// PageEffect is what a patch did to a page.
type PageEffect struct {
	Page        string       `json:"page"`
	Viewport    string       `json:"viewport"`
	Validate    bool         `json:"validateOnly,omitempty"`
	Before      Score        `json:"before"`
	After       Score        `json:"after"`
	Regressions []Regression `json:"regressions,omitempty"`
	Worse       string       `json:"worse,omitempty"`
	Partial     bool         `json:"partial,omitempty"` // refused from a picture of the part that it can change
}

// Regression is a difference where there was none, in reference coordinates.
type Regression struct {
	Rect   model.Rect `json:"rect"`
	Pixels int        `json:"changedPixels"`
}

// PageTitle is a finding of a page.
type PageTitle struct {
	Page     string `json:"page"`
	Viewport string `json:"viewport"`
	Title    string `json:"title"`
}

// Skipped is a fix that was not tried because it is not safe.
type Skipped struct {
	Title  string `json:"title"`
	CSS    string `json:"css"`
	Page   string `json:"page"`
	Reason string `json:"reason"`
	Class  Class  `json:"class"`
}

// Class says why a fix was refused, as far as the measurements show it.
type Class string

// The first four are read in the document, before any pixel is measured.
const (
	ClassScope     Class = "scope"      // the selector reaches elements that are right
	ClassConflict  Class = "conflict"   // right for some elements, and it breaks the same property on others
	ClassNoEffect  Class = "no-effect"  // no element takes the value: another rule wins, or the value is not valid
	ClassInvisible Class = "invisible"  // the elements take the value and nothing that is seen changes
	ClassValue     Class = "value"      // the elements take a value that the reference does not have
	ClassPartial   Class = "incomplete" // its own elements get better and the page does not: something else has to change too
	ClassElsewhere Class = "elsewhere"  // it helps, and makes other places or pages worse
	ClassSmall     Class = "small"      // it helps less than what can be measured reliably
	ClassInvalid   Class = "invalid"    // the browser does not accept the CSS
	ClassUnstable  Class = "unstable"   // the page changed by itself during the measurement
	ClassUnknown   Class = "unknown"    // the page gets worse, and the evidence does not say why
)

// comment cleans the text of a page for a CSS comment.
func comment(s string) string { return strings.ReplaceAll(report.Clean(s), "*/", "* /") }

func (l *loop) stylesheet() string {
	var b strings.Builder
	b.WriteString("/* Piper: load after the other stylesheets, or correct the rules it overrides. */\n")
	for _, p := range l.patches {
		fmt.Fprintf(&b, "\n/* %d. %s */\n%s\n", p.Number, comment(p.Title), p.CSS)
	}
	return b.String()
}

// Accepted counts the patches in the final CSS.
func (l *Log) Accepted() int {
	n := 0
	for _, it := range l.Iterations {
		if it.Accepted && !it.Pruned {
			n++
		}
	}
	return n
}

// JSON writes the log.
func (l *Log) JSON(w io.Writer) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(l)
}

// Markdown writes the log for people.
func (l *Log) Markdown(w io.Writer) error {
	var b strings.Builder
	pct := report.Percent
	fmt.Fprintf(&b, "# CSS remediation\n\nMean similarity: %s before, %s after. ", pct(l.Before), pct(l.After))
	switch {
	case l.Improved:
		fmt.Fprintf(&b, "%d patches kept out of %d tried. No page got worse when all were loaded again.\n", l.Accepted(), len(l.Iterations))
	case l.CSS != "":
		b.WriteString("**The patch did not hold when the pages were loaded again: do not use it.**\n")
	default:
		fmt.Fprintf(&b, "No reliable fix out of %d tried.\n", len(l.Iterations))
	}
	fmt.Fprintf(&b, "\nStopped because %s.\n\n## Pages\n\n| Page | Viewport | Before | After | Without alignment | Findings | Regressions |\n| --- | --- | --- | --- | --- | --- | --- |\n", report.MarkdownText(l.StopReason))
	for _, p := range l.Pages {
		name, findings, worse := report.MarkdownCode(p.Path), fmt.Sprintf("%d → %d", p.FindingsBefore, p.FindingsAfter), "none"
		if p.Validate {
			name, findings = name+" (validation only)", "-"
		}
		if p.Worse != "" {
			worse = report.MarkdownText(p.Worse)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s → %s | %s | %s |\n", name, report.MarkdownText(p.Viewport.Name), pct(p.Before.Similarity), pct(p.After.Similarity),
			pct(p.Before.RawSimilarity), pct(p.After.RawSimilarity), findings, worse)
	}
	b.WriteString("\n## Iterations\n")
	for _, it := range l.Iterations {
		decision := "rejected"
		if it.Accepted {
			decision = "kept"
		}
		if it.Pruned {
			decision = "kept at first, removed because it was no longer needed"
		}
		fmt.Fprintf(&b, "\n### %d. %s\n\n%s: %s. Mean similarity %s → %s.\n\n%s\n", it.Number, report.MarkdownText(it.Title), decision, report.MarkdownText(it.Reason),
			pct(it.Before), pct(it.After), report.MarkdownBlock("css", it.CSS))
		if it.Class != "" {
			fmt.Fprintf(&b, "\nWhy: %s.\n", it.Class)
		}
		if len(it.Pages)+len(it.Evidence) > 0 {
			b.WriteString("\n")
		}
		for _, e := range it.Evidence {
			fmt.Fprintf(&b, "- %s\n", report.MarkdownText(e))
		}
		for _, p := range it.Pages {
			fmt.Fprintf(&b, "- %s at %s: %s → %s, areas that differ %d → %d", report.MarkdownCode(p.Page), report.MarkdownText(p.Viewport), pct(p.Before.Similarity), pct(p.After.Similarity), p.Before.Areas, p.After.Areas)
			if len(p.Regressions) > 0 {
				fmt.Fprintf(&b, ", new ones %d", len(p.Regressions))
			}
			b.WriteString("\n")
		}
		list := func(name string, l []PageTitle) {
			for i, t := range l {
				if i == 20 {
					fmt.Fprintf(&b, "- %d more\n", len(l)-i)
					break
				}
				fmt.Fprintf(&b, "- %s on %s at %s: %s\n", name, report.MarkdownCode(t.Page), report.MarkdownText(t.Viewport), report.MarkdownText(t.Title))
			}
		}
		list("Resolved", it.Resolved)
		list("Found after it", it.Revealed)
	}
	if len(l.Skipped) > 0 {
		b.WriteString("\n## Never tried\n\n")
		for _, s := range l.Skipped {
			fmt.Fprintf(&b, "- %s (%s): %s, on %s\n", report.MarkdownText(s.Title), s.Class, report.MarkdownText(s.Reason), report.MarkdownText(s.Page))
		}
	}
	if l.CSS != "" {
		fmt.Fprintf(&b, "\n## Final CSS\n\n%s\n", report.MarkdownBlock("css", l.CSS))
	}
	_, err := io.WriteString(w, b.String())
	return err
}
