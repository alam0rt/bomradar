package render

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strings"
)

// Stack draws layers on top of one another, bottom first. The result is as
// big as the biggest layer.
func Stack(layers ...image.Image) *image.NRGBA {
	var b image.Rectangle
	for _, l := range layers {
		b = b.Union(l.Bounds())
	}
	out := image.NewNRGBA(b)
	for _, l := range layers {
		draw.Draw(out, l.Bounds(), l, l.Bounds().Min, draw.Over)
	}
	return out
}

// PNG encodes an image.
func PNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	return buf.Bytes(), err
}

// Kitty wraps a PNG in the kitty graphics protocol, which terminals such as
// kitty, Ghostty and WezTerm draw as a real picture.
func Kitty(pngData []byte) string {
	const chunk = 4096
	data := base64.StdEncoding.EncodeToString(pngData)
	var out strings.Builder
	for control := "a=T,f=100,q=2,"; len(data) > 0; control = "" {
		n, more := min(chunk, len(data)), 1
		if n == len(data) {
			more = 0
		}
		fmt.Fprintf(&out, "\x1b_G%sm=%d;%s\x1b\\", control, more, data[:n])
		data = data[n:]
	}
	out.WriteByte('\n')
	return out.String()
}
