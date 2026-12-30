package capture

import (
	"hash/maphash"
	"image"
	"math"

	"github.com/cbspire/piper/internal/model"
)

const (
	tileSide     = 16 // device pixels
	maxUnstable  = 40
	nearby       = 48  // CSS pixels between areas that belong together
	mostlyMoving = 0.5 // of the page: a shift, not a moving part
)

var tileSeed = maphash.MakeSeed()

// fingerprint is a picture reduced to one hash for each tile: enough to tell
// which areas changed, without keeping the picture.
type fingerprint struct {
	size       image.Point
	cols, rows int
	hash       []uint64
}

func newFingerprint(img *image.NRGBA) *fingerprint {
	size := img.Rect.Size()
	f := &fingerprint{size: size, cols: (size.X + tileSide - 1) / tileSide, rows: (size.Y + tileSide - 1) / tileSide}
	f.hash = make([]uint64, f.cols*f.rows)
	var h maphash.Hash
	h.SetSeed(tileSeed)
	for r := range f.rows {
		for c := range f.cols {
			h.Reset()
			x0, x1 := c*tileSide*4, min((c+1)*tileSide, size.X)*4
			for y := r * tileSide; y < min((r+1)*tileSide, size.Y); y++ {
				h.Write(img.Pix[y*img.Stride+x0 : y*img.Stride+x1])
			}
			f.hash[r*f.cols+c] = h.Sum64()
		}
	}
	return f
}

// mark sets the tiles where two pictures of the same page differ. It returns
// false, without marking anything, when they cannot be compared.
func (f *fingerprint) mark(other *fingerprint, changed []bool) bool {
	if other == nil || f.size != other.size {
		return false
	}
	n := 0
	for i := range f.hash {
		if f.hash[i] != other.hash[i] {
			n++
		}
	}
	if float64(n) > mostlyMoving*float64(len(f.hash)) {
		return false
	}
	for i := range f.hash {
		changed[i] = changed[i] || f.hash[i] != other.hash[i]
	}
	return true
}

// areas groups touching tiles in rectangles, in CSS pixels.
func (f *fingerprint) areas(changed []bool, dpr float64) []model.Rect {
	var boxes []image.Rectangle
	seen := make([]bool, len(changed))
	var queue []int
	for i := range changed {
		if !changed[i] || seen[i] {
			continue
		}
		seen[i] = true
		queue = append(queue[:0], i)
		box := image.Rectangle{}
		for len(queue) > 0 {
			k := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			c, r := k%f.cols, k/f.cols
			box = box.Union(image.Rect(c, r, c+1, r+1))
			for dr := -1; dr <= 1; dr++ {
				for dc := -1; dc <= 1; dc++ {
					nc, nr := c+dc, r+dr
					if nc < 0 || nr < 0 || nc >= f.cols || nr >= f.rows {
						continue
					}
					if n := nr*f.cols + nc; changed[n] && !seen[n] {
						seen[n] = true
						queue = append(queue, n)
					}
				}
			}
		}
		boxes = append(boxes, box)
	}
	boxes = mergeBoxes(boxes, int(math.Ceil(nearby*dpr/tileSide)))
	full := image.Rectangle{Max: f.size}
	out := make([]model.Rect, 0, len(boxes))
	for _, b := range boxes {
		b = image.Rect(b.Min.X*tileSide, b.Min.Y*tileSide, b.Max.X*tileSide, b.Max.Y*tileSide).Intersect(full)
		out = append(out, model.Rect{
			X: float64(b.Min.X) / dpr, Y: float64(b.Min.Y) / dpr, W: float64(b.Dx()) / dpr, H: float64(b.Dy()) / dpr,
		})
	}
	return out
}

// mergeBoxes joins boxes that overlap or are near, unless that takes in much
// more than them, and the closest ones in reading order
// when there are too many.
func mergeBoxes(boxes []image.Rectangle, gap int) []image.Rectangle {
	for merged := true; merged && len(boxes) <= 2000; {
		merged = false
		for i := 0; i < len(boxes); i++ {
			for j := i + 1; j < len(boxes); j++ {
				if joined(boxes[i], boxes[j], gap) {
					boxes[i] = boxes[i].Union(boxes[j])
					boxes = append(boxes[:j], boxes[j+1:]...)
					merged = true
					j--
				}
			}
		}
	}
	for len(boxes) > maxUnstable {
		half := boxes[:0:0]
		for i := 0; i < len(boxes); i += 2 {
			b := boxes[i]
			if i+1 < len(boxes) {
				b = b.Union(boxes[i+1])
			}
			half = append(half, b)
		}
		boxes = half
	}
	return boxes
}

func joined(a, b image.Rectangle, gap int) bool {
	if a.Overlaps(b) {
		return true
	}
	area := func(r image.Rectangle) int { return r.Dx() * r.Dy() }
	return a.Inset(-gap).Overlaps(b) && area(a.Union(b)) <= 4*(area(a)+area(b))
}
