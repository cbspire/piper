// Package compact has the short answers for coding agents, shared by the
// command line and the MCP server. Lists are paged, long strings are cut and
// say so, and screenshots and DOM snapshots are never included.
package compact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/cbspire/piper/internal/engine"
	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/report"
	"github.com/cbspire/piper/internal/store"
)

// Schema versions these shapes, apart from the full report: fields can be added
// within a number, and anything else changes it.
const Schema = "piper.compact/1"

// Write prints an answer as one line of JSON that starts with the schema.
func Write(w io.Writer, v any) error {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return err
	}
	rest := bytes.TrimPrefix(b.Bytes(), []byte("{"))
	comma := ","
	if bytes.HasPrefix(rest, []byte("}")) {
		comma = ""
	}
	_, err := fmt.Fprintf(w, `{"schema":%q%s%s`, Schema, comma, rest)
	return err
}

// cutter cleans and shortens strings of a page, and remembers whether it did.
type cutter struct{ cut bool }

func (c *cutter) text(s string, n int) string {
	r := []rune(report.Clean(s))
	if len(r) > n {
		c.cut = true
		return string(r[:n]) + "…"
	}
	return string(r)
}

func (c *cutter) list(l []string, n, length int) []string {
	var out []string
	for i, s := range l {
		if i == n {
			c.cut = true
			return append(out, fmt.Sprintf("%d more", len(l)-n))
		}
		out = append(out, c.text(s, length))
	}
	return out
}

// Areas counts the elements of the changed areas.
type Areas struct {
	Matched       int `json:"matched"`
	OnlyReference int `json:"onlyInReference"`
	OnlyTarget    int `json:"onlyInTarget"`
	CodeOnly      int `json:"differInCodeOnly"`
}

// Difference is a finding in a list.
type Difference struct {
	ID            string       `json:"id"`
	Severity      string       `json:"severity"`
	Category      string       `json:"category"`
	Title         string       `json:"title"`
	Selector      string       `json:"selector,omitempty" jsonschema:"in the target, or in the reference when the element is missing"`
	Cause         string       `json:"cause,omitempty"`
	CauseStatus   string       `json:"causeStatus" jsonschema:"confirmed, probable or unexplained"`
	ChangedPixels int          `json:"changedPixels"`
	Impact        int          `json:"impact" jsonschema:"changed pixels that the cause accounts for, with the differences it explains elsewhere"`
	Occurrences   int          `json:"occurrences,omitempty" jsonschema:"other elements with the same cause"`
	Fix           string       `json:"fix,omitempty" jsonschema:"measured effect of the proposed fix, or unverified, or unsafe when its selector would change elements that are right"`
	Scope         *model.Scope `json:"scope,omitempty" jsonschema:"what the selector of the fix reaches"`
}

// Patch is the effect of every fix that helped, applied together.
type Patch struct {
	Findings     []string `json:"findings"`
	BeforePixels int      `json:"beforePixels" jsonschema:"changed pixels in the whole page"`
	AfterPixels  int      `json:"afterPixels"`
	CSS          string   `json:"css,omitempty"`
}

// Comparison is the summary of a comparison.
type Comparison struct {
	ID            string  `json:"id"`
	Group         string  `json:"group,omitempty"`
	Status        string  `json:"status"`
	Stage         string  `json:"stage,omitempty" jsonschema:"verifying while the fixes of a finished comparison are tried"`
	Error         string  `json:"error,omitempty"`
	CreatedAt     string  `json:"createdAt,omitempty"`
	Reference     string  `json:"reference"`
	Target        string  `json:"target"`
	Viewport      string  `json:"viewport"`
	Identical     bool    `json:"identical"`
	Similarity    float64 `json:"similarity" jsonschema:"from 0 to 1, after aligning the content"`
	ChangedPixels int     `json:"changedPixels"`
	Findings      int     `json:"findings"`
	Suppressed    int     `json:"suppressed,omitempty" jsonschema:"differences left out because a finding explains them or nothing can be said about them"`
	Regions       int     `json:"regions,omitempty" jsonschema:"raw clusters of changed pixels"`
	RawSimilarity float64 `json:"rawSimilarity" jsonschema:"from 0 to 1, comparing the same coordinates"`
	// Areas covers only the places where pixels changed.
	Areas     *Areas       `json:"elementsInChangedAreas,omitempty" jsonschema:"counts for the changed areas only, not for the whole page"`
	Top       []Difference `json:"topFindings,omitempty"`
	Combined  *Patch       `json:"combinedFix,omitempty" jsonschema:"effect of all the fixes that helped, once verified"`
	Warnings  []string     `json:"warnings,omitempty"`
	Truncated bool         `json:"truncated,omitempty" jsonschema:"some text or list was cut"`
}

// Viewport is WIDTHxHEIGHT@DPR.
func Viewport(v model.Viewport) string { return fmt.Sprintf("%dx%d@%g", v.Width, v.Height, v.DPR) }

// FromRecord summarises an entry of the history.
func FromRecord(r *store.Record) Comparison {
	var c cutter
	out := Comparison{
		ID: r.ID, Group: r.Group, Status: string(r.Status), Stage: r.Stage, Error: c.text(r.Error, 500),
		Reference: c.text(r.Reference, 500), Target: c.text(r.Target, 500), Viewport: Viewport(r.Viewport),
	}
	if !r.CreatedAt.IsZero() {
		out.CreatedAt = r.CreatedAt.UTC().Format(time.RFC3339)
	}
	if r.Summary != nil {
		out.summary(*r.Summary)
	}
	out.Truncated = c.cut
	return out
}

func (c *Comparison) summary(s model.Summary) {
	c.Identical, c.Similarity, c.RawSimilarity = s.Identical, s.Similarity, s.RawSimilarity
	c.ChangedPixels, c.Findings, c.Regions = s.ChangedPixels, s.Findings, s.Regions
	c.Areas = &Areas{s.Matched, s.OnlyReference, s.OnlyTarget, s.Implementation}
}

// WithReport adds the first findings, the combined fix and the warnings.
func WithReport(r *store.Record, rep *model.Report, top int) Comparison {
	out := FromRecord(r)
	out.summary(rep.Summary)
	c := cutter{out.Truncated}
	out.Suppressed = rep.SuppressedCount()
	for i := range min(top, len(rep.Findings)) {
		out.Top = append(out.Top, c.difference(&rep.Findings[i]))
	}
	if p := rep.CombinedFix; p != nil {
		out.Combined = &Patch{Findings: p.Findings, BeforePixels: p.BeforePixels, AfterPixels: p.AfterPixels}
	}
	out.Warnings = c.list(rep.Warnings, 10, 300)
	out.Truncated = c.cut
	return out
}

func (c *cutter) difference(f *model.Finding) Difference {
	d := Difference{
		ID: f.ID, Severity: string(f.Severity), Category: string(f.Category), Title: c.text(f.Title, 200),
		Cause: c.text(f.Cause.Summary, 300), CauseStatus: string(f.Cause.Status), ChangedPixels: f.Pixels, Impact: f.Impact, Occurrences: len(f.Occurrences),
	}
	if f.Target != nil {
		d.Selector = c.text(f.Target.Selector, 200)
	} else if f.Reference != nil {
		d.Selector = c.text(f.Reference.Selector, 200)
	}
	if f.Fix != nil {
		d.Fix = "unverified"
		if f.Fix.Verification != nil {
			d.Fix = f.Fix.Verification.Status
		}
		if f.Fix.Scope != nil {
			scope := *f.Fix.Scope
			scope.Note = c.text(scope.Note, 300)
			d.Scope = &scope
			if !scope.Safe {
				d.Fix = "unsafe"
			}
		}
	}
	return d
}

// Query selects findings. Empty fields select everything.
type Query struct {
	Severities, Categories []string
	Search                 string
	Fixable                bool // only those with a CSS fix that can be used
	Offset, Limit          int
}

// Page is a part of the findings that a query selects.
type Page struct {
	Total       int          `json:"total" jsonschema:"findings that pass the filters"`
	Differences []Difference `json:"differences"`
	NextOffset  int          `json:"nextOffset,omitempty" jsonschema:"present when there are more"`
	Truncated   bool         `json:"truncated,omitempty" jsonschema:"some text was cut"`
}

// List returns the findings of a report, those with the largest impact first.
func List(rep *model.Report, q Query) Page {
	out := Page{Differences: []Difference{}}
	var c cutter
	search := strings.ToLower(q.Search)
	in := func(l []string, s string) bool { return len(l) == 0 || slices.Contains(l, s) }
	for i := range rep.Findings {
		f := &rep.Findings[i]
		text := f.Title + "\n" + f.Cause.Summary + "\n" + f.Cause.Selector
		for _, e := range []*model.ElementRef{f.Reference, f.Target} {
			if e != nil {
				text += "\n" + e.Selector
			}
		}
		if !in(q.Severities, string(f.Severity)) || !in(q.Categories, string(f.Category)) || !strings.Contains(strings.ToLower(text), search) || q.Fixable && !f.Fix.Usable() {
			continue
		}
		if out.Total >= q.Offset && len(out.Differences) < q.Limit {
			out.Differences = append(out.Differences, c.difference(f))
		}
		out.Total++
	}
	if end := max(0, q.Offset) + len(out.Differences); end < out.Total && len(out.Differences) > 0 {
		out.NextOffset = end
	}
	out.Truncated = c.cut
	return out
}

// Hidden is a suppressed difference.
type Hidden struct {
	Selector string   `json:"selector,omitempty"`
	By       string   `json:"by,omitempty" jsonschema:"finding that explains it"`
	Reason   string   `json:"reason"`
	Regions  []string `json:"regions,omitempty"`
}

// Raw is what a report has besides the findings, for debugging.
type Raw struct {
	Total      int            `json:"total"`
	Suppressed []Hidden       `json:"suppressed,omitempty"`
	Regions    []model.Region `json:"regions,omitempty"`
	NextOffset int            `json:"nextOffset,omitempty" jsonschema:"present when there are more"`
	Truncated  bool           `json:"truncated,omitempty" jsonschema:"some text was cut, or the report does not have them all"`
}

func (r *Raw) window(offset, limit, n int) (from, to int) {
	from = min(max(offset, 0), n)
	if to = min(from+limit, n); to < n {
		r.NextOffset = to
	}
	return from, to
}

// ListSuppressed returns the differences that are not findings.
func ListSuppressed(rep *model.Report, offset, limit int) Raw {
	out := Raw{Total: rep.SuppressedCount()}
	c := cutter{out.Total > len(rep.Suppressed)}
	from, to := out.window(offset, limit, len(rep.Suppressed))
	for _, s := range rep.Suppressed[from:to] {
		h := Hidden{By: s.By, Reason: c.text(s.Reason, 300), Regions: c.list(s.Regions, 20, 20)}
		if s.Element != nil {
			h.Selector = c.text(s.Element.Selector, 200)
		}
		out.Suppressed = append(out.Suppressed, h)
	}
	out.Truncated = c.cut
	return out
}

// ListRegions returns the clusters of changed pixels.
func ListRegions(rep *model.Report, offset, limit int) Raw {
	out := Raw{Total: len(rep.Regions)}
	from, to := out.window(offset, limit, len(rep.Regions))
	out.Regions = rep.Regions[from:to]
	return out
}

// Element is one side of a finding.
type Element struct {
	Selector   string     `json:"selector"`
	Breadcrumb string     `json:"breadcrumb,omitempty"`
	Role       string     `json:"role,omitempty"`
	Name       string     `json:"name,omitempty"`
	Text       string     `json:"text,omitempty"`
	HTML       string     `json:"html,omitempty" jsonschema:"shortened"`
	Rect       model.Rect `json:"rect" jsonschema:"CSS pixels in the document"`
}

// Style is a computed property that differs.
type Style struct {
	Property  string `json:"property"`
	Reference string `json:"reference"`
	Target    string `json:"target"`
}

// Fix is a proposed correction.
type Fix struct {
	CSS          string        `json:"css"`
	Note         string        `json:"note,omitempty"`
	Verification *Verification `json:"verification,omitempty"`
}

// Verification is the measured effect of a fix.
type Verification struct {
	Status       string  `json:"status" jsonschema:"resolved, improved, unchanged, regressed or failed"`
	BeforePixels int     `json:"beforePixels" jsonschema:"changed pixels in the area of the finding"`
	AfterPixels  int     `json:"afterPixels"`
	PageBefore   int     `json:"pageBefore" jsonschema:"changed pixels in the whole page"`
	PageAfter    int     `json:"pageAfter"`
	Improvement  float64 `json:"improvement" jsonschema:"1 is gone, 0 no effect, negative worse"`
	Restored     bool    `json:"restored" jsonschema:"the page went back to its original pixels"`
	Error        string  `json:"error,omitempty"`
}

// FromVerification accepts nil.
func FromVerification(v *model.Verification) *Verification {
	if v == nil {
		return nil
	}
	var c cutter
	return &Verification{v.Status, v.BeforePixels, v.AfterPixels, v.PageBefore, v.PageAfter, v.Improvement, v.Restored, c.text(v.Error, 300)}
}

// Inspection is what is known about one finding.
type Inspection struct {
	Difference
	Regions        []string      `json:"regions,omitempty"`
	Reference      *Element      `json:"referenceElement,omitempty"`
	Target         *Element      `json:"targetElement,omitempty"`
	Offset         *model.Offset `json:"offset,omitempty" jsonschema:"target minus reference, CSS pixels"`
	Evidence       []string      `json:"evidence,omitempty"`
	Responsible    string        `json:"responsibleSelector,omitempty" jsonschema:"target element that causes it, which can be an ancestor"`
	Declaration    string        `json:"declaration,omitempty" jsonschema:"the target declaration to change"`
	Styles         []Style       `json:"styles,omitempty"`
	TargetRules    []string      `json:"targetRules,omitempty"`
	ReferenceRules []string      `json:"referenceRules,omitempty"`
	AlsoAt         []string      `json:"alsoAt,omitempty"`
	Proposed       *Fix          `json:"proposedFix,omitempty"`
	Alternatives   []Fix         `json:"alternatives,omitempty" jsonschema:"other candidate fixes for the same pixels, best first"`
	Truncated      bool          `json:"truncated,omitempty" jsonschema:"some text or list was cut"`
}

// Find returns a finding by its id.
func Find(rep *model.Report, id string) (*model.Finding, error) {
	for i := range rep.Findings {
		if rep.Findings[i].ID == id {
			return &rep.Findings[i], nil
		}
	}
	return nil, engine.ErrNoFinding
}

func (c *cutter) element(e *model.ElementRef) *Element {
	if e == nil {
		return nil
	}
	return &Element{
		Selector: c.text(e.Selector, 300), Breadcrumb: c.text(strings.Join(e.Breadcrumb, " > "), 400), Role: c.text(e.Role, 50),
		Name: c.text(e.Name, 150), Text: c.text(e.Text, 200), HTML: c.text(e.HTML, 600), Rect: e.Rect,
	}
}

func (c *cutter) rules(rs []model.Rule) []string {
	var all []string
	for _, r := range rs {
		s := fmt.Sprintf("%s { %s: %s", r.Selector, r.Property, r.Value)
		if r.Important {
			s += " !important"
		}
		s += " }"
		if r.Media != "" {
			s = "@media " + r.Media + " { " + s + " }"
		}
		if r.Resolved != "" {
			s += " /* " + r.Resolved + " */"
		}
		if r.Inherited != "" {
			s += " inherited from " + r.Inherited
		}
		if !r.Active {
			s += " (overridden)"
		}
		if r.Source != "" {
			s = fmt.Sprintf("%s:%d %s", c.text(r.Source, 150), r.Line, s)
		}
		all = append(all, s)
	}
	return c.list(all, 12, 500)
}

// css keeps the lines.
func (c *cutter) css(s string) string {
	if r := []rune(s); len(r) > 4000 {
		c.cut = true
		return string(r[:4000]) + "\n/* shortened */"
	}
	return s
}

func (c *cutter) fix(f *model.Fix) Fix {
	return Fix{CSS: c.css(f.CSS), Note: c.text(f.Note, 300), Verification: FromVerification(f.Verification)}
}

// Inspect describes one finding.
func Inspect(rep *model.Report, id string) (Inspection, error) {
	f, err := Find(rep, id)
	if err != nil {
		return Inspection{}, err
	}
	var c cutter
	out := Inspection{
		Difference: c.difference(f), Regions: c.list(f.Regions, 20, 20), Reference: c.element(f.Reference), Target: c.element(f.Target),
		Offset: f.Offset, Evidence: c.list(f.Cause.Evidence, 15, 300), Responsible: c.text(f.Cause.Selector, 300), Declaration: c.text(f.Cause.Declaration, 500),
		TargetRules: c.rules(f.Cause.Rules), ReferenceRules: c.rules(f.Cause.Reference),
	}
	for i, d := range f.Styles {
		if i == 40 {
			c.cut = true
			break
		}
		out.Styles = append(out.Styles, Style{c.text(d.Property, 60), c.text(d.Reference, 200), c.text(d.Target, 200)})
	}
	var also []string
	for _, o := range f.Occurrences {
		if o.Target != nil {
			also = append(also, o.Target.Selector)
		} else if o.Reference != nil {
			also = append(also, o.Reference.Selector)
		}
	}
	out.AlsoAt = c.list(also, 10, 200)
	if f.Fix.Usable() {
		fix := c.fix(f.Fix)
		out.Proposed = &fix
	}
	for i := range f.Alternatives {
		if !f.Alternatives[i].Usable() {
			continue
		}
		if len(out.Alternatives) == 5 {
			c.cut = true
			break
		}
		out.Alternatives = append(out.Alternatives, c.fix(&f.Alternatives[i]))
	}
	out.Truncated = c.cut
	return out, nil
}

// Remedy is the fix of one finding.
type Remedy struct {
	Finding     string `json:"finding"`
	Title       string `json:"title"`
	Declaration string `json:"declaration,omitempty" jsonschema:"where the target declares it now"`
	Selector    string `json:"selector,omitempty"`
	Media       string `json:"media,omitempty"`
	// Changes are the declarations of the CSS.
	Changes []model.Declaration `json:"declarations,omitempty" jsonschema:"properties to set, with the value they have now"`
	Fix
	Scope *model.Scope `json:"scope,omitempty" jsonschema:"what the selector reaches in the target"`
}

// Remediation is the CSS to correct the target.
type Remediation struct {
	Fixes     []Remedy `json:"fixes"`
	Combined  *Patch   `json:"combined,omitempty" jsonschema:"all the fixes that helped, measured together"`
	LeftOut   int      `json:"leftOut,omitempty" jsonschema:"fixes not listed because they did not help, were not measured, or are over the limit"`
	Unsafe    int      `json:"unsafe,omitempty" jsonschema:"fixes not listed because their selector would change elements that are right"`
	Truncated bool     `json:"truncated,omitempty" jsonschema:"some CSS or text was cut"`
}

// RemedyQuery selects fixes.
type RemedyQuery struct {
	Finding      string // only this one, whatever it measured
	VerifiedOnly bool   // only those that helped
	Limit        int
	Whole        bool // never cut the CSS
}

// Remedies returns the fixes, without those that were tried and did not help.
func Remedies(rep *model.Report, q RemedyQuery) (Remediation, error) {
	out := Remediation{Fixes: []Remedy{}}
	if q.Finding != "" {
		f, err := Find(rep, q.Finding)
		if err != nil {
			return out, err
		}
		if err := engine.FixError(f); err != nil {
			return out, err
		}
	}
	var c cutter
	for i := range rep.Findings {
		f := &rep.Findings[i]
		if f.Fix == nil || f.Fix.CSS == "" || q.Finding != "" && f.ID != q.Finding {
			continue
		}
		if !f.Fix.Usable() {
			out.Unsafe++
			continue
		}
		status := "unverified"
		if v := f.Fix.Verification; v != nil && v.Status != "failed" { // not measured is not a verdict
			status = v.Status
		}
		helps := status == "resolved" || status == "improved"
		if q.Finding == "" && !helps && (q.VerifiedOnly || status != "unverified") || len(out.Fixes) == q.Limit {
			out.LeftOut++
			continue
		}
		r := Remedy{f.ID, c.text(f.Title, 200), c.text(f.Cause.Declaration, 300), c.text(f.Fix.Selector, 1000), c.text(f.Fix.Media, 300), f.Fix.Declarations, c.fix(f.Fix), f.Fix.Scope}
		if q.Whole {
			r.CSS = f.Fix.CSS
		}
		out.Fixes = append(out.Fixes, r)
	}
	if p := rep.CombinedFix; p != nil && q.Finding == "" {
		out.Combined = &Patch{p.Findings, p.BeforePixels, p.AfterPixels, p.CSS}
		if !q.Whole {
			out.Combined.CSS = c.css(p.CSS)
		}
	}
	out.Truncated = c.cut
	return out, nil
}

// CSS is a stylesheet with the fixes. Those that were measured together are in
// the order they were applied: it matters when two set the same property.
func (r Remediation) CSS() string {
	fixes := slices.Clone(r.Fixes)
	if r.Combined != nil {
		place := func(id string) int {
			if i := slices.Index(r.Combined.Findings, id); i >= 0 {
				return i
			}
			return len(r.Combined.Findings)
		}
		slices.SortStableFunc(fixes, func(a, b Remedy) int { return place(a.Finding) - place(b.Finding) })
	}
	var b strings.Builder
	for i, f := range fixes {
		status := "not verified"
		if f.Verification != nil {
			status = f.Verification.Status
		}
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "/* %s, %s */\n%s\n", f.Finding, status, strings.TrimSpace(f.CSS))
	}
	return b.String()
}

// Verified is the outcome of a verification.
type Verified struct {
	ID        string        `json:"id"`
	Improved  int           `json:"improved" jsonschema:"fixes that resolved or improved their finding"`
	Results   []Result      `json:"results" jsonschema:"in the order they were tried"`
	Combined  *Patch        `json:"combined,omitempty" jsonschema:"all the accepted fixes together"`
	Own       *Verification `json:"own,omitempty" jsonschema:"effect of the CSS that was given; it is not stored"`
	Warnings  []string      `json:"warnings,omitempty"`
	Truncated bool          `json:"truncated,omitempty"`
}

// Result is one tried fix.
type Result struct {
	Finding string `json:"finding"`
	Title   string `json:"title"`
	Fix
	Rejected int `json:"rejectedCandidates,omitempty" jsonschema:"other causes that were tried and helped less"`
}

// FromVerified describes the outcome of a verification with the updated report.
func FromVerified(rep *model.Report, res *engine.VerifyResult) Verified {
	out := Verified{ID: rep.ID, Improved: res.Improved, Results: []Result{}, Own: FromVerification(res.Own)}
	var c cutter
	if res.Own == nil {
		for _, id := range res.Tried {
			f, err := Find(rep, id)
			if err != nil || f.Fix == nil {
				continue
			}
			r := Result{Finding: id, Title: c.text(f.Title, 200), Fix: c.fix(f.Fix)}
			for _, a := range f.Alternatives {
				if a.Verification != nil {
					r.Rejected++
				}
			}
			out.Results = append(out.Results, r)
		}
		if p := rep.CombinedFix; p != nil {
			out.Combined = &Patch{Findings: p.Findings, BeforePixels: p.BeforePixels, AfterPixels: p.AfterPixels}
		}
	}
	out.Warnings = c.list(res.Warnings, 10, 300)
	out.Truncated = c.cut
	return out
}
