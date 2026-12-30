// Package model holds the types shared by the capture, comparison and
// reporting layers. It has no behaviour that depends on a browser.
package model

import "time"

// Rect is a rectangle in CSS pixels, relative to the top left of the document.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Viewport describes the emulated device.
type Viewport struct {
	Name   string  `json:"name"` // "desktop", "mobile", or "WxH"
	Width  int     `json:"width"`
	Height int     `json:"height"`
	DPR    float64 `json:"dpr"`
	Mobile bool    `json:"mobile"`
}

// NodeKind tells what a Node represents.
type NodeKind string

const (
	KindElement NodeKind = "element"
	KindText    NodeKind = "text"
	KindPseudo  NodeKind = "pseudo" // Tag is "::before" or "::after"
)

// Node is one element, rendered text node or pseudo-element. Nodes are kept in
// document order, so a parent always precedes its children.
type Node struct {
	BackendID int64             `json:"backendId"` // CDP id, valid only in the live session
	Parent    int               `json:"parent"`    // index into Page.Nodes, -1 for the root
	Children  []int             `json:"children,omitempty"`
	Kind      NodeKind          `json:"kind"`
	Tag       string            `json:"tag,omitempty"`  // lower case; empty for text
	Text      string            `json:"text,omitempty"` // own text of a text node, whitespace collapsed; content of a pseudo-element
	Role      string            `json:"role,omitempty"` // computed accessibility role
	Name      string            `json:"name,omitempty"` // computed accessible name
	Attrs     map[string]string `json:"attrs,omitempty"`
	Rect      Rect              `json:"rect"`                // border box; for text the union of its line boxes
	LineRects []Rect            `json:"lineRects,omitempty"` // text nodes only
	Style     map[string]string `json:"style,omitempty"`     // computed style; a text node carries its parent's
	Visible   bool              `json:"visible"`             // paints something: laid out, not hidden, not transparent
	Fixed     bool              `json:"fixed,omitempty"`     // position fixed or sticky, itself or by an ancestor
	Image     string            `json:"image,omitempty"`     // resolved image URL, or "svg:<hash>" for an inline SVG
	Paint     int               `json:"paint,omitempty"`     // paint order, higher is on top
	Selector  string            `json:"selector,omitempty"`  // selector that is unique in the page
}

// Page is everything captured from one site except its pixels.
type Page struct {
	URL        string    `json:"url"`
	FinalURL   string    `json:"finalUrl"`
	Title      string    `json:"title"`
	Viewport   Viewport  `json:"viewport"`
	Width      float64   `json:"width"` // document size in CSS pixels
	Height     float64   `json:"height"`
	CapturedAt time.Time `json:"capturedAt"`
	Browser    string    `json:"browser"`
	Nodes      []Node    `json:"nodes"`
	Unstable   []Rect    `json:"unstable,omitempty"` // areas that kept changing between two captures
	Warnings   []string  `json:"warnings,omitempty"`
}

// Rule is one matched CSS declaration with its origin.
type Rule struct {
	Selector  string `json:"selector"`           // "element.style" for the style attribute
	Property  string `json:"property"`           // longhand or shorthand as authored
	Value     string `json:"value"`              // as authored, may contain var()
	Resolved  string `json:"resolved,omitempty"` // with the variables replaced, when it contains var()
	Important bool   `json:"important,omitempty"`
	Active    bool   `json:"active"`              // wins the cascade for its property
	Inherited string `json:"inherited,omitempty"` // selector of the ancestor it is inherited from
	Media     string `json:"media,omitempty"`
	Source    string `json:"source,omitempty"` // stylesheet URL, or "inline"
	Line      int    `json:"line,omitempty"`   // 1-based
	Column    int    `json:"column,omitempty"`
}
