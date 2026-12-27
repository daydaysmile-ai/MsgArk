package uiapp

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	_ "image/png"
	"sync"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

//go:embed assets/logo_256.png
var embeddedLogo256PNG []byte

var (
	brandOnce   sync.Once
	brandRGBA   []byte
	brandW      int
	brandH      int
	brandBitmap gfx.Bitmap
)

func initBrandAssets() {
	brandOnce.Do(func() {
		img, _, err := image.Decode(bytes.NewReader(embeddedLogo256PNG))
		if err != nil {
			return
		}
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(nrgba, nrgba.Bounds(), img, b.Min, draw.Src)

		// Straight (non-premultiplied) RGBA for app.WindowIcon
		rgba := make([]byte, w*h*4)
		copy(rgba, nrgba.Pix)

		// Premultiplied BGRA for Viva gfx.Bitmap (ui.Image)
		bgra := make([]byte, w*h*4)
		for i := 0; i < len(rgba); i += 4 {
			r := uint32(rgba[i+0])
			g := uint32(rgba[i+1])
			bl := uint32(rgba[i+2])
			a := uint32(rgba[i+3])
			bgra[i+0] = uint8((bl*a + 127) / 255)
			bgra[i+1] = uint8((g*a + 127) / 255)
			bgra[i+2] = uint8((r*a + 127) / 255)
			bgra[i+3] = uint8(a)
		}

		brandRGBA = rgba
		brandW = w
		brandH = h
		brandBitmap = gfx.Bitmap{
			Pix:     bgra,
			Width:   w,
			Height:  h,
			Stride:  w * 4,
			ID:      1,
			Version: 1,
		}
	})
}

// BuildWindowIcon returns the embedded straight-RGBA app.WindowIcon for the window titlebar and taskbar.
func BuildWindowIcon(_ int) app.WindowIcon {
	initBrandAssets()
	if len(brandRGBA) == 0 {
		return app.WindowIcon{}
	}
	return app.WindowIcon{
		Size: brandW,
		RGBA: brandRGBA,
	}
}

// BrandBitmap returns the embedded premultiplied-BGRA gfx.Bitmap for crisp sidebar rendering via ui.Image.
func BrandBitmap() gfx.Bitmap {
	initBrandAssets()
	return brandBitmap
}
