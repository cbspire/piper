package compact

import (
	"fmt"
	"strings"

	"github.com/cbspire/piper/internal/remediate"
	"github.com/cbspire/piper/internal/report"
)

// SiteRemediation is the outcome of an iterative remediation.
type SiteRemediation struct {
	ID         string      `json:"id"`
	Improved   bool        `json:"improved" jsonschema:"the patch helps, and no page got worse when all were loaded again"`
	Before     float64     `json:"before" jsonschema:"mean similarity from 0 to 1"`
	After      float64     `json:"after"`
	StopReason string      `json:"stopReason"`
	Pages      []SitePage  `json:"pages"`
	Tried      []SitePatch `json:"tried" jsonschema:"in the order they were tried"`
	Skipped    int         `json:"skipped" jsonschema:"fixes refused before a trial: they reach elements that are right, or change nothing that is seen"`
	CSS        string      `json:"css" jsonschema:"the patch, empty when none is reliable"`
	Output     string      `json:"output,omitempty"`
	Truncated  bool        `json:"truncated,omitempty"`
}

// SitePage is a page at a viewport.
type SitePage struct {
	Page         string  `json:"page"`
	Viewport     string  `json:"viewport"`
	ValidateOnly bool    `json:"validateOnly,omitempty"`
	Before       float64 `json:"before"`
	After        float64 `json:"after"`
	Worse        string  `json:"worse,omitempty"`
}

// SitePatch is a fix that was tried.
type SitePatch struct {
	Number      int     `json:"number"`
	Title       string  `json:"title"`
	CSS         string  `json:"css"`
	Kept        bool    `json:"kept"`
	Reason      string  `json:"reason"`
	Class       string  `json:"class,omitempty" jsonschema:"why it was refused, unknown when the evidence does not say"`
	Before      float64 `json:"before"`
	After       float64 `json:"after"`
	Resolved    int     `json:"resolved" jsonschema:"findings that are gone"`
	Regressions int     `json:"regressions" jsonschema:"new differences on all the pages"`
}

// FromRemediation shortens the log. The CSS of the patch is never cut.
func FromRemediation(l *remediate.Log) SiteRemediation {
	var c cutter
	out := SiteRemediation{ID: l.ID, Improved: l.Improved, Before: l.Before, After: l.After, StopReason: l.StopReason, Skipped: len(l.Skipped),
		Pages: []SitePage{}, Tried: []SitePatch{}}
	if l.Improved {
		out.CSS = l.CSS
	}
	for _, p := range l.Pages {
		out.Pages = append(out.Pages, SitePage{Page: c.text(p.Path, 300), Viewport: p.Viewport.Name, ValidateOnly: p.Validate,
			Before: p.Before.Similarity, After: p.After.Similarity, Worse: c.text(p.Worse, 200)})
	}
	for _, it := range l.Iterations {
		p := SitePatch{Number: it.Number, Title: c.text(it.Title, 160), CSS: c.text(it.CSS, 600), Kept: it.Accepted && !it.Pruned, Class: string(it.Class), Reason: c.text(it.Reason, 300),
			Before: it.Before, After: it.After, Resolved: len(it.Resolved)}
		if it.Pruned {
			p.Reason = "not needed any more with the later ones"
		}
		for _, e := range it.Pages {
			p.Regressions += len(e.Regressions)
		}
		out.Tried = append(out.Tried, p)
	}
	out.Truncated = c.cut
	return out
}

// Text is a summary for people.
func (s SiteRemediation) Text() string {
	var b strings.Builder
	kept := 0
	for _, p := range s.Tried {
		mark := "refused"
		if p.Kept {
			mark = "kept"
			kept++
		}
		fmt.Fprintf(&b, "%3d  %-8s %s: %s\n", p.Number, mark, p.Title, p.Reason)
	}
	fmt.Fprintf(&b, "Mean similarity %s before, %s after. %d of %d fixes kept. Stopped because %s.\n", report.Percent(s.Before), report.Percent(s.After), kept, len(s.Tried), s.StopReason)
	for _, p := range s.Pages {
		fmt.Fprintf(&b, "  %s at %s: %s → %s", p.Page, p.Viewport, report.Percent(p.Before), report.Percent(p.After))
		if p.Worse != "" {
			b.WriteString(", worse: " + p.Worse)
		}
		b.WriteString("\n")
	}
	return b.String()
}
