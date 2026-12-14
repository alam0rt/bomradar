// Package render turns radar images into terminal output and flat pictures.
package render

import (
	"fmt"
	"image"
	"image/color"

	"github.com/alam0rt/bomradar/internal/bom"
)

// Palette is the colour scale of one kind of radar image, lowest level first.
type Palette struct {
	Colours   []color.RGBA
	Low, High string // captions for the ends of the scale

	// bureau is what the same levels look like in the Bureau's images.
	bureau []color.RGBA
	// Describe words the highest level on an image. Nil if that is not
	// meaningful.
	Describe func(level int) string
}

// bureauPalette returns the colours used in the Bureau's images and legends.
func bureauPalette(k bom.Kind) Palette {
	p := bureauScale(k)
	p.bureau = p.Colours
	return p
}

func bureauScale(k bom.Kind) Palette {
	switch k {
	case bom.Rainfall:
		return Palette{
			Colours: []color.RGBA{
				{127, 254, 255, 255}, {127, 228, 255, 255}, {127, 203, 255, 255},
				{127, 178, 255, 255}, {127, 153, 255, 255}, {127, 127, 204, 255},
				{127, 255, 153, 255}, {127, 229, 127, 255}, {127, 204, 127, 255},
				{255, 228, 127, 255}, {255, 203, 127, 255}, {255, 178, 127, 255},
				{255, 127, 127, 255}, {229, 127, 127, 255}, {204, 127, 127, 255},
				{255, 64, 64, 255},
			},
			Low: "0.2 mm", High: "250+ mm",
			Describe: func(level int) string {
				// The legend marks amounts at every third colour.
				marks := []string{"0.2–10", "10–25", "25–50", "50–100", "100–250", "over 250"}
				return "highest total " + marks[level/3] + " mm"
			},
		}
	case bom.Doppler:
		return Palette{
			Colours: []color.RGBA{
				{0, 0, 102, 255}, {17, 30, 120, 255}, {32, 57, 138, 255},
				{45, 80, 154, 255}, {59, 107, 172, 255}, {74, 133, 190, 255},
				{89, 160, 208, 255}, {102, 183, 224, 255}, {117, 210, 242, 255},
				{255, 255, 255, 255},
				{255, 234, 0, 255}, {255, 204, 0, 255}, {255, 182, 0, 255},
				{255, 153, 0, 255}, {255, 126, 0, 255}, {255, 102, 0, 255},
				{255, 73, 0, 255}, {255, 51, 0, 255}, {255, 0, 0, 255},
			},
			Low: "90 km/h towards radar", High: "90 km/h away",
		}
	default:
		return Palette{
			Colours: []color.RGBA{
				{245, 245, 255, 255}, {180, 180, 255, 255}, {120, 120, 255, 255},
				{20, 20, 255, 255}, {0, 216, 195, 255}, {0, 150, 144, 255},
				{0, 102, 102, 255}, {255, 255, 0, 255}, {255, 200, 0, 255},
				{255, 150, 0, 255}, {255, 100, 0, 255}, {255, 0, 0, 255},
				{200, 0, 0, 255}, {120, 0, 0, 255}, {40, 0, 0, 255},
			},
			Low: "Light", High: "Heavy",
			Describe: func(level int) string {
				// Whichever of the legend's three captions is nearest.
				word := "light"
				if level >= 9 {
					word = "heavy"
				} else if level >= 5 {
					word = "moderate"
				}
				return fmt.Sprintf("strongest %s (level %d of 15)", word, level+1)
			},
		}
	}
}

// level returns which level a colour in one of the Bureau's images stands for,
// or -1 if it is not an echo: the caption text and copyright banner, or
// transparent.
func (p Palette) level(c color.Color) int {
	r, g, b, a := c.RGBA()
	if a != 0xffff {
		return -1
	}
	// Some products' colours are a shade off their legend's.
	near := func(v uint32, want uint8) bool {
		d := int(v>>8) - int(want)
		return d >= -8 && d <= 8
	}
	for i, want := range p.bureau {
		if near(r, want.R) && near(g, want.G) && near(b, want.B) {
			return i
		}
	}
	return -1
}

// levels returns a function giving the level of each pixel of an image.
func (p Palette) levels(img image.Image) func(x, y int) int {
	paletted, ok := img.(*image.Paletted)
	if !ok {
		return func(x, y int) int { return p.level(img.At(x, y)) }
	}
	// Nearly every image: work out its few colours once, not for every pixel.
	table := make([]int, len(paletted.Palette))
	for i, c := range paletted.Palette {
		table[i] = p.level(c)
	}
	return func(x, y int) int { return table[paletted.ColorIndexAt(x, y)] }
}

// bannerHeight is the copyright banner across the top of radar images.
const bannerHeight = 16

// Summary describes how much rain an image shows.
func Summary(radar image.Image, p Palette) string {
	if p.Describe == nil {
		return ""
	}
	b := radar.Bounds()
	level := p.levels(radar)
	highest, echoes := -1, 0
	for y := b.Min.Y + bannerHeight; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if l := level(x, y); l >= 0 {
				echoes++
				highest = max(highest, l)
			}
		}
	}
	if echoes == 0 {
		return "No rain on the map"
	}
	cover := 100 * float64(echoes) / float64(b.Dx()*(b.Dy()-bannerHeight))
	amount := fmt.Sprintf("%.1f%%", cover)
	if cover < 0.1 {
		amount = "under 0.1%"
	}
	return fmt.Sprintf("Rain on %s of the map, %s", amount, p.Describe(highest))
}
