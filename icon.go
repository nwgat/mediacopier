package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// generateTrayIconPNG creates a 32x32 PNG USB drive icon using only the Go
// standard library. It uses white foreground pixels on a transparent background
// so it works both as a regular icon and as a macOS template icon.
func generateTrayIconPNG() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	fg := color.NRGBA{R: 0x19, G: 0x76, B: 0xD2, A: 0xFF}
	connector := color.NRGBA{R: 0x90, G: 0xCA, B: 0xF9, A: 0xFF}
	hole := color.NRGBA{R: 0x19, G: 0x76, B: 0xD2, A: 0xFF}
	accent := color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}

	fillRect := func(x0, y0, x1, y1 int, c color.NRGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}

	// USB metal connector (top)
	fillRect(10, 3, 22, 11, connector)
	// Two small connector holes
	fillRect(12, 5, 15, 8, hole)
	fillRect(17, 5, 20, 8, hole)

	// Main USB drive body (rounded corners)
	fillRect(7, 11, 25, 28, fg)
	fillRect(8, 28, 24, 29, fg)
	// Clear corners for a subtle rounded look
	transparent := color.NRGBA{}
	img.SetNRGBA(7, 11, transparent)
	img.SetNRGBA(24, 11, transparent)
	img.SetNRGBA(7, 27, transparent)
	img.SetNRGBA(24, 27, transparent)

	// Simple activity indicator bar on the body
	fillRect(11, 18, 21, 21, accent)

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// generateTemplateIconPNG creates a monochrome 32x32 PNG (alpha-only silhouette)
// suitable for macOS menu bar template icons.
func generateTemplateIconPNG() []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	black := color.NRGBA{R: 0, G: 0, B: 0, A: 0xFF}
	clear := color.NRGBA{}

	fillRect := func(x0, y0, x1, y1 int, c color.NRGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
	}

	// Connector
	fillRect(10, 3, 22, 11, black)
	fillRect(12, 5, 15, 8, clear)
	fillRect(17, 5, 20, 8, clear)

	// Body
	fillRect(7, 11, 25, 28, black)
	fillRect(8, 28, 24, 29, black)
	img.SetNRGBA(7, 11, clear)
	img.SetNRGBA(24, 11, clear)
	img.SetNRGBA(7, 27, clear)
	img.SetNRGBA(24, 27, clear)

	// Cutout bar
	fillRect(11, 18, 21, 21, clear)

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
