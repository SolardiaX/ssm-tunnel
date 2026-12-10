//go:build !darwin

package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/gfx"
)

// appIcon is the app icon at size points (twice in pixels), from the PNGs inside AppIcon.icns, without AppKit.
func appIcon(size int) (gfx.Bitmap, bool) {
	px := size * 2
	data, err := os.ReadFile(iconPath())
	if err != nil || len(data) < 8 || string(data[:4]) != "icns" {
		return gfx.Bitmap{}, false
	}
	// The icns entries: a 4-byte type, a 4-byte length (header included), the data; the newer ones hold PNGs.
	var best image.Image
	for off := 8; off+8 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[off+4 : off+8]))
		if n < 8 || off+n > len(data) {
			break
		}
		if body := data[off+8 : off+n]; bytes.HasPrefix(body, []byte("\x89PNG")) {
			if img, err := png.Decode(bytes.NewReader(body)); err == nil {
				w := img.Bounds().Dx()
				// The smallest that is at least px wide, else the largest.
				if best == nil || (w >= px && (best.Bounds().Dx() < px || w < best.Bounds().Dx())) || (best.Bounds().Dx() < px && w > best.Bounds().Dx()) {
					best = img
				}
			}
		}
		off += n
	}
	if best == nil {
		return gfx.Bitmap{}, false
	}
	return gfx.Bitmap{Pix: scaleBGRA(best, px), Width: px, Height: px, Stride: px * 4, ID: 0x55dd1c0}, true
}

func iconPath() string { return filepath.Join(resourcesDir(), "AppIcon.icns") }

// scaleBGRA resamples img to px×px premultiplied BGRA, averaging the source pixels under each target pixel.
func scaleBGRA(img image.Image, px int) []byte {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	out := make([]byte, px*px*4)
	for y := 0; y < px; y++ {
		y0, y1 := y*sh/px, max((y+1)*sh/px, y*sh/px+1)
		for x := 0; x < px; x++ {
			x0, x1 := x*sw/px, max((x+1)*sw/px, x*sw/px+1)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA() // premultiplied, 16-bit
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			i := (y*px + x) * 4
			out[i], out[i+1], out[i+2], out[i+3] = byte(bl/n>>8), byte(g/n>>8), byte(r/n>>8), byte(a/n>>8)
		}
	}
	return out
}
