package remediate

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

var widthRE = regexp.MustCompile(`^\s*(?:(?:only\s+)?screen\s+and\s+)?\((min|max)-width:\s*([\d.]+)px\)\s*$`)

// between returns the media query that holds the widths where a patch helped
// and none where it hurt, or nothing when they are mixed. A breakpoint that the
// pages already have is better than another one.
func (l *loop) between(helped, hurt []int) string {
	span := func(list []int) (low, high int) {
		low, high = 1<<30, 0
		for _, i := range list {
			w := l.log.Pages[i].Viewport.Width
			low, high = min(low, w), max(high, w)
		}
		return low, high
	}
	hl, hh := span(helped)
	bl, bh := span(hurt)
	switch {
	case hh < bl:
		return pick("max", hh, bl-1, 767, l.widths)
	case hl > bh:
		return pick("min", bh+1, hl, 768, l.widths)
	}
	return ""
}

// pick chooses a width from low to high, both included.
func pick(kind string, low, high, usual int, known []string) string {
	var fit []float64
	for _, m := range known {
		if g := widthRE.FindStringSubmatch(m); g != nil && g[1] == kind {
			if v, err := strconv.ParseFloat(g[2], 64); err == nil && v >= float64(low) && v <= float64(high) {
				fit = append(fit, v)
			}
		}
	}
	best := float64(low)
	if kind == "min" {
		best = float64(high)
	}
	switch {
	case len(fit) > 0 && kind == "max":
		best = slices.Min(fit)
	case len(fit) > 0:
		best = slices.Max(fit)
	case usual >= low && usual <= high:
		best = float64(usual)
	}
	return fmt.Sprintf("(%s-width: %gpx)", kind, best)
}
