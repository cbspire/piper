package compact

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"slices"

	"github.com/cbspire/piper/internal/model"
	"github.com/cbspire/piper/internal/store"
)

// ErrNoRegion is returned for an unknown region.
var ErrNoRegion = errors.New("no such region")

// SideError is a finding or region that the chosen page does not have.
type SideError struct{ What, Only string }

func (e *SideError) Error() string { return e.What + " exists only in the " + e.Only }

// ShotQuery selects a part of a stored screenshot: the finding, the region or
// the rectangle that is set, or else the first finding.
type ShotQuery struct {
	Image   string      `json:"image,omitempty" jsonschema:"reference, target (default), diff or heatmap; the last two are in reference coordinates"`
	Finding string      `json:"finding,omitempty" jsonschema:"crop to this finding"`
	Region  string      `json:"region,omitempty" jsonschema:"crop to this region, such as r1"`
	Rect    *model.Rect `json:"rect,omitempty" jsonschema:"crop to this rectangle, in CSS pixels of the document"`
	Full    bool        `json:"full,omitempty" jsonschema:"the whole page, scaled down"`
	Padding *float64    `json:"padding,omitempty" jsonschema:"CSS pixels around the crop, default 40"`
	MaxSize int         `json:"maxSize,omitempty" jsonschema:"longest side of the image returned, default 1000, at most 2000"`
}

// Shot says what a picture shows.
type Shot struct {
	Image string     `json:"image"`
	Rect  model.Rect `json:"rect" jsonschema:"what the image shows, in CSS pixels of the document"`
	Scale float64    `json:"scale" jsonschema:"image pixels for each CSS pixel"`
}

// Sides are the images that can be asked for.
var Sides = []string{"reference", "target", "diff", "heatmap"}

// Screenshot cuts a stored screenshot and scales it down.
func Screenshot(ctx context.Context, s *store.Store, id string, q ShotQuery) (*image.NRGBA, Shot, error) {
	if q.Image == "" {
		q.Image = "target"
	}
	if !slices.Contains(Sides, q.Image) {
		return nil, Shot{}, errors.New("image must be reference, target, diff or heatmap")
	}
	rep, err := s.Report(ctx, id)
	if err != nil {
		return nil, Shot{}, err
	}
	img, err := s.Image(ctx, id, q.Image+".png")
	if errors.Is(err, store.ErrNotFound) {
		return nil, Shot{}, fmt.Errorf("the %s image was not kept", q.Image)
	}
	if err != nil {
		return nil, Shot{}, err
	}
	dpr := rep.Options.Viewport.DPR
	if dpr <= 0 {
		dpr = 1
	}
	size := img.Bounds()
	rect, err := cropRect(rep, q, model.Rect{W: float64(size.Dx()) / dpr, H: float64(size.Dy()) / dpr})
	if err != nil {
		return nil, Shot{}, err
	}
	area := image.Rect(int(math.Floor(rect.X*dpr)), int(math.Floor(rect.Y*dpr)), int(math.Ceil((rect.X+rect.W)*dpr)), int(math.Ceil((rect.Y+rect.H)*dpr))).
		Add(size.Min).Intersect(size)
	if area.Empty() {
		return nil, Shot{}, errors.New("the area is outside the page")
	}
	limit := 1000
	if q.MaxSize > 0 {
		limit = min(q.MaxSize, 2000)
	}
	small := shrink(img, area, limit)
	return small, Shot{Image: q.Image, Scale: dpr * float64(small.Bounds().Dx()) / float64(area.Dx()), Rect: model.Rect{
		X: float64(area.Min.X) / dpr, Y: float64(area.Min.Y) / dpr, W: float64(area.Dx()) / dpr, H: float64(area.Dy()) / dpr}}, nil
}

// cropRect returns the part of the page to show, padding included.
func cropRect(rep *model.Report, in ShotQuery, page model.Rect) (model.Rect, error) {
	padding := 40.0
	if in.Padding != nil {
		padding = min(1000, max(0, *in.Padding))
	}
	pad := func(r model.Rect) model.Rect {
		return model.Rect{X: r.X - padding, Y: r.Y - padding, W: r.W + 2*padding, H: r.H + 2*padding}
	}
	target := in.Image == "target"
	side := func(r model.Region) *model.Rect {
		if target {
			return r.Target
		}
		return r.Reference
	}
	elsewhere := func(what string) error {
		other := "target"
		if target {
			other = "reference"
		}
		return &SideError{what, other}
	}
	switch {
	case in.Full:
		return page, nil
	case in.Rect != nil:
		return pad(*in.Rect), nil
	case in.Region != "":
		for _, r := range rep.Regions {
			if r.ID == in.Region {
				if s := side(r); s != nil {
					return pad(*s), nil
				}
				return page, elsewhere(in.Region)
			}
		}
		return page, ErrNoRegion
	}
	var f *model.Finding
	if in.Finding != "" {
		var err error
		if f, err = Find(rep, in.Finding); err != nil {
			return page, err
		}
	} else if len(rep.Findings) > 0 {
		f = &rep.Findings[0]
	} else {
		return page, nil
	}
	// A finding can have regions all over the page: show the largest one.
	var best *model.Region
	for i, r := range rep.Regions {
		if side(r) != nil && slices.Contains(f.Regions, r.ID) && (best == nil || r.ChangedPixels > best.ChangedPixels) {
			best = &rep.Regions[i]
		}
	}
	if best != nil {
		return pad(*side(*best)), nil
	}
	e := f.Reference
	if target {
		e = f.Target
	}
	if e == nil {
		return page, elsewhere(f.ID)
	}
	return pad(e.Rect), nil
}

// shrink crops an image and, when a side is longer than limit, averages
// blocks of pixels so that thin lines survive.
func shrink(img image.Image, area image.Rectangle, limit int) *image.NRGBA {
	src := image.NewNRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
	draw.Draw(src, src.Bounds(), img, area.Min, draw.Src)
	longest := max(area.Dx(), area.Dy())
	if longest <= limit {
		return src
	}
	w, h := max(1, area.Dx()*limit/longest), max(1, area.Dy()*limit/longest)
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*area.Dy()/h, max(y*area.Dy()/h+1, (y+1)*area.Dy()/h)
		for x := range w {
			x0, x1 := x*area.Dx()/w, max(x*area.Dx()/w+1, (x+1)*area.Dx()/w)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[src.PixOffset(x0, sy) : src.PixOffset(x1-1, sy)+4]
				for i, v := range row {
					sum[i%4] += int(v)
				}
			}
			n := (y1 - y0) * (x1 - x0)
			o := dst.PixOffset(x, y)
			for c := range 4 {
				dst.Pix[o+c] = uint8(sum[c] / n)
			}
		}
	}
	return dst
}
