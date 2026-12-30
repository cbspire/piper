package capture

import "strings"

func set(list string) map[string]bool {
	out := map[string]bool{}
	for _, p := range strings.Fields(list) {
		out[p] = true
	}
	return out
}

var inheritedProperties = set(`
	azimuth border-collapse border-spacing caption-side caret-color color color-scheme cursor direction empty-cells
	fill fill-opacity fill-rule stroke stroke-width stroke-opacity stroke-linecap stroke-linejoin stroke-dasharray
	font-family font-feature-settings font-kerning font-optical-sizing font-palette font-size font-size-adjust
	font-stretch font-style font-synthesis-weight font-synthesis-style font-synthesis-small-caps
	font-variant-alternates font-variant-caps font-variant-east-asian font-variant-ligatures font-variant-numeric
	font-variant-position font-variation-settings font-weight -webkit-font-smoothing
	hyphens image-orientation image-rendering letter-spacing line-break line-height
	list-style-image list-style-position list-style-type orphans overflow-wrap paint-order pointer-events quotes
	ruby-align ruby-position tab-size text-align text-align-last text-anchor text-combine-upright text-decoration-skip-ink
	text-emphasis-color text-emphasis-position text-emphasis-style text-indent text-orientation text-rendering
	text-shadow text-size-adjust text-transform text-underline-offset text-underline-position
	text-wrap-mode text-wrap-style user-select visibility white-space white-space-collapse widows word-break word-spacing writing-mode
	-webkit-text-fill-color -webkit-text-stroke-color -webkit-text-stroke-width accent-color`)

// shorthands is needed only when the browser cannot expand a declaration,
// which happens when it holds a variable.
var shorthands = func() map[string][]string {
	out := map[string][]string{}
	add := func(name, longhands string) { out[name] = strings.Fields(longhands) }
	sides := []string{"top", "right", "bottom", "left"}
	each := func(format string) string {
		var l []string
		for _, side := range sides {
			l = append(l, strings.ReplaceAll(format, "*", side))
		}
		return strings.Join(l, " ")
	}
	add("margin", each("margin-*"))
	add("padding", each("padding-*"))
	add("inset", each("*"))
	add("scroll-margin", each("scroll-margin-*"))
	add("scroll-padding", each("scroll-padding-*"))
	for _, k := range []string{"margin", "padding"} {
		add(k+"-inline", k+"-left "+k+"-right")
		add(k+"-block", k+"-top "+k+"-bottom")
	}
	add("inset-inline", "left right")
	add("inset-block", "top bottom")
	for _, k := range []string{"width", "style", "color"} {
		add("border-"+k, each("border-*-"+k))
		add("border-inline-"+k, "border-left-"+k+" border-right-"+k)
		add("border-block-"+k, "border-top-"+k+" border-bottom-"+k)
	}
	line := func(side string) string {
		return "border-" + side + "-width border-" + side + "-style border-" + side + "-color"
	}
	for _, side := range sides {
		add("border-"+side, line(side))
	}
	add("border-inline-start", line("left"))
	add("border-inline-end", line("right"))
	add("border-block-start", line("top"))
	add("border-block-end", line("bottom"))
	add("border-inline", line("left")+" "+line("right"))
	add("border-block", line("top")+" "+line("bottom"))
	image := "border-image-source border-image-slice border-image-width border-image-outset border-image-repeat"
	add("border-image", image)
	add("border", line("top")+" "+line("right")+" "+line("bottom")+" "+line("left")+" "+image)
	add("border-radius", "border-top-left-radius border-top-right-radius border-bottom-right-radius border-bottom-left-radius")
	add("outline", "outline-width outline-style outline-color")
	add("background", "background-image background-position-x background-position-y background-size background-repeat background-attachment background-origin background-clip background-color")
	add("background-position", "background-position-x background-position-y")
	variant := "font-variant-ligatures font-variant-caps font-variant-alternates font-variant-numeric font-variant-east-asian font-variant-position"
	add("font", "font-style font-weight font-stretch font-size line-height font-family font-size-adjust font-kerning font-optical-sizing font-feature-settings font-variation-settings "+variant)
	add("font-variant", variant)
	add("font-synthesis", "font-synthesis-weight font-synthesis-style font-synthesis-small-caps")
	add("list-style", "list-style-type list-style-position list-style-image")
	add("text-decoration", "text-decoration-line text-decoration-thickness text-decoration-style text-decoration-color")
	add("text-emphasis", "text-emphasis-style text-emphasis-color")
	add("text-wrap", "text-wrap-mode text-wrap-style")
	add("white-space", "white-space-collapse text-wrap-mode white-space")
	add("flex", "flex-grow flex-shrink flex-basis")
	add("flex-flow", "flex-direction flex-wrap")
	add("gap", "row-gap column-gap")
	add("grid-gap", "row-gap column-gap")
	add("place-content", "align-content justify-content")
	add("place-items", "align-items justify-items")
	add("place-self", "align-self justify-self")
	template := "grid-template-rows grid-template-columns grid-template-areas"
	add("grid-template", template)
	add("grid", template+" grid-auto-flow grid-auto-rows grid-auto-columns")
	add("grid-row", "grid-row-start grid-row-end")
	add("grid-column", "grid-column-start grid-column-end")
	add("grid-area", "grid-row-start grid-column-start grid-row-end grid-column-end")
	add("columns", "column-width column-count")
	add("column-rule", "column-rule-width column-rule-style column-rule-color")
	add("overflow", "overflow-x overflow-y")
	add("overscroll-behavior", "overscroll-behavior-x overscroll-behavior-y")
	add("container", "container-name container-type")
	add("transition", "transition-property transition-duration transition-timing-function transition-delay transition-behavior")
	add("animation", "animation-name animation-duration animation-timing-function animation-delay animation-iteration-count animation-direction animation-fill-mode animation-play-state")
	add("mask", "mask-image mask-position mask-size mask-repeat mask-origin mask-clip mask-composite mask-mode")
	return out
}()

// logical maps flow-relative longhands to physical ones, for the horizontal
// left-to-right writing mode.
var logical = func() map[string]string {
	out := map[string]string{
		"inline-size": "width", "block-size": "height",
		"min-inline-size": "min-width", "max-inline-size": "max-width",
		"min-block-size": "min-height", "max-block-size": "max-height",
		"inset-inline-start": "left", "inset-inline-end": "right", "inset-block-start": "top", "inset-block-end": "bottom",
		"border-start-start-radius": "border-top-left-radius", "border-start-end-radius": "border-top-right-radius",
		"border-end-start-radius": "border-bottom-left-radius", "border-end-end-radius": "border-bottom-right-radius",
		"overflow-inline": "overflow-x", "overflow-block": "overflow-y",
		"word-wrap": "overflow-wrap", "-webkit-box-shadow": "box-shadow",
	}
	for flow, side := range map[string]string{"inline-start": "left", "inline-end": "right", "block-start": "top", "block-end": "bottom"} {
		out["margin-"+flow] = "margin-" + side
		out["padding-"+flow] = "padding-" + side
		for _, k := range []string{"width", "style", "color"} {
			out["border-"+flow+"-"+k] = "border-" + side + "-" + k
		}
	}
	return out
}()

func physical(name string) string {
	if p, ok := logical[name]; ok {
		return p
	}
	return name
}
