package engine

import (
	"fmt"
	"image"
	"math"
	"net/url"
	"regexp"
	"strings"

	"github.com/cbspire/piper/internal/imaging"
	"github.com/cbspire/piper/internal/match"
	"github.com/cbspire/piper/internal/model"
)

var (
	consentRE   = regexp.MustCompile(`(?i)cookie|consent|gdpr|ccpa`)
	challengeRE = regexp.MustCompile(`(?i)just a moment|attention required|verify(ing)? (that )?you are (a )?human|checking (if the site connection is secure|your browser)|are you a robot|not a robot|captcha|unusual traffic|access denied|request blocked|enable javascript and cookies to continue|security check`)
)

// pageWarnings are the conditions of one side that make a comparison less
// trustworthy. They are heuristics: they inform and never change a result.
func pageWarnings(side, requested string, p *model.Page, shot image.Image) []string {
	var out []string
	add := func(format string, a ...any) { out = append(out, side+": "+fmt.Sprintf(format, a...)) }

	for _, w := range p.Warnings { // page errors and blocked requests come from the capture
		add("%s", w)
	}
	if want, got := hostOf(requested), hostOf(p.FinalURL); got != "" && want != got {
		add("%s redirected to another host, %s.", want, got)
	}
	if vw := float64(p.Viewport.Width); vw > 0 && p.Width > vw+1 {
		add("the page is %.0f px wide in a viewport of %.0f px, so it scrolls sideways.", p.Width, vw)
	}
	if dpr := p.Viewport.DPR; dpr > 0 && shot != nil {
		if got := float64(shot.Bounds().Dy()) / dpr; got < p.Height-2 {
			add("the screenshot stops at %.0f px of %.0f px; what is below was not compared.", got, p.Height)
		}
	}
	if sel, ok := consentBanner(p); ok {
		add("a consent banner seems to be open. To compare what is behind, hide it: --hide '%s'", strings.ReplaceAll(sel, "'", `'\''`))
	}
	if challenged(p) {
		add("this looks like a bot check or an error page, not the site itself.")
	}
	return out
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// consentBanner looks for a visible overlay that talks about cookies.
func consentBanner(p *model.Page) (string, bool) {
	for i := range p.Nodes {
		n := &p.Nodes[i]
		if n.Kind != model.KindElement || !n.Visible || n.Rect.W*n.Rect.H < 5000 {
			continue
		}
		if !n.Fixed && n.Role != "dialog" && n.Role != "alertdialog" {
			continue
		}
		label := n.Attrs["id"] + " " + n.Attrs["class"] + " " + n.Name
		if consentRE.MatchString(label) || consentRE.MatchString(textBelow(p, i, 2000)) {
			if n.Selector == "" {
				return n.Tag, true
			}
			return n.Selector, true
		}
	}
	return "", false
}

// challenged is true for a nearly empty page with the words of a bot check.
func challenged(p *model.Page) bool {
	if challengeRE.MatchString(p.Title) {
		return true
	}
	text := textBelow(p, 0, 1200)
	return len(text) < 1200 && challengeRE.MatchString(text)
}

func textBelow(p *model.Page, root, limit int) string {
	if root >= len(p.Nodes) {
		return ""
	}
	var b strings.Builder
	stack := []int{root}
	for len(stack) > 0 && b.Len() < limit {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := &p.Nodes[i]
		if n.Kind == model.KindText && n.Visible {
			b.WriteString(n.Text)
			b.WriteByte(' ')
		}
		for c := len(n.Children) - 1; c >= 0; c-- {
			if ch := n.Children[c]; ch > i && ch < len(p.Nodes) { // children always follow: no cycles
				stack = append(stack, ch)
			}
		}
	}
	return b.String()
}

// toDevice converts a CSS rectangle to device pixels, rounded outwards.
func toDevice(r model.Rect, dpr float64) image.Rectangle {
	return image.Rect(
		int(math.Floor(r.X*dpr)), int(math.Floor(r.Y*dpr)),
		int(math.Ceil((r.X+r.W)*dpr)), int(math.Ceil((r.Y+r.H)*dpr)))
}

func toDeviceAll(rs []model.Rect, dpr float64) []image.Rectangle {
	out := make([]image.Rectangle, 0, len(rs))
	for _, r := range rs {
		if d := toDevice(r, dpr); !d.Empty() {
			out = append(out, d)
		}
	}
	return out
}

// toReference moves a target rectangle to reference coordinates. It can come
// out in pieces when the bands split it; what exists only in the target has no
// place in the reference and is dropped.
func toReference(r model.Rect, bands []model.Band) []model.Rect {
	if len(bands) == 0 {
		return []model.Rect{r}
	}
	var out []model.Rect
	for _, b := range bands {
		if b.ReferenceY < 0 || b.TargetY < 0 {
			continue
		}
		top, bottom := math.Max(r.Y, b.TargetY), math.Min(r.Y+r.H, b.TargetY+b.H)
		if bottom <= top {
			continue
		}
		y := top + b.ReferenceY - b.TargetY
		if n := len(out); n > 0 && math.Abs(out[n-1].Y+out[n-1].H-y) < 0.01 {
			out[n-1].H += bottom - top
			continue
		}
		out = append(out, model.Rect{X: r.X, Y: y, W: r.W, H: bottom - top})
	}
	return out
}

// toTarget is the opposite of toReference.
func toTarget(r model.Rect, bands []model.Band) []model.Rect {
	swapped := make([]model.Band, len(bands))
	for i, b := range bands {
		swapped[i] = model.Band{ReferenceY: b.TargetY, TargetY: b.ReferenceY, H: b.H}
	}
	return toReference(r, swapped)
}

// anchorHints help the alignment with the contents that both pages have once,
// wherever they are.
func anchorHints(ref, tgt *model.Page, dpr float64) []imaging.Hint {
	var out []imaging.Hint
	for _, a := range match.Anchors(ref, tgt) {
		out = append(out, imaging.Hint{RefY: round(a.RefY * dpr), TgtY: round(a.TgtY * dpr), H: max(1, round(a.H*dpr))})
	}
	return out
}

// bandHints repeat an earlier alignment, when the DOM of the reference is gone.
func bandHints(bands []model.Band, dpr float64) []imaging.Hint {
	var out []imaging.Hint
	for _, b := range bands {
		if b.ReferenceY >= 0 && b.TargetY >= 0 {
			out = append(out, imaging.Hint{RefY: round(b.ReferenceY * dpr), TgtY: round(b.TargetY * dpr), H: round(b.H * dpr)})
		}
	}
	return out
}
