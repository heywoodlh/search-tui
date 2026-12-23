package imgart

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// TestRenderHalfBlocks checks that each cell carries a foreground (top pixel)
// and background (bottom pixel) colour.
func TestRenderHalfBlocks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})         // top left red
	img.Set(1, 0, color.RGBA{G: 255, A: 255})         // top right green
	img.Set(0, 1, color.RGBA{B: 255, A: 255})         // bottom left blue
	img.Set(1, 1, color.RGBA{R: 255, G: 255, A: 255}) // bottom right yellow
	rows := Render(img, 2, 1)
	if len(rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(rows))
	}
	row := rows[0]
	for _, want := range []string{"\x1b[38;2;255;0;0m", "\x1b[48;2;0;0;255m", "\x1b[38;2;0;255;0m", "\x1b[48;2;255;255;0m"} {
		if !strings.Contains(row, want) {
			t.Errorf("row is missing %q: %q", want, row)
		}
	}
	if strings.Count(row, "▀") != 2 {
		t.Errorf("want one half-block per column: %q", row)
	}
	if !strings.HasSuffix(row, "\x1b[0m") {
		t.Error("a row must reset colours so it can be padded or truncated")
	}
}

// TestFitKeepsAspectRatio checks that a wide image is not stretched into the
// available box.
func TestFitKeepsAspectRatio(t *testing.T) {
	wide := image.NewRGBA(image.Rect(0, 0, 400, 100))
	cols, rows := Fit(wide, 40, 20)
	if cols != 40 {
		t.Errorf("cols = %d, want the full width", cols)
	}
	// 40 cells wide, 2 pixels per cell: 400x100 → 100/(2*400) * 40 = 5 rows.
	if rows != 5 {
		t.Errorf("rows = %d, want 5 for a 4:1 image", rows)
	}
	tall := image.NewRGBA(image.Rect(0, 0, 100, 400))
	cols, rows = Fit(tall, 40, 10)
	if rows != 10 {
		t.Errorf("rows = %d, want the full height", rows)
	}
	if cols < 1 || cols > 40 {
		t.Errorf("cols = %d, out of range", cols)
	}
}

// TestDecodeRejectsUnknownFormats keeps a WebP thumbnail from panicking the
// preview.
func TestDecodeRejectsUnknownFormats(t *testing.T) {
	if _, err := Decode([]byte("RIFFxxxxWEBPVP8 ")); err == nil {
		t.Fatal("want an error for an undecodable image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(buf.Bytes()); err != nil {
		t.Fatalf("PNG should decode: %v", err)
	}
}
