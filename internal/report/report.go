// Package report renders a comparison as JSON, text, Markdown and standalone
// HTML. Everything that comes from the compared pages is untrusted: each format
// escapes it for its own reader.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/cbspire/piper/internal/model"
)

// JSON writes the versioned report, indented.
func JSON(w io.Writer, r *model.Report) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(r)
}

// Clean makes a string safe for a terminal and for one line: no control
// characters, no escape sequences, no text direction tricks.
func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), r == '\u2028', r == '\u2029', r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Percent never rounds a difference up to 100%.
func Percent(similarity float64) string {
	p := similarity * 100
	if p < 100 && p > 99.99 {
		p = 99.99
	}
	return fmt.Sprintf("%.2f%%", p)
}

func verdict(v *model.Verification) string {
	if v == nil {
		return "not verified"
	}
	s := fmt.Sprintf("%s, %d → %d changed pixels", Clean(v.Status), v.BeforePixels, v.AfterPixels)
	if v.Error != "" {
		s += ". " + Clean(v.Error)
	}
	if !v.Restored {
		s += " (the page did not go back to its original state)"
	}
	return s
}

func headline(r *model.Report) string {
	if r.Summary.Identical {
		return "No visible differences"
	}
	return fmt.Sprintf("%s similar, %s", Percent(r.Summary.Similarity), plural(r.Summary.Findings, "finding"))
}

// investigated describes the element counts. Only the areas where pixels
// changed are matched, so they say nothing about the rest of the page.
func investigated(s model.Summary) string {
	return fmt.Sprintf("%d matched, %d only in the reference, %d only in the target, %d that differ in code but not in pixels",
		s.Matched, s.OnlyReference, s.OnlyTarget, s.Implementation)
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func viewport(v model.Viewport) string {
	s := fmt.Sprintf("%d×%d", v.Width, v.Height)
	if v.DPR != 1 {
		s += fmt.Sprintf(" @%gx", v.DPR)
	}
	return s
}

// maxTextFindings and maxTextLine keep the text readable. The other formats
// have every finding.
const (
	maxTextFindings = 20
	maxTextLine     = 240
)

func short(s string) string { return truncate(Clean(s), maxTextLine) }

func combined(c *model.CombinedFix) string {
	return fmt.Sprintf("the fixes of %s: %d → %d changed pixels in the page", Clean(strings.Join(c.Findings, ", ")), c.BeforePixels, c.AfterPixels)
}

// weight tells how much of the changed pixels a cause accounts for.
func weight(r *model.Report, f model.Finding) string {
	if f.Impact <= 0 || r.Summary.ChangedPixels <= 0 {
		return ""
	}
	return fmt.Sprintf("%d of the changed pixels, %.0f%%", f.Impact, min(100, 100*float64(f.Impact)/float64(r.Summary.ChangedPixels)))
}

func scope(s *model.Scope) string {
	if s == nil {
		return "not checked"
	}
	out := fmt.Sprintf("%s, %d with the difference", plural(s.Matches, "element"), s.Affected)
	if s.Note != "" {
		out += ". " + Clean(s.Note)
	}
	return out
}

// unsafe explains why a fix is not proposed.
func unsafe(f *model.Fix) string {
	return "none proposed: the selector would also change elements that are right (" + scope(f.Scope) + ")"
}

// hidden counts what the findings leave out.
func hidden(r *model.Report) string {
	return fmt.Sprintf("%s, %s", plural(r.SuppressedCount(), "other difference"), plural(len(r.Regions), "raw region"))
}

// Text writes a short summary for a terminal.
func Text(w io.Writer, r *model.Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s at %s\n", headline(r), viewport(r.Options.Viewport))
	fmt.Fprintf(&b, "  reference  %s\n  target     %s\n", Clean(r.Reference.URL), Clean(r.Target.URL))
	fmt.Fprintf(&b, "  pixels     %d of %d changed after alignment, %s similar without it\n", r.Summary.ChangedPixels, r.Summary.ComparedPixels, Percent(r.Summary.RawSimilarity))
	if !r.Summary.Identical {
		fmt.Fprintf(&b, "  elements   in the changed areas: %s\n", investigated(r.Summary))
	}
	if !r.Summary.Identical {
		fmt.Fprintf(&b, "  not listed %s\n", hidden(r))
	}
	if r.CombinedFix != nil {
		fmt.Fprintf(&b, "  together   %s\n", short(combined(r.CombinedFix)))
	}
	for i, f := range r.Findings {
		if i == maxTextFindings {
			fmt.Fprintf(&b, "\n%s. If the comparison is saved, \"piper show %s --offset %d\" lists them; the json and html formats have them all.\n",
				plural(len(r.Findings)-i, "more finding"), Clean(r.ID), i)
			break
		}
		fmt.Fprintf(&b, "\n%s  %s  %s\n", Clean(f.ID), Clean(string(f.Severity)), Clean(f.Title))
		if s := weight(r, f); s != "" {
			fmt.Fprintf(&b, "  impact     %s\n", s)
		}
		if f.Target != nil {
			fmt.Fprintf(&b, "  element    %s\n", short(f.Target.Selector))
		} else if f.Reference != nil {
			fmt.Fprintf(&b, "  element    %s (reference)\n", short(f.Reference.Selector))
		}
		if f.Cause.Summary != "" {
			fmt.Fprintf(&b, "  cause      %s (%s)\n", short(f.Cause.Summary), Clean(string(f.Cause.Status)))
		}
		if f.Cause.Declaration != "" {
			fmt.Fprintf(&b, "  rule       %s\n", short(f.Cause.Declaration))
		}
		for i, e := range f.Cause.Evidence {
			if i == 8 {
				fmt.Fprintf(&b, "  evidence   %d more\n", len(f.Cause.Evidence)-i)
				break
			}
			fmt.Fprintf(&b, "  evidence   %s\n", short(e))
		}
		if n := len(f.Occurrences); n > 0 {
			fmt.Fprintf(&b, "  also at    %s\n", plural(n, "other element"))
		}
		if f.Fix != nil && !f.Fix.Usable() && f.Fix.CSS != "" {
			fmt.Fprintf(&b, "  fix        %s\n", short(unsafe(f.Fix)))
		} else if f.Fix.Usable() {
			fmt.Fprintf(&b, "  fix        %s\n", short(f.Fix.CSS))
			fmt.Fprintf(&b, "  scope      %s\n", short(scope(f.Fix.Scope)))
			fmt.Fprintf(&b, "  verified   %s\n", verdict(f.Fix.Verification))
		}
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\nWarnings\n")
		for _, s := range r.Warnings {
			fmt.Fprintf(&b, "  %s\n", Clean(s))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// MarkdownText escapes untrusted text for a Markdown paragraph: no markup, no HTML,
// no links, no mentions.
func MarkdownText(s string) string {
	var b strings.Builder
	for _, r := range Clean(s) {
		switch r {
		case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '|', '~', '=', '$':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '&':
			b.WriteString("&amp;")
		case ':': // stops automatic links
			b.WriteString("&#58;")
		case '@': // a mention would notify somebody
			b.WriteString("@\u200b")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func longestRun(s string) int {
	best, n := 0, 0
	for _, r := range s {
		if r == '`' {
			n++
			best = max(best, n)
		} else {
			n = 0
		}
	}
	return best
}

// MarkdownCode puts untrusted text in a code span that it cannot close.
func MarkdownCode(s string) string {
	s = Clean(s)
	if s == "" {
		return ""
	}
	fence := strings.Repeat("`", longestRun(s)+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}

// MarkdownBlock puts untrusted text in a code block that it cannot close.
func MarkdownBlock(lang, s string) string {
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, s)
	fence := strings.Repeat("`", max(3, longestRun(s)+1))
	return fence + lang + "\n" + strings.TrimRight(s, "\n") + "\n" + fence
}

// maxMarkdownFindings keeps the report within the size of a comment.
const maxMarkdownFindings = 20

// Markdown writes a concise report for a pull request comment.
func Markdown(w io.Writer, r *model.Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "### Visual comparison: %s\n\n", MarkdownText(headline(r)))
	fmt.Fprintf(&b, "Reference %s, target %s, viewport %s.\n", MarkdownCode(truncate(r.Reference.URL, 300)), MarkdownCode(truncate(r.Target.URL, 300)), viewport(r.Options.Viewport))
	if !r.Summary.Identical {
		fmt.Fprintf(&b, "Elements in the changed areas: %s.\n", investigated(r.Summary))
		fmt.Fprintf(&b, "Differences not listed: %s.\n", hidden(r))
	}
	if r.CombinedFix != nil {
		fmt.Fprintf(&b, "\nTogether, %s.\n", MarkdownText(combined(r.CombinedFix)))
	}
	for i, f := range r.Findings {
		if i == maxMarkdownFindings {
			fmt.Fprintf(&b, "\n%s not listed.\n", plural(len(r.Findings)-i, "more finding"))
			break
		}
		fmt.Fprintf(&b, "\n**%s. %s** (%s)\n\n", MarkdownText(f.ID), MarkdownText(truncate(f.Title, 200)), MarkdownText(string(f.Severity)))
		if s := weight(r, f); s != "" {
			fmt.Fprintf(&b, "- Impact: %s\n", MarkdownText(s))
		}
		if f.Target != nil && f.Target.Selector != "" {
			fmt.Fprintf(&b, "- Element: %s\n", MarkdownCode(truncate(f.Target.Selector, 200)))
		} else if f.Reference != nil && f.Reference.Selector != "" {
			fmt.Fprintf(&b, "- Element in the reference: %s\n", MarkdownCode(truncate(f.Reference.Selector, 200)))
		}
		if f.Cause.Summary != "" {
			fmt.Fprintf(&b, "- Cause, %s: %s\n", MarkdownText(string(f.Cause.Status)), MarkdownText(truncate(f.Cause.Summary, 300)))
		}
		if f.Cause.Declaration != "" {
			fmt.Fprintf(&b, "- Rule: %s\n", MarkdownCode(truncate(f.Cause.Declaration, 300)))
		}
		if f.Fix != nil && !f.Fix.Usable() && f.Fix.CSS != "" {
			fmt.Fprintf(&b, "- Fix: %s\n", MarkdownText(truncate(unsafe(f.Fix), 400)))
		} else if f.Fix.Usable() {
			fmt.Fprintf(&b, "- Scope of the fix: %s\n", MarkdownText(truncate(scope(f.Fix.Scope), 300)))
			fmt.Fprintf(&b, "- Fix: %s\n\n%s\n", MarkdownText(verdict(f.Fix.Verification)), MarkdownBlock("css", truncate(f.Fix.CSS, 2000)))
		}
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\n**Warnings**\n\n")
		for i, s := range r.Warnings {
			if i == 10 {
				fmt.Fprintf(&b, "- %d more\n", len(r.Warnings)-i)
				break
			}
			fmt.Fprintf(&b, "- %s\n", MarkdownText(truncate(s, 300)))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
