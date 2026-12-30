package engine

import (
	"encoding/binary"
	"image"
	"maps"
	"reflect"
	"runtime"
	"sync"

	"github.com/cbspire/piper/internal/model"
)

// packed is a picture that is kept for later. A page is mostly flat areas and
// rows like the one above, so it takes a fraction of the room, and nothing of it
// is lost.
type packed struct {
	rect  image.Rectangle
	parts [][]byte // of packRows rows each
}

const packRows = 256

// The kinds of tokens. A token is n<<2|kind as a varint, for n pixels.
const (
	packLiteral = iota // the pixels follow
	packRun            // one pixel follows, for all of them
	packAbove          // the same as in the row above
)

func pack(img *image.NRGBA) *packed {
	p := &packed{rect: img.Rect, parts: make([][]byte, (img.Rect.Dy()+packRows-1)/packRows)}
	p.each(func(i, y0, y1 int) {
		w := img.Rect.Dx()
		buf := make([]byte, 0, 1<<16)
		row := func(y int) []byte { return img.Pix[(y-img.Rect.Min.Y)*img.Stride:][:4*w] }
		for y := y0; y < y1; y++ {
			var above []byte
			if y > y0 {
				above = row(y - 1)
			}
			buf = packRow(buf, row(y), above)
		}
		p.parts[i] = append(make([]byte, 0, len(buf)), buf...)
	})
	return p
}

func packRow(buf, row, above []byte) []byte {
	const least = 4 // pixels that are worth a token
	at := func(b []byte, x int) uint32 { return binary.LittleEndian.Uint32(b[4*x:]) }
	w, from := len(row)/4, 0
	literal := func(to int) {
		if to > from {
			buf = binary.AppendUvarint(buf, uint64(to-from)<<2) // a packLiteral
			buf = append(buf, row[4*from:4*to]...)
		}
	}
	for x := 0; x < w; {
		same, run := 0, 1
		if above != nil {
			for x+same < w && at(row, x+same) == at(above, x+same) {
				same++
			}
		}
		if same < w-x {
			for x+run < w && at(row, x+run) == at(row, x) {
				run++
			}
		}
		if max(same, run) < least {
			x++
			continue
		}
		literal(x)
		if same >= run {
			buf = binary.AppendUvarint(buf, uint64(same)<<2|packAbove)
			x += same
		} else {
			buf = binary.AppendUvarint(buf, uint64(run)<<2|packRun)
			buf = append(buf, row[4*x:4*x+4]...)
			x += run
		}
		from = x
	}
	literal(w)
	return buf
}

// image returns a new copy of the picture.
func (p *packed) image() *image.NRGBA {
	img := image.NewNRGBA(p.rect)
	p.each(func(i, y0, y1 int) {
		out, in := img.Pix[(y0-p.rect.Min.Y)*img.Stride:][:(y1-y0)*img.Stride], p.parts[i]
		for x := 0; x < len(out); {
			v, k := binary.Uvarint(in)
			in = in[k:]
			n := int(v>>2) * 4
			switch v & 3 {
			case packLiteral:
				copy(out[x:x+n], in)
				in = in[n:]
			case packRun:
				copy(out[x:], in[:4])
				for done := 4; done < n; done *= 2 {
					copy(out[x+done:x+n], out[x:x+done])
				}
				in = in[4:]
			case packAbove:
				copy(out[x:x+n], out[x-img.Stride:])
			}
			x += n
		}
	})
	return img
}

// each runs f for the parts, several at the same time.
func (p *packed) each(f func(i, y0, y1 int)) {
	var wg sync.WaitGroup
	free := make(chan struct{}, max(1, min(4, runtime.GOMAXPROCS(0))))
	for i := range p.parts {
		free <- struct{}{}
		wg.Go(func() {
			defer func() { <-free }()
			y0 := p.rect.Min.Y + i*packRows
			f(i, y0, min(y0+packRows, p.rect.Max.Y))
		})
	}
	wg.Wait()
}

// Mask marks the changed pixels of a picture, one bit for each.
type Mask struct {
	rect image.Rectangle
	bits []uint64
}

// NewMask keeps the pixels of img that are not black.
func NewMask(img *image.Gray) *Mask {
	if img == nil {
		return nil
	}
	m := &Mask{rect: img.Rect, bits: make([]uint64, (img.Rect.Dx()*img.Rect.Dy()+63)/64)}
	w := img.Rect.Dx()
	for y := range img.Rect.Dy() {
		for x, v := range img.Pix[y*img.Stride:][:w] {
			if v > 0 {
				i := y*w + x
				m.bits[i/64] |= 1 << (i % 64)
			}
		}
	}
	return m
}

// Bounds is the area of the picture.
func (m *Mask) Bounds() image.Rectangle { return m.rect }

// Changed tells whether a pixel inside the bounds is marked.
func (m *Mask) Changed(x, y int) bool {
	i := (y-m.rect.Min.Y)*m.rect.Dx() + x - m.rect.Min.X
	return m.bits[i/64]&(1<<(i%64)) != 0
}

// reuseStyles makes the nodes of a document use the styles of an earlier one where
// they are the same, which they are for nearly all of them. Nobody changes the
// style of a node.
func reuseStyles(p, earlier *model.Page) {
	if p == nil || earlier == nil || p == earlier {
		return
	}
	type pair struct{ is, was uintptr }
	id := func(m map[string]string) uintptr { return reflect.ValueOf(m).Pointer() }
	old, same := byID(earlier), map[pair]bool{}
	for i := range p.Nodes {
		n := &p.Nodes[i]
		o := old[n.BackendID]
		if o == nil || len(o.Style) == 0 || len(n.Style) != len(o.Style) {
			continue
		}
		k := pair{id(n.Style), id(o.Style)}
		eq, ok := same[k]
		if !ok {
			eq = maps.Equal(n.Style, o.Style)
			same[k] = eq
		}
		if eq {
			n.Style = o.Style
		}
	}
}
