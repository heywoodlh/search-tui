// Package imgart renders an image as coloured half-blocks so a terminal can
// show a real preview of a search result.
package imgart

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif"  // register decoders
	_ "image/jpeg" //
	_ "image/png"  //
	"math"
	"strings"
)

// ErrUnsupported reports an image format the standard library cannot decode
// (WebP and AVIF, for example).
var ErrUnsupported = errors.New("unsupported image format")

// Decode decodes an image, reporting ErrUnsupported when no decoder matches.
func Decode(data []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrUnsupported
	}
	return img, nil
}

// Render draws img as w columns by h rows of half-blocks: the upper half of
// each cell is the foreground colour, the lower half the background. The
// result is one string per row, each self-contained with its own colour
// escapes so the caller can pad or truncate rows safely.
func Render(img image.Image, w, h int) []string {
	if w < 1 || h < 1 {
		return nil
	}
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	rows := make([]string, h)
	for row := 0; row < h; row++ {
		var sb strings.Builder
		sb.Grow(w * 24)
		for col := 0; col < w; col++ {
			top := sample(img, b, col, row*2, w, h*2)
			bottom := sample(img, b, col, row*2+1, w, h*2)
			sb.WriteString("\x1b[38;2;")
			sb.WriteString(itoa(int(top.R)))
			sb.WriteByte(';')
			sb.WriteString(itoa(int(top.G)))
			sb.WriteByte(';')
			sb.WriteString(itoa(int(top.B)))
			sb.WriteString("m\x1b[48;2;")
			sb.WriteString(itoa(int(bottom.R)))
			sb.WriteByte(';')
			sb.WriteString(itoa(int(bottom.G)))
			sb.WriteByte(';')
			sb.WriteString(itoa(int(bottom.B)))
			sb.WriteString("m▀")
		}
		sb.WriteString("\x1b[0m")
		rows[row] = sb.String()
	}
	return rows
}

// sample averages the pixels covered by one output cell. Averaging keeps
// thumbnails legible when they are squeezed into a few columns.
func sample(img image.Image, b image.Rectangle, col, row, cols, rows int) color.RGBA {
	x0 := b.Min.X + col*b.Dx()/cols
	x1 := b.Min.X + (col+1)*b.Dx()/cols
	y0 := b.Min.Y + row*b.Dy()/rows
	y1 := b.Min.Y + (row+1)*b.Dy()/rows
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	var r, g, bl, a, n uint64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			// Composite on black so transparent images stay readable.
			alpha := uint64(ca)
			r += uint64(cr) * alpha / 0xffff
			g += uint64(cg) * alpha / 0xffff
			bl += uint64(cb) * alpha / 0xffff
			a += alpha
			n++
		}
	}
	if n == 0 {
		return color.RGBA{}
	}
	scale := func(v uint64) uint8 { return uint8(min(v/n>>8, 255)) }
	return color.RGBA{R: scale(r), G: scale(g), B: scale(bl), A: 255}
}

// itoa avoids importing strconv in the hot loop.
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [4]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// Fit returns the largest art size (in cells) that fits w columns and h rows
// without distorting the image. A cell holds two pixels vertically, so the
// pixel grid is cols by 2*rows; keeping that in the image's aspect ratio is
// what makes the preview look right.
func Fit(img image.Image, w, h int) (int, int) {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || w < 1 || h < 1 {
		return 0, 0
	}
	cols := w
	rows := int(math.Round(float64(cols) * float64(sh) / (2 * float64(sw))))
	if rows > h {
		rows = h
		cols = int(math.Round(float64(rows) * 2 * float64(sw) / float64(sh)))
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	return cols, rows
}
