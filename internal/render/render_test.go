package render

import (
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alam0rt/bomradar/internal/bom"
)

var (
	yellow = color.RGBA{255, 255, 0, 255} // level 8 of the rain rate scale
	land   = color.RGBA{231, 220, 189, 255}
	escape = regexp.MustCompile("\x1b\\[[0-9;]*m")
)

func canvas(fill color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, bom.ImageSize, bom.ImageSize))
	draw.Draw(img, img.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
	return img
}

func TestTextMap(t *testing.T) {
	radar := canvas(color.Transparent)
	radar.Set(300, 300, yellow) // one pixel must still show

	for _, cols := range []int{20, 80, 111, 300} {
		m := NewTextMap(canvas(land), Style{}.Palette(bom.Reflectivity), []Label{
			{X: 256, Y: 256, Text: "Laverton 17°"},
			{X: 257, Y: 257, Text: "Hidden 18°"}, // no room
			{X: 511, Y: 100, Text: "East 9°"},    // goes to the left
			{X: 900, Y: -50, Text: "Elsewhere 1°"},
		}, cols)
		out := m.Render(radar)
		if n := strings.Count(out, "8;2;255;255;0m"); n != 1 {
			t.Errorf("%d columns: yellow used %d times, want once", cols, n)
		}
		plain := escape.ReplaceAllString(out, "")
		lines := strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
		for _, l := range lines {
			if n := utf8.RuneCountInString(l); n != cols {
				t.Fatalf("line is %d characters, want %d", n, cols)
			}
		}
		if !strings.Contains(plain, "•Laverton 17°") && !strings.Contains(plain, "Laverton 17°•") && cols > 20 {
			t.Errorf("%d columns: no Laverton", cols)
		}
		if !strings.Contains(plain, "East 9°•") {
			t.Errorf("%d columns: no label at the right edge", cols)
		}
		if cols == 80 && strings.Contains(plain, "Hidden") || strings.Contains(plain, "Elsewhere") {
			t.Errorf("%d columns: label that should have been left out", cols)
		}
	}
}

func TestSummary(t *testing.T) {
	p := Style{}.Palette(bom.Reflectivity)
	radar := canvas(color.Transparent)
	radar.Set(10, 3, yellow)        // in the banner
	radar.Set(10, 500, color.Black) // caption
	if got := Summary(radar, p); got != "No rain on the map" {
		t.Errorf("empty: %q", got)
	}
	draw.Draw(radar, image.Rect(0, 100, 512, 151), image.NewUniform(yellow), image.Point{}, draw.Src)
	if got, want := Summary(radar, p), "Rain on 10.3% of the map, strongest moderate (level 8 of 15)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := Summary(radar, Style{}.Palette(bom.Doppler)); got != "" {
		t.Errorf("Doppler: %q", got)
	}
}

func TestPalettes(t *testing.T) {
	if _, ok := FindScheme("mauve"); ok {
		t.Error("found a scheme that does not exist")
	}
	for _, scheme := range Schemes {
		for _, k := range []bom.Kind{bom.Reflectivity, bom.Rainfall, bom.Doppler} {
			p, bureau := Style{Scheme: scheme}.Palette(k), bureauPalette(k)
			if len(p.Colours) != len(bureau.Colours) {
				t.Fatalf("%s: %d colours, want %d", scheme.Slug, len(p.Colours), len(bureau.Colours))
			}
			if same := slices.Equal(p.Colours, bureau.Colours); same != (scheme.Slug == "bureau" || k == bom.Doppler) {
				t.Errorf("%s, kind %d: same as the Bureau's = %v", scheme.Slug, k, same)
			}
			for i, c := range p.Colours {
				if slices.Index(p.Colours, c) != i {
					t.Errorf("%s, kind %d: level %d looks like an earlier one", scheme.Slug, k, i)
				}
			}
		}
	}
}

func TestApply(t *testing.T) {
	viridis, _ := FindScheme("viridis")
	style := Style{Scheme: viridis, Dark: true}
	level8 := style.Palette(bom.Reflectivity).Colours[7]
	white := color.RGBA{255, 255, 255, 255}
	clear := color.RGBA{}
	road := color.RGBA{255, 0, 0, 255} // also level 12 of the rain rate scale
	blur := color.RGBA{248, 248, 248, 255}

	for _, tt := range []struct {
		file       string
		from, want color.RGBA
	}{
		{"IDR023.T.202612142154.png", yellow, level8},
		{"IDR023.T.202612142154.png", color.RGBA{0, 0, 0, 255}, white},
		{"IDR023.T.202612142154.png", clear, clear},
		{"IDR02I.T.202612142154.png", color.RGBA{255, 204, 0, 255}, color.RGBA{255, 204, 0, 255}},
		{"IDR023.locations.png", color.RGBA{0, 0, 0, 255}, white},
		{"IDR023.roads.png", road, road},
		{"IDR.legend.0.png", yellow, level8},
		{"IDR.legend.0.png", blur, blur},
	} {
		pixel := image.Rect(0, 0, 1, 1)
		paletted := image.NewPaletted(pixel, color.Palette{tt.from})
		plain := image.NewNRGBA(pixel)
		plain.Set(0, 0, tt.from)
		for _, img := range []image.Image{paletted, plain} {
			if got := color.RGBAModel.Convert(style.Apply(img, tt.file).At(0, 0)); got != tt.want {
				t.Errorf("%s, %T: %v became %v, want %v", tt.file, img, tt.from, got, tt.want)
			}
			if got := color.RGBAModel.Convert(img.At(0, 0)); got != tt.from {
				t.Errorf("%s, %T: the original changed", tt.file, img)
			}
		}
	}
}

func TestKitty(t *testing.T) {
	want := strings.Repeat("picture!", 2000)
	var data string
	parts := strings.Split(strings.TrimSuffix(Kitty([]byte(want)), "\x1b\\\n"), "\x1b\\")
	for i, part := range parts {
		control, chunk, _ := strings.Cut(strings.TrimPrefix(part, "\x1b_G"), ";")
		wantControl := "m=1"
		if i == 0 {
			wantControl = "a=T,f=100,q=2,m=1"
		} else if i == len(parts)-1 {
			wantControl = "m=0"
		}
		if control != wantControl || len(chunk) > 4096 {
			t.Errorf("chunk %d: control %q, %d bytes", i, control, len(chunk))
		}
		data += chunk
	}
	if got, err := base64.StdEncoding.DecodeString(data); err != nil || string(got) != want {
		t.Errorf("data did not survive: %v", err)
	}
}
