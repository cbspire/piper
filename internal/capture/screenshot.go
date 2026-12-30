package capture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/page"

	"github.com/cbspire/piper/internal/model"
)

// maxTile is the height of one picture in device pixels. Textures stop at
// 16384; smaller tiles need less memory and are decoded in parallel.
const maxTile = 4096

// maxShots limits how often the same part is taken while it keeps changing.
const maxShots = 6

// shotTime is how long the browser may take for one picture, which normally is
// a fraction of a second. Now and then it does not answer at all.
const shotTime = 20 * time.Second

// Screenshot takes the full page again, without a DOM snapshot.
func (s *Session) Screenshot(ctx context.Context) (*image.NRGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()
	return s.shoot(ctx, nil)
}

// ScreenshotLike is Screenshot for a page that differs from what it was with
// another stylesheet of SetCSS only inside some areas, in document CSS pixels.
// It is a picture of the whole page all the same: knowing what to expect saves
// the second look at the rest.
func (s *Session) ScreenshotLike(ctx context.Context, css string, touched []model.Rect) (*image.NRGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()
	if i := slices.IndexFunc(s.states, func(x *sums) bool { return x.css == strings.TrimSpace(css) }); i >= 0 {
		x := s.states[i]
		s.states = append(slices.Delete(s.states, i, i+1), x) // still in use
	}
	s.like = &likeness{css: strings.TrimSpace(css), touched: touched}
	defer func() { s.like = nil }()
	return s.shoot(ctx, nil)
}

// likeness is a state of the page that the next picture can be compared with.
type likeness struct {
	css     string
	touched []model.Rect
}

// sums are the settled pictures of one state of the page, by their place.
type sums struct {
	css  string
	seen map[image.Rectangle][sha256.Size]byte
}

const statesMax = 16 // that are remembered, as hashes

// remember returns the pictures of the present state.
func (s *Session) remember() *sums {
	i := slices.IndexFunc(s.states, func(x *sums) bool { return x.css == s.css })
	if i < 0 {
		s.states = append(s.states, &sums{css: s.css, seen: map[image.Rectangle][sha256.Size]byte{}})
		i = len(s.states) - 1
	}
	x := s.states[i]
	s.states = append(slices.Delete(s.states, i, i+1), x)
	s.states = s.states[max(0, len(s.states)-statesMax):]
	return x
}

// expected are the settled pictures that this place can have: that of the last
// time in the same state, or that of a similar state which is the same here.
func (s *Session) expected(area image.Rectangle) (out [][sha256.Size]byte) {
	for _, x := range s.states {
		sum, ok := x.seen[area]
		if ok && (x.css == s.css || s.like != nil && x.css == s.like.css && !s.like.touches(area, s.viewport.DPR)) {
			out = append(out, sum)
		}
	}
	return out
}

func (l *likeness) touches(area image.Rectangle, dpr float64) bool {
	return slices.ContainsFunc(l.touched, func(r model.Rect) bool {
		return !image.Rect(int(r.X*dpr)-1, int(r.Y*dpr)-1, int(math.Ceil((r.X+r.W)*dpr))+1, int(math.Ceil((r.Y+r.H)*dpr))+1).Intersect(area).Empty()
	})
}

// shoot takes the document from its top, as wide as the viewport. The layout
// viewport does not change, so 100vh keeps its value. The result is known.img
// itself when the page still looks like that.
func (s *Session) shoot(ctx context.Context, known *taken) (*image.NRGBA, error) {
	m, err := s.metrics(ctx)
	if err != nil {
		return nil, err
	}
	if m.scale != 1 {
		s.warn("the page has no mobile viewport meta tag: it is shown reduced")
	}
	if over := m.width - m.view; over >= 1 {
		s.warn("the page is %.0f px wider than the viewport: the overflow is not captured", math.Round(over*m.scale))
	}

	width, height := s.pixelWidth(), s.pixelHeight(m)
	if limit := s.browser.config.MaxPixels / width; height > limit {
		s.warn("the page is %d device pixels high: only the first %d were captured", height, limit)
		height = max(limit, 1)
	}

	// Whatever is where it was in the last picture is not decoded again.
	box := image.Rect(0, 0, width, height)
	if known != nil && known.img.Rect == box {
		out := known.img
		var once sync.Once
		err := s.picture(ctx, m, box, known.seen, func() *image.NRGBA {
			once.Do(func() { out = &image.NRGBA{Pix: slices.Clone(out.Pix), Stride: out.Stride, Rect: box} })
			return out
		})
		return out, err
	}
	out := image.NewNRGBA(box)
	return out, s.picture(ctx, m, box, nil, func() *image.NRGBA { return out })
}

// taken is a picture of the whole page, with the sums of its parts.
type taken struct {
	img  *image.NRGBA
	seen map[image.Rectangle][sha256.Size]byte
}

// ScreenshotRect takes a part of the page, given in document CSS pixels, much
// faster than Screenshot. The bounds of the image are its position in the full
// screenshot, rounded outwards to whole pixels and cut at the edges, so both
// have the same pixels at the same coordinates. Only on a page shown reduced
// can the edge of a fixed layer, which falls between pixels, blend differently.
func (s *Session) ScreenshotRect(ctx context.Context, r model.Rect) (*image.NRGBA, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, done := s.operation(ctx)
	defer done()
	m, err := s.metrics(ctx)
	if err != nil {
		return nil, err
	}
	dpr := s.viewport.DPR
	full := image.Rect(0, 0, s.pixelWidth(), s.pixelHeight(m))
	at := image.Rect(int(math.Floor(r.X*dpr+0.01)), int(math.Floor(r.Y*dpr+0.01)),
		int(math.Ceil((r.X+r.W)*dpr-0.01)), int(math.Ceil((r.Y+r.H)*dpr-0.01))).Intersect(full)
	if at.Empty() {
		return nil, fmt.Errorf("the area %v is outside the page", r)
	}
	out := image.NewNRGBA(at)
	return out, s.picture(ctx, m, at, nil, func() *image.NRGBA { return out })
}

func (s *Session) pixelWidth() int {
	return int(math.Round(float64(s.viewport.Width) * s.viewport.DPR))
}

// pixelHeight is that of the document, or of the viewport when that is taller.
func (s *Session) pixelHeight(m metrics) int {
	dpr := s.viewport.DPR
	return max(int(math.Ceil(m.height*m.scale*dpr-0.01)), int(math.Round(float64(s.viewport.Height)*dpr)))
}

// picture takes the part of the page at b, and writes to dst what is not as in
// known.
func (s *Session) picture(ctx context.Context, m metrics, b image.Rectangle, known map[image.Rectangle][sha256.Size]byte, dst func() *image.NRGBA) (err error) {
	defer s.browser.timings.Start("screenshot")()
	if err := s.everywhere(ctx, "openShutter()"); err != nil {
		return err
	}
	var decoders sync.WaitGroup
	var failed atomic.Pointer[error]
	defer func() {
		cerr := s.everywhere(ctx, "closeShutter()")
		decoders.Wait()
		if p := failed.Load(); err == nil && p != nil {
			err = *p
		}
		if err == nil {
			err = cerr
		}
	}()

	// Tiles start on whole CSS pixels, or their content would shift.
	dpr := s.viewport.DPR
	unit := 1
	for unit < 256 && math.Abs(math.Mod(float64(unit)/dpr+1e-9, 1)) > 1e-6 {
		unit++
	}
	if unit == 256 {
		unit = 1
	}
	step := maxTile / unit * unit
	left := b.Min.X / unit * unit
	perDevice := 1 / (dpr * m.scale)
	for y := b.Min.Y / unit * unit; y < b.Max.Y; y += step {
		if y > b.Min.Y {
			if err := s.everywhere(ctx, "wind()"); err != nil {
				return err
			}
		}
		area := image.Rect(left, y, b.Max.X, min(y+step, b.Max.Y))
		own := area
		if m.scale != 1 {
			// The edges fall between pixels of the document and come out
			// blended: take a margin, which paste cuts.
			area = area.Inset(-4).Intersect(image.Rect(0, 0, s.pixelWidth(), min(s.pixelHeight(m), max(b.Max.Y, area.Max.Y+4))))
		}
		data, err := s.settled(ctx, area, page.CaptureScreenshotParams{
			Format: page.CaptureScreenshotFormatPng, CaptureBeyondViewport: ref(true), OptimizeForSpeed: ref(true),
			Clip: &page.Viewport{
				X: float64(area.Min.X) * perDevice, Y: float64(area.Min.Y) * perDevice,
				Width: float64(area.Dx()) * perDevice, Height: float64(area.Dy()) * perDevice, Scale: m.scale,
			},
		})
		if err != nil {
			return fmt.Errorf("cannot take the screenshot: %w", err)
		}
		if sum, ok := s.remember().seen[area]; ok && known[area] == sum {
			continue
		}
		// Decoding takes about as long as the browser needs for the next tile.
		decoders.Go(func() {
			tile, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				err = fmt.Errorf("cannot read the screenshot: %w", err)
			} else if t := tile.Bounds(); absInt(t.Dx()-area.Dx()) > 1 || absInt(t.Dy()-area.Dy()) > 1 {
				err = fmt.Errorf("the screenshot is %dx%d instead of %dx%d", t.Dx(), t.Dy(), area.Dx(), area.Dy())
			} else {
				paste(dst(), tile, area.Min, own)
			}
			if err != nil {
				failed.Store(&err)
			}
		})
	}
	return nil
}

// settled takes a picture until two in a row are the same. On a busy machine
// the browser answers before it painted every layer, and what is missing shows
// what is below. A picture asked right after another one can lose layers too,
// so the page paints a frame in between. Something that never stops gives the
// last picture. The first one is enough when it is the settled picture that the
// same place had before: those two are the same.
func (s *Session) settled(ctx context.Context, area image.Rectangle, p page.CaptureScreenshotParams) ([]byte, error) {
	var last []byte
	state := s.remember()
	for n := range maxShots {
		if n > 0 {
			done := s.browser.timings.Start("frame between pictures")
			err := s.everywhere(ctx, "wind()")
			done()
			if err != nil {
				return nil, err
			}
		}
		done := s.browser.timings.Start("picture")
		one, cancel := context.WithTimeout(ctx, s.browser.shot)
		r, err := call(one, s, page.CaptureScreenshot, p)
		done()
		late := one.Err() != nil && ctx.Err() == nil
		cancel()
		if err != nil && late && n < maxShots-1 {
			continue // ask again, after a frame
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			sum := sha256.Sum256(r.Data)
			if slices.Contains(s.expected(area), sum) {
				state.seen[area] = sum
				return r.Data, nil
			}
		}
		if bytes.Equal(r.Data, last) {
			state.seen[area] = sha256.Sum256(last)
			return last, nil
		}
		last = r.Data
	}
	delete(state.seen, area)
	return last, nil
}

func absInt(n int) int { return max(n, -n) }

// paste copies what a tile has of the area own to its position. The browser sends opaque pictures, for
// which RGBA and NRGBA have the same bytes.
func paste(dst *image.NRGBA, tile image.Image, at image.Point, own image.Rectangle) {
	if t, ok := tile.(*image.RGBA); ok && t.Opaque() {
		tile = &image.NRGBA{Pix: t.Pix, Stride: t.Stride, Rect: t.Rect}
	}
	b := tile.Bounds()
	r := b.Sub(b.Min).Add(at).Intersect(dst.Rect).Intersect(own)
	src, ok := tile.(*image.NRGBA)
	if !ok {
		draw.Draw(dst, r, tile, b.Min.Add(r.Min.Sub(at)), draw.Src)
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		from := src.PixOffset(b.Min.X+r.Min.X-at.X, b.Min.Y+y-at.Y)
		copy(dst.Pix[dst.PixOffset(r.Min.X, y):][:4*r.Dx()], src.Pix[from:])
	}
}
