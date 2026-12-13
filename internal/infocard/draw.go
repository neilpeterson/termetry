package infocard

import (
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Key hashes everything a layout draws, for image caching.
func (l Layout) Key() uint64 {
	h := fnv.New64a()
	fmt.Fprint(h, l.W, l.H)
	for _, o := range l.ops {
		fmt.Fprint(h, o)
	}
	return h.Sum64()
}

// Draw renders the card at W×H pixels, k pixels per logical unit, in palette
// p, centered; the card fills the image and its rounded corners are
// transparent.
func (l Layout) Draw(p Palette, W, H int, k float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	fs := faces{}
	ox := (float64(W) - l.W*k) / 2
	oy := (float64(H) - l.H*k) / 2
	hair := math.Max(1, math.Round(k*0.6))
	// the card: its edge, then its fill
	rrect(img, 0, 0, float64(W), float64(H), 14*k, p.Edge)
	rrect(img, hair, hair, float64(W)-2*hair, float64(H)-2*hair, 14*k-hair, p.Card)
	for _, o := range l.ops {
		switch o.kind {
		case oRect:
			x, y, w, h := ox+o.x*k, oy+o.y*k, o.w*k, o.h*k
			if o.h == 1 && o.r == 0 { // a hairline
				h = hair
			}
			if o.hasEdge {
				rrect(img, x, y, w, h, o.r*k, p.color(o.edge))
				rrect(img, x+hair, y+hair, w-2*hair, h-2*hair, math.Max(0, o.r*k-hair), p.color(o.fill))
			} else {
				rrect(img, x, y, w, h, o.r*k, p.color(o.fill))
			}
		case oText:
			drawText(img, fs, ox+o.x*k, oy+o.y*k, o.s, o.font, o.size*k, o.track, p.color(o.fill))
		}
	}
	return img
}

func drawText(img *image.RGBA, fs faces, x, y float64, s string, f fontID, px, track float64, col color.RGBA) {
	d := font.Drawer{Dst: img, Src: image.NewUniform(col), Face: fs.get(f, px)}
	if track == 0 {
		d.Dot = fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
		d.DrawString(s)
		return
	}
	for _, r := range s {
		d.Dot = fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
		d.DrawString(string(r))
		x += float64(font.MeasureString(d.Face, string(r)))/64 + track*px
	}
}

// rrect fills a rounded rectangle, anti-aliased.
func rrect(img *image.RGBA, x, y, w, h, r float64, col color.RGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	r = math.Min(r, math.Min(w, h)/2)
	// rasterize only the rect's own pixels: a full-image rasterizer per
	// shape is most of the cost
	bx := image.Rect(int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+w)), int(math.Ceil(y+h))).Intersect(img.Bounds())
	if bx.Empty() {
		return
	}
	z := vector.NewRasterizer(bx.Dx(), bx.Dy())
	const k = 0.5523
	X, Y, W, H, R := float32(x-float64(bx.Min.X)), float32(y-float64(bx.Min.Y)), float32(w), float32(h), float32(r)
	z.MoveTo(X+R, Y)
	z.LineTo(X+W-R, Y)
	z.CubeTo(X+W-R+R*k, Y, X+W, Y+R-R*k, X+W, Y+R)
	z.LineTo(X+W, Y+H-R)
	z.CubeTo(X+W, Y+H-R+R*k, X+W-R+R*k, Y+H, X+W-R, Y+H)
	z.LineTo(X+R, Y+H)
	z.CubeTo(X+R-R*k, Y+H, X, Y+H-R+R*k, X, Y+H-R)
	z.LineTo(X, Y+R)
	z.CubeTo(X, Y+R-R*k, X+R-R*k, Y, X+R, Y)
	z.ClosePath()
	z.Draw(img, bx, image.NewUniform(col), image.Point{})
}
