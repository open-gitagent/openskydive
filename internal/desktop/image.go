// Pictures of the screen: shrinking them to the size a model takes, and
// mapping a point read off a shrunk picture back to the screen.

package desktop

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/draw"
	"image/png"
	"math"
)

// maxImageSide is the longest side of a picture the model gets. A larger
// one is shrunk, and points read off it are scaled back.
const maxImageSide = 1568

// scale is how a picture was resized: its pixels per screen pixel, on each
// axis, both 1 when it was not.
type scale struct{ x, y float64 }

// unscaled is the scale of a picture that was not resized.
var unscaled = scale{1, 1}

// toScreen maps a point on the picture back to screen pixels.
func (s scale) toScreen(x, y float64) (int, int) {
	return int(math.Floor(x / s.x)), int(math.Floor(y / s.y))
}

// shrink returns img with its longest side at most side. Each pixel of the
// result is the average of the pixels it covers, so small text stays as
// readable as it can.
func shrink(img image.Image, side int) image.Image {
	b := img.Bounds()
	long := max(b.Dx(), b.Dy())
	if long <= side {
		return img
	}
	f := float64(side) / float64(long)
	w, h := max(1, int(math.Round(float64(b.Dx())*f))), max(1, int(math.Round(float64(b.Dy())*f)))
	src, ok := img.(*image.RGBA)
	if !ok {
		src = image.NewRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				src.Set(x, y, img.At(x, y))
			}
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	sx, sy := float64(b.Dx())/float64(w), float64(b.Dy())/float64(h)
	for y := range h {
		y0 := b.Min.Y + int(float64(y)*sy)
		y1 := min(max(b.Min.Y+int(math.Ceil(float64(y+1)*sy)), y0+1), b.Max.Y)
		for x := range w {
			x0 := b.Min.X + int(float64(x)*sx)
			x1 := min(max(b.Min.X+int(math.Ceil(float64(x+1)*sx)), x0+1), b.Max.X)
			var sum [4]uint32
			n := uint32(0)
			for yy := y0; yy < y1; yy++ {
				row := src.Pix[src.PixOffset(x0, yy):src.PixOffset(x1, yy)]
				for i := 0; i < len(row); i += 4 {
					sum[0], sum[1], sum[2], sum[3] = sum[0]+uint32(row[i]), sum[1]+uint32(row[i+1]), sum[2]+uint32(row[i+2]), sum[3]+uint32(row[i+3])
					n++
				}
			}
			o := out.PixOffset(x, y)
			for c := range 4 {
				out.Pix[o+c] = uint8(sum[c] / n)
			}
		}
	}
	return out
}

// Pad is for a backend whose capture of a rectangle that runs off the
// screen gives only its visible part, read from the screen at x0,y0. It
// returns a picture of the whole rectangle with that part at its place and
// the rest black, so a point read off the picture maps back exactly.
func Pad(vis *image.RGBA, r Rect, x0, y0 int) *image.RGBA {
	if x0 == r.X && y0 == r.Y && vis.Bounds().Dx() == r.W && vis.Bounds().Dy() == r.H {
		return vis
	}
	out := image.NewRGBA(image.Rect(0, 0, r.W, r.H))
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.Draw(out, vis.Bounds().Add(image.Pt(x0-r.X, y0-r.Y)), vis, image.Point{}, draw.Src)
	return out
}

// pngBase64 encodes a picture as an MCP answer carries it.
func pngBase64(img image.Image) (string, error) {
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
