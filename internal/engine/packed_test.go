package engine

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/cbspire/piper/internal/model"
)

// Nothing of a picture is lost, whatever it holds and wherever it is.
func TestPacked(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, size := range [][2]int{{0, 0}, {1, 1}, {3, 700}, {500, 1}, {257, 513}, {64, 256}} {
		for _, kind := range []string{"flat", "noise", "mixed", "stripes"} {
			img := image.NewNRGBA(image.Rect(5, 9, 5+size[0], 9+size[1]))
			for y := range size[1] {
				for x := range size[0] {
					v := byte(0)
					switch kind {
					case "noise":
						v = byte(r.IntN(256))
					case "mixed":
						if (x/9+y/7)%3 == 0 {
							v = byte(r.IntN(3))
						}
					case "stripes":
						v = byte(y % 2 * x)
					}
					copy(img.Pix[y*img.Stride+4*x:], []byte{v, v / 2, 255 - v, byte(255 - x%2)})
				}
			}
			p := pack(img)
			if got := p.image(); got.Rect != img.Rect || !bytes.Equal(got.Pix, img.Pix) {
				t.Errorf("%v %s is not the same", size, kind)
			}
			n := 0
			for _, part := range p.parts {
				n += len(part)
			}
			if kind == "flat" && len(img.Pix) > 100000 && n > len(img.Pix)/20 {
				t.Errorf("%v: %d bytes for %d", size, n, len(img.Pix))
			}
		}
	}
}

func TestMask(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 77, 9))
	img.Pix[0], img.Pix[78], img.Pix[len(img.Pix)-1] = 255, 1, 255
	m := NewMask(img)
	for y := range 9 {
		for x := range 77 {
			if m.Changed(x, y) != (img.GrayAt(x, y).Y > 0) {
				t.Errorf("%d,%d", x, y)
			}
		}
	}
	if NewMask(nil) != nil || m.Bounds() != img.Rect {
		t.Error("bounds")
	}
}

func TestReuseStyles(t *testing.T) {
	doc := func(second string) *model.Page {
		a, b := map[string]string{"color": "red"}, map[string]string{"color": second}
		return &model.Page{Nodes: []model.Node{{BackendID: 1, Style: a}, {BackendID: 2, Style: b}, {BackendID: 3, Style: b}}}
	}
	was, is := doc("blue"), doc("green")
	reuseStyles(is, was)
	was.Nodes[0].Style["probe"] = "1"
	if is.Nodes[0].Style["probe"] != "1" {
		t.Error("equal styles are held twice")
	}
	if is.Nodes[1].Style["color"] != "green" || is.Nodes[2].Style["color"] != "green" {
		t.Errorf("another style was taken: %v", is.Nodes)
	}
}
