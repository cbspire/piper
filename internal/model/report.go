package model

import (
	"strings"
	"time"
)

// SchemaVersion versions the JSON report. Bump the minor for additions and the
// major for anything that can break a consumer.
const SchemaVersion = "1.0"

// Options controls a comparison. The zero value is not usable: call
// DefaultOptions and change what is needed.
type Options struct {
	Viewport    Viewport `json:"viewport"`
	ColorScheme string   `json:"colorScheme"` // "light" or "dark"
	UserAgent   string   `json:"userAgent,omitempty"`
	Locale      string   `json:"locale,omitempty"`

	WaitUntil    string        `json:"waitUntil"` // "load" or "networkidle"
	WaitSelector string        `json:"waitSelector,omitempty"`
	WaitExtra    time.Duration `json:"waitExtra"`  // nanoseconds in JSON
	NavTimeout   time.Duration `json:"navTimeout"` // per page
	Timeout      time.Duration `json:"timeout"`    // whole comparison
	Scroll       bool          `json:"scroll"`     // scroll through the page to trigger lazy loading

	Threshold       float64  `json:"threshold"`     // perceptual colour distance 0..1 under which pixels are equal
	AntiAliasing    bool     `json:"antiAliasing"`  // ignore anti-aliased pixels
	MinRegionArea   int      `json:"minRegionArea"` // changed pixels under which a region is noise
	IgnoreSelectors []string `json:"ignoreSelectors,omitempty"`
	IgnoreRegions   []Rect   `json:"ignoreRegions,omitempty"` // in reference coordinates
	HideSelectors   []string `json:"hideSelectors,omitempty"` // visibility:hidden before capture, e.g. cookie banners

	// CheckStability loads each page twice and leaves out what the server
	// changes between two visits.
	CheckStability bool `json:"checkStability"`

	Verify       bool          `json:"verify"`       // also try the proposed fixes, in the same browser session
	MaxVerify    int           `json:"maxVerify"`    // at most this many findings
	VerifyBudget time.Duration `json:"verifyBudget"` // time after which no other fix is tried

	AllowInternal []string `json:"allowInternal,omitempty"` // internal hosts ("host" or "host:port") the user authorised

	// Credentials are never written to a report or to the database.
	Reference Credentials `json:"-"`
	Target    Credentials `json:"-"`
}

// Credentials are sent only to the origin of the page they belong to.
type Credentials struct {
	Headers map[string]string `json:"headers,omitempty"`
	Cookies []Cookie          `json:"cookies,omitempty"`
}

// Cookie is set before navigation. An empty domain means the host of the page.
type Cookie struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Domain string `json:"domain,omitempty"`
	Path   string `json:"path,omitempty"`
}

// Viewport presets.
var (
	Desktop = Viewport{Name: "desktop", Width: 1440, Height: 900, DPR: 1}
	Mobile  = Viewport{Name: "mobile", Width: 390, Height: 844, DPR: 2, Mobile: true}
)

// DefaultOptions returns the options of a plain desktop comparison.
func DefaultOptions() Options {
	return Options{
		Viewport: Desktop, ColorScheme: "light", WaitUntil: "networkidle",
		WaitExtra: 300 * time.Millisecond, NavTimeout: 45 * time.Second, Timeout: 5 * time.Minute, Scroll: true,
		Threshold: 0.1, AntiAliasing: true, MinRegionArea: 4,
		MaxVerify: 40, VerifyBudget: time.Minute,
	}
}

// Severity orders findings by how visible they are.
type Severity string

const (
	SeverityHigh   Severity = "high"
	SeverityMedium Severity = "medium"
	SeverityLow    Severity = "low"
	SeverityInfo   Severity = "info"
)

// Category is what kind of difference a finding describes.
type Category string

const (
	CategoryColor      Category = "color"      // colours, borders, shadows, opacity
	CategoryTypography Category = "typography" // font, size, weight, spacing
	CategorySpacing    Category = "spacing"    // margin, padding, gap
	CategoryLayout     Category = "layout"     // position, size, alignment
	CategoryContent    Category = "content"    // text or image differs
	CategoryMissing    Category = "missing"    // only in the reference
	CategoryExtra      Category = "extra"      // only in the target
	CategoryUnknown    Category = "unknown"    // pixels differ and nothing explains it
)

// CauseStatus is how well a cause is supported by evidence.
type CauseStatus string

const (
	// CauseConfirmed: the fix was applied in the browser and removed the difference.
	CauseConfirmed CauseStatus = "confirmed"
	// CauseProbable: computed styles and geometry agree, but it was not proved.
	CauseProbable CauseStatus = "probable"
	// CauseUnexplained: pixels differ and no CSS difference accounts for it.
	CauseUnexplained CauseStatus = "unexplained"
)

// Region is a cluster of differing pixels, in CSS pixels. The two rectangles
// have different positions when the content was shifted. A side is nil when the
// area exists only on the other one.
type Region struct {
	ID            string  `json:"id"` // "r1", "r2", ...
	Reference     *Rect   `json:"reference,omitempty"`
	Target        *Rect   `json:"target,omitempty"`
	ChangedPixels int     `json:"changedPixels"`   // device pixels
	MeanDelta     float64 `json:"meanDelta"`       // 0..1 over the changed pixels
	Shift         *Shift  `json:"shift,omitempty"` // nil when no movement explains the region better than none
	Soft          bool    `json:"soft,omitempty"`  // same picture resampled or compressed differently: alike once blurred
}

// Shift is the local movement that makes the two sides of a region most alike.
type Shift struct {
	X        float64 `json:"x"`        // target minus reference, CSS pixels
	Y        float64 `json:"y"`        // after the band offset
	Residual float64 `json:"residual"` // share of the changed pixels left after undoing the movement; near 0: it only moved
}

// ElementRef describes one side of a matched element in a report.
type ElementRef struct {
	Node       int      `json:"node"`     // index in Page.Nodes
	Selector   string   `json:"selector"` // for a text node, the selector of its parent
	Tag        string   `json:"tag"`
	Kind       NodeKind `json:"kind"`
	Role       string   `json:"role,omitempty"`
	Name       string   `json:"name,omitempty"`
	Text       string   `json:"text,omitempty"` // truncated
	HTML       string   `json:"html"`           // outer HTML rebuilt from the snapshot, truncated, secrets removed
	Breadcrumb []string `json:"breadcrumb"`     // root first
	Rect       Rect     `json:"rect"`
}

// StyleDiff is one computed property that differs after normalisation.
type StyleDiff struct {
	Property  string `json:"property"`
	Reference string `json:"reference"`
	Target    string `json:"target"`
	Category  string `json:"category"` // "typography", "layout", "appearance"
	Visual    bool   `json:"visual"`   // false when it cannot be seen in the pixels
}

// Cause explains a finding.
type Cause struct {
	Status      CauseStatus `json:"status"`
	Confidence  float64     `json:"confidence"`         // 0..1
	Summary     string      `json:"summary"`            // one sentence
	Evidence    []string    `json:"evidence"`           // measured facts, one per line
	Selector    string      `json:"selector,omitempty"` // target element that is responsible; may be an ancestor
	Property    string      `json:"property,omitempty"`
	Rules       []Rule      `json:"rules,omitempty"`          // target declarations responsible for the property
	Reference   []Rule      `json:"referenceRules,omitempty"` // the equivalent ones in the reference
	Declaration string      `json:"declaration,omitempty"`    // the target declaration to change, "file.css:12 .a { color: red }"
}

// Declaration is one property of a patch.
type Declaration struct {
	Property string `json:"property"`
	Value    string `json:"value"`
	Previous string `json:"previous,omitempty"` // computed value in the target now
}

// Fix is a proposed correction for the target. Piper never applies it to the site.
type Fix struct {
	Selector     string        `json:"selector"`
	Media        string        `json:"media,omitempty"`
	Declarations []Declaration `json:"declarations"`
	CSS          string        `json:"css"` // ready to copy
	Note         string        `json:"note,omitempty"`
	Verification *Verification `json:"verification,omitempty"`
	Scope        *Scope        `json:"scope,omitempty"`
}

// Usable tells whether a fix can be tried and proposed: it has CSS, and its
// selector is not known to change elements that are right. Reports from before
// the scope was checked have none.
func (f *Fix) Usable() bool {
	return f != nil && strings.TrimSpace(f.CSS) != "" && (f.Scope == nil || f.Scope.Safe)
}

// Scope tells which elements of the target page a selector reaches.
type Scope struct {
	Matches  int    `json:"matches"`  // elements it matches
	Affected int    `json:"affected"` // of those, the ones that have the difference
	Safe     bool   `json:"safe"`     // every other one has the wanted value already, or is not seen
	Note     string `json:"note,omitempty"`
	Uniform  bool   `json:"-"` // no element that is right has the value that the fix replaces
}

// Verification is the measured effect of a fix injected in a temporary session.
type Verification struct {
	Status       string    `json:"status"` // "improved", "resolved", "unchanged", "regressed", "failed"
	CSS          string    `json:"css"`
	BeforePixels int       `json:"beforePixels"` // changed pixels in the affected area
	AfterPixels  int       `json:"afterPixels"`
	PageBefore   int       `json:"pageBefore"` // changed pixels in the whole page
	PageAfter    int       `json:"pageAfter"`
	Improvement  float64   `json:"improvement"` // 1 = gone, 0 = no effect, negative = worse; affected area
	Restored     bool      `json:"restored"`    // the document went back to its original pixels afterwards
	Error        string    `json:"error,omitempty"`
	VerifiedAt   time.Time `json:"verifiedAt"`
}

// CombinedFix is the patch made of every fix that helped, measured as a whole.
type CombinedFix struct {
	CSS          string   `json:"css"`          // the fixes in the order they were applied
	Findings     []string `json:"findings"`     // the same order
	BeforePixels int      `json:"beforePixels"` // changed pixels in the whole page
	AfterPixels  int      `json:"afterPixels"`
}

// Finding is one problem worth fixing. Recurring and cascading differences are
// folded in a single finding.
type Finding struct {
	ID           string       `json:"id"` // "f1", "f2", ...
	Title        string       `json:"title"`
	Severity     Severity     `json:"severity"`
	Category     Category     `json:"category"`
	Regions      []string     `json:"regions"`             // Region ids this finding accounts for
	Reference    *ElementRef  `json:"reference,omitempty"` // nil when the element is extra
	Target       *ElementRef  `json:"target,omitempty"`    // nil when the element is missing
	MatchScore   float64      `json:"matchConfidence"`     // confidence of the element pair
	Styles       []StyleDiff  `json:"styles"`              // differences on the element
	Offset       *Offset      `json:"offset,omitempty"`    // position and size change
	Cause        Cause        `json:"cause"`
	Fix          *Fix         `json:"fix,omitempty"`
	Alternatives []Fix        `json:"alternatives,omitempty"` // other candidate causes for the same pixels, best first
	Occurrences  []Occurrence `json:"occurrences,omitempty"`  // other elements with the same cause
	Cascaded     int          `json:"cascaded"`               // elements displaced only as a consequence
	Pixels       int          `json:"changedPixels"`
	Impact       int          `json:"impact"` // changed pixels the cause accounts for, with what is suppressed because of it
}

// Suppressed is a difference that is not a finding, because a finding explains
// it or because nothing can be said about it.
type Suppressed struct {
	Regions []string    `json:"regions"`
	Element *ElementRef `json:"element,omitempty"`
	By      string      `json:"by,omitempty"` // id of the finding that explains it
	Reason  string      `json:"reason"`
}

// Offset is target minus reference, in CSS pixels, relative to the closest
// matched ancestor so that inherited displacement is not counted.
type Offset struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Occurrence is another place where the same finding shows up.
type Occurrence struct {
	Reference *ElementRef `json:"reference,omitempty"`
	Target    *ElementRef `json:"target,omitempty"`
}

// Band maps a horizontal strip of the reference on the target. H is the height
// of the strip; a strip on one side only has the other coordinate at -1.
type Band struct {
	ReferenceY float64 `json:"referenceY"`
	TargetY    float64 `json:"targetY"`
	H          float64 `json:"h"`
}

// Summary is the headline of a report.
type Summary struct {
	Similarity     float64          `json:"similarity"`    // 0..1 after content alignment
	RawSimilarity  float64          `json:"rawSimilarity"` // 0..1 comparing the same coordinates
	ChangedPixels  int              `json:"changedPixels"` // after alignment
	RawChanged     int              `json:"rawChangedPixels"`
	ComparedPixels int              `json:"comparedPixels"`
	IgnoredPixels  int              `json:"ignoredPixels"`
	Regions        int              `json:"regions"`
	Findings       int              `json:"findings"`
	BySeverity     map[Severity]int `json:"bySeverity"`
	Matched        int              `json:"matchedElements"`
	OnlyReference  int              `json:"unmatchedReference"`
	OnlyTarget     int              `json:"unmatchedTarget"`
	Implementation int              `json:"implementationOnly"` // matched pairs that differ in code but not in pixels
	Identical      bool             `json:"identical"`          // no changed pixels after thresholds
}

// Side describes one captured page in a report.
type Side struct {
	URL        string    `json:"url"`
	FinalURL   string    `json:"finalUrl"`
	Title      string    `json:"title"`
	CapturedAt time.Time `json:"capturedAt"`
	Width      int       `json:"width"` // screenshot, device pixels
	Height     int       `json:"height"`
}

// ImplementationNote is a difference in code that does not show in the pixels.
type ImplementationNote struct {
	Kind      string      `json:"kind"` // "tag", "ancestor-style", "structure", "style"
	Summary   string      `json:"summary"`
	Reference *ElementRef `json:"reference,omitempty"`
	Target    *ElementRef `json:"target,omitempty"`
	Styles    []StyleDiff `json:"styles,omitempty"`
}

// Unmatched is an element without a counterpart.
type Unmatched struct {
	Side    string     `json:"side"` // "reference" or "target"
	Element ElementRef `json:"element"`
}

// Report is the versioned result of one comparison at one viewport.
type Report struct {
	Schema    string    `json:"schemaVersion"`
	Tool      string    `json:"tool"` // "piper <version>"
	ID        string    `json:"id"`
	Group     string    `json:"group,omitempty"` // comparisons started together, one per viewport
	CreatedAt time.Time `json:"createdAt"`
	Duration  int64     `json:"durationMs"`
	Browser   string    `json:"browser"`

	Options   Options `json:"options"`
	Reference Side    `json:"reference"`
	Target    Side    `json:"target"`
	Summary   Summary `json:"summary"`

	Findings       []Finding            `json:"findings"`
	CombinedFix    *CombinedFix         `json:"combinedFix,omitempty"` // nil when no fix helped
	Regions        []Region             `json:"regions"`
	Suppressed     []Suppressed         `json:"suppressed,omitempty"` // for debugging, capped
	SuppressedAll  int                  `json:"suppressedTotal,omitempty"`
	Bands          []Band               `json:"bands"`
	Unmatched      []Unmatched          `json:"unmatched"`      // visible ones, capped
	Implementation []ImplementationNote `json:"implementation"` // capped
	Ignored        []Rect               `json:"ignored"`        // reference coordinates
	Unstable       []UnstableArea       `json:"unstable"`       // why some of the ignored areas are ignored
	Warnings       []string             `json:"warnings"`
}

// UnstableArea is a part of one page that is not the same every time.
type UnstableArea struct {
	Side     string `json:"side"` // "reference" or "target"
	Rect     Rect   `json:"rect"` // in the coordinates of that side
	Selector string `json:"selector,omitempty"`
	Reason   string `json:"reason"`
}

// Artifact names. All of them are PNG files next to report.json.
const (
	ArtifactReference = "reference.png"
	ArtifactTarget    = "target.png"
	ArtifactDiff      = "diff.png"    // reference dimmed, changed pixels in red; reference coordinates
	ArtifactHeatmap   = "heatmap.png" // same coordinates
	ArtifactMask      = "mask.png"    // white where changed
)

// SuppressedCount counts the differences that are not findings, also those over
// the cap of the list.
func (r *Report) SuppressedCount() int { return max(r.SuppressedAll, len(r.Suppressed)) }
