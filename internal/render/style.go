package render

import (
	"image"
	"image/color"
	"image/draw"
	"slices"
	"strings"

	"github.com/alam0rt/bomradar/internal/bom"
)

// Scheme is a choice of colours for rain.
type Scheme struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	// stops are evenly spaced along the scale, lightest rain first. None means
	// the Bureau's own colours.
	stops []color.RGBA
}

// Schemes lists the choices, the default first.
var Schemes = []Scheme{
	{Slug: "bureau", Label: "Bureau"},
	{Slug: "nexrad", Label: "NEXRAD (US)", stops: []color.RGBA{
		{4, 233, 231, 255}, {1, 159, 244, 255}, {3, 0, 244, 255},
		{2, 253, 2, 255}, {1, 197, 1, 255}, {0, 142, 0, 255},
		{253, 248, 2, 255}, {229, 188, 0, 255}, {253, 149, 0, 255},
		{253, 0, 0, 255}, {212, 0, 0, 255}, {188, 0, 0, 255},
		{248, 0, 253, 255}, {152, 84, 198, 255}, {253, 253, 253, 255},
	}},
	// These two get steadily lighter, so they can be read without telling
	// hues apart. Their darkest ends are left out: light rain would be lost on
	// a dark map.
	{Slug: "viridis", Label: "Viridis (colour-blind friendly)", stops: []color.RGBA{
		{62, 73, 137, 255}, {49, 104, 142, 255},
		{38, 130, 142, 255}, {31, 158, 137, 255}, {53, 183, 121, 255}, {109, 205, 89, 255},
		{180, 222, 44, 255}, {253, 231, 37, 255},
	}},
	{Slug: "plasma", Label: "Plasma (colour-blind friendly)", stops: []color.RGBA{
		{115, 1, 168, 255}, {156, 23, 158, 255},
		{189, 55, 134, 255}, {216, 87, 107, 255}, {237, 121, 83, 255}, {251, 159, 58, 255},
		{253, 202, 38, 255}, {240, 249, 33, 255},
	}},
}

// FindScheme looks up a scheme by slug. An empty slug is the default.
func FindScheme(slug string) (Scheme, bool) {
	if slug == "" {
		return Schemes[0], true
	}
	i := slices.IndexFunc(Schemes, func(s Scheme) bool { return s.Slug == slug })
	if i < 0 {
		return Scheme{}, false
	}
	return Schemes[i], true
}

// Style is how a map is coloured. The zero value is the Bureau's way.
type Style struct {
	Scheme Scheme
	Dark   bool // a dark map, with light text
}

// Plain reports whether the Bureau's images need no changes.
func (s Style) Plain() bool { return !s.Dark && len(s.Scheme.stops) == 0 }

// Palette returns the colours for one kind of image. Doppler wind always has
// the Bureau's: the ends of its scale are opposite directions, which schemes
// that run from less to more cannot show.
func (s Style) Palette(k bom.Kind) Palette {
	p := bureauPalette(k)
	stops := s.Scheme.stops
	if len(stops) == 0 || k == bom.Doppler {
		return p
	}
	last := len(p.Colours) - 1
	p.Colours = make([]color.RGBA, len(p.Colours))
	for i := range p.Colours {
		// How far along the stops this colour is, in units of 1/last.
		at := i * (len(stops) - 1)
		a, b, part := stops[at/last], stops[min(at/last+1, len(stops)-1)], at%last
		mix := func(a, b uint8) uint8 { return uint8((int(a)*(last-part) + int(b)*part) / last) }
		p.Colours[i] = color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255}
	}
	return p
}

// Apply recolours one of the Bureau's images, given its file name.
func (s Style) Apply(img image.Image, file string) image.Image {
	if s.Plain() {
		return img
	}
	for _, k := range []bom.Kind{bom.Reflectivity, bom.Rainfall, bom.Doppler} {
		if file == k.LegendFile() {
			return s.legend(img, k)
		}
	}
	recolour := s.recolour(file)
	if p, ok := img.(*image.Paletted); ok { // most are, and it is far quicker
		out := *p
		out.Palette = make(color.Palette, len(p.Palette))
		for i, c := range p.Palette {
			out.Palette[i] = recolour(color.NRGBAModel.Convert(c).(color.NRGBA))
		}
		return &out
	}
	out := image.NewNRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	for i := 0; i < len(out.Pix); i += 4 {
		px := out.Pix[i : i+4 : i+4]
		c := recolour(color.NRGBA{px[0], px[1], px[2], px[3]})
		px[0], px[1], px[2], px[3] = c.R, c.G, c.B, c.A
	}
	return out
}

// legend recolours the blocks of a legend. Its captions stay as they are, even
// under a dark map.
func (s Style) legend(img image.Image, k bom.Kind) image.Image {
	if len(s.Scheme.stops) == 0 || k == bom.Doppler {
		return img
	}
	p, b := s.Palette(k), img.Bounds()
	src := image.NewNRGBA(b)
	draw.Draw(src, b, img, b.Min, draw.Src)
	grey := func(c color.NRGBA) bool { return c.R == c.G && c.G == c.B }
	block := func(x, y int) int {
		if c := src.NRGBAAt(x, y); !grey(c) { // the edges of captions are nearly white, as is light rain
			return p.level(c)
		}
		return -1
	}
	out := image.NewNRGBA(b)
	copy(out.Pix, src.Pix)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if l := block(x, y); l >= 0 {
				out.SetNRGBA(x, y, color.NRGBA(p.Colours[l]))
				continue
			}
			// Between blocks is a black line, blurred into them on each side.
			near := max(block(x-1, y), block(x+1, y), block(x-2, y), block(x+2, y))
			if c := src.NRGBAAt(x, y); near >= 0 && !(grey(c) && c.R < 128) {
				if max(c.R, c.G, c.B) < 180 {
					v := min(c.R, c.G, c.B)
					out.SetNRGBA(x, y, color.NRGBA{v, v, v, 255})
				} else {
					out.SetNRGBA(x, y, color.NRGBA(p.Colours[near]))
				}
			}
		}
	}
	return out
}

// recolour returns the change to make to each colour of a map layer or radar
// image.
func (s Style) recolour(file string) func(color.NRGBA) color.NRGBA {
	other := func(c color.NRGBA) color.NRGBA { return c }
	if s.Dark {
		other = darken
	}
	if id, _, isFrame := strings.Cut(file, ".T."); isFrame {
		if p, ok := bom.ParseProduct(id); ok {
			palette := s.Palette(p.Kind)
			return func(c color.NRGBA) color.NRGBA {
				if l := palette.level(c); l >= 0 {
					return color.NRGBA(palette.Colours[l])
				}
				return other(c)
			}
		}
	}
	return other
}

// darken changes a colour of the Bureau's maps to suit a dark one.
func darken(c color.NRGBA) color.NRGBA {
	switch {
	case c.R == c.G && c.G == c.B: // names, railways and captions
		return color.NRGBA{255 - c.R, 255 - c.G, 255 - c.B, c.A}
	case c.R > 150 && c.B > c.R: // sea and lakes
		return color.NRGBA{c.R / 10, c.G / 8, c.B / 6, c.A}
	case c.R > 150 && c.B > 50: // land
		return color.NRGBA{c.R / 5, c.G / 5, c.B / 5, c.A}
	default: // coasts, roads, rivers and other lines
		return c
	}
}
