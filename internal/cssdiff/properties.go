package cssdiff

// Properties is the list of computed longhands the capture must collect.
var Properties = []string{
	// Typography.
	"font-family", "font-size", "font-weight", "font-style", "font-stretch", "font-variant-caps",
	"line-height", "letter-spacing", "word-spacing", "color",
	"text-align", "text-indent", "text-transform", "text-shadow", "text-overflow",
	"text-decoration-line", "text-decoration-color", "text-decoration-style", "text-decoration-thickness",
	"white-space", "word-break", "overflow-wrap", "list-style-type", "list-style-position",
	"-webkit-line-clamp", "-webkit-text-fill-color",

	// Layout.
	"display", "position", "top", "right", "bottom", "left", "float", "clear", "z-index",
	"box-sizing", "width", "height", "min-width", "min-height", "max-width", "max-height", "aspect-ratio",
	"margin-top", "margin-right", "margin-bottom", "margin-left",
	"padding-top", "padding-right", "padding-bottom", "padding-left",
	"row-gap", "column-gap",
	"flex-direction", "flex-wrap", "flex-grow", "flex-shrink", "flex-basis", "order",
	"grid-template-columns", "grid-template-rows", "grid-auto-flow",
	"grid-column-start", "grid-column-end", "grid-row-start", "grid-row-end",
	"align-items", "align-content", "align-self", "justify-content", "justify-items", "justify-self",
	"overflow-x", "overflow-y", "vertical-align", "direction",

	// Appearance.
	"background-color", "background-image", "background-size", "background-position-x", "background-position-y",
	"background-repeat", "background-clip", "background-origin", "background-attachment", "background-blend-mode",
	"border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
	"border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
	"border-top-color", "border-right-color", "border-bottom-color", "border-left-color",
	"border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius",
	"box-shadow", "opacity", "visibility", "mix-blend-mode",
	"outline-width", "outline-style", "outline-color", "outline-offset",
	"object-fit", "object-position", "fill", "stroke", "stroke-width",
	"transform", "translate", "rotate", "scale", "filter", "backdrop-filter", "clip-path", "mask-image",
}
