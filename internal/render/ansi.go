package render

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"unicode/utf8"

	"github.com/alam0rt/bomradar/internal/bom"
)

// Label is text to write on a map at a point, in image coordinates.
type Label struct {
	X, Y float64
	Text string
}

// TextMap draws radar images over a map using coloured half blocks, so each
// character is two pixels, one above the other.
type TextMap struct {
	cols, rows int
	palette    Palette
	base       []color.RGBA // cols wide, 2*rows high
	labels     []rune       // cols wide, rows high; zero where there is none
}

// NewTextMap prepares a map cols characters wide. The base must be opaque.
// Labels are placed in order, leaving out any that do not fit.
func NewTextMap(base image.Image, p Palette, labels []Label, cols int) *TextMap {
	m := &TextMap{cols: cols, palette: p}
	m.rows = max(1, (cols*(bom.ImageSize-bannerHeight)/bom.ImageSize+1)/2)
	m.base = make([]color.RGBA, cols*m.rows*2)
	for i := range m.base {
		var r, g, b, n uint32
		m.eachPixel(i, func(x, y int) {
			cr, cg, cb, _ := base.At(x, y).RGBA()
			r, g, b, n = r+cr>>8, g+cg>>8, b+cb>>8, n+1
		})
		m.base[i] = color.RGBA{uint8(r / n), uint8(g / n), uint8(b / n), 255}
	}
	m.placeLabels(labels)
	return m
}

// eachPixel calls f for each image pixel that cell i of the base covers.
func (m *TextMap) eachPixel(i int, f func(x, y int)) {
	const height = bom.ImageSize - bannerHeight
	cx, cy := i%m.cols, i/m.cols
	x0, x1 := cx*bom.ImageSize/m.cols, (cx+1)*bom.ImageSize/m.cols
	y0, y1 := cy*height/(2*m.rows), (cy+1)*height/(2*m.rows)
	for y := y0; y < max(y1, y0+1); y++ {
		for x := x0; x < max(x1, x0+1); x++ {
			f(x, y+bannerHeight)
		}
	}
}

func (m *TextMap) placeLabels(labels []Label) {
	m.labels = make([]rune, m.cols*m.rows)
	for _, l := range labels {
		col := int(l.X * float64(m.cols) / bom.ImageSize)
		row := int((l.Y - bannerHeight) * float64(m.rows) / (bom.ImageSize - bannerHeight))
		if l.X < 0 || l.Y < bannerHeight || col >= m.cols || row >= m.rows {
			continue
		}
		// Right of the marker if there is room, otherwise left.
		width := utf8.RuneCountInString(l.Text) + 1
		if text := "•" + l.Text; m.free(row, col, width) {
			m.write(row, col, text)
		} else if text := l.Text + "•"; m.free(row, col-width+1, width) {
			m.write(row, col-width+1, text)
		}
	}
}

// free reports whether a label fits with clear space all round it.
func (m *TextMap) free(row, col, width int) bool {
	if col < 0 || col+width > m.cols {
		return false
	}
	for r := max(row-1, 0); r < min(row+2, m.rows); r++ {
		for c := max(col-1, 0); c < min(col+width+1, m.cols); c++ {
			if m.labels[r*m.cols+c] != 0 {
				return false
			}
		}
	}
	return true
}

func (m *TextMap) write(row, col int, text string) {
	for _, r := range text {
		m.labels[row*m.cols+col] = r
		col++
	}
}

// Render draws a radar image on the map.
func (m *TextMap) Render(radar image.Image) string {
	level := m.palette.levels(radar)
	cells := make([]color.RGBA, len(m.base))
	for i := range cells {
		cells[i] = m.cell(level, i)
	}

	var out strings.Builder
	for row := range m.rows {
		var fg, bg color.RGBA // transparent, which no cell is, until set
		for col := range m.cols {
			top, bottom := cells[2*row*m.cols+col], cells[(2*row+1)*m.cols+col]
			char := m.labels[row*m.cols+col]
			wantFg, wantBg := top, bottom
			if char == 0 {
				char = '▀'
			} else {
				wantFg, wantBg = textColours(top, bottom)
			}
			if wantFg != fg {
				fg = wantFg
				fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm", fg.R, fg.G, fg.B)
			}
			if wantBg != bg {
				bg = wantBg
				fmt.Fprintf(&out, "\x1b[48;2;%d;%d;%dm", bg.R, bg.G, bg.B)
			}
			out.WriteRune(char)
		}
		out.WriteString("\x1b[0m\n")
	}
	return out.String()
}

// cell picks a colour for one cell. Any echo in it hides the map, so that
// small showers are not lost, in the echo colour that covers most of it.
func (m *TextMap) cell(level func(x, y int) int, i int) color.RGBA {
	var counts [32]int // more than any palette has; a slice here would be slow
	m.eachPixel(i, func(x, y int) {
		if l := level(x, y); l >= 0 {
			counts[l]++
		}
	})
	best := -1
	for l, n := range counts {
		if n > 0 && (best < 0 || n >= counts[best]) {
			best = l
		}
	}
	if best < 0 {
		return m.base[i]
	}
	return m.palette.Colours[best]
}

// textColours returns readable colours for text on a character whose halves
// are the given colours.
func textColours(top, bottom color.RGBA) (fg, bg color.RGBA) {
	mix := func(a, b uint8) uint8 { return uint8((int(a) + int(b)) / 2) }
	bg = color.RGBA{mix(top.R, bottom.R), mix(top.G, bottom.G), mix(top.B, bottom.B), 255}
	if 299*int(bg.R)+587*int(bg.G)+114*int(bg.B) < 110_000 {
		return color.RGBA{255, 255, 255, 255}, bg
	}
	return color.RGBA{0, 0, 0, 255}, bg
}

// Legend is the colour scale on one line.
func (p Palette) Legend() string {
	var out strings.Builder
	out.WriteString(p.Low + " ")
	for _, c := range p.Colours {
		fmt.Fprintf(&out, "\x1b[48;2;%d;%d;%dm  ", c.R, c.G, c.B)
	}
	out.WriteString("\x1b[0m " + p.High)
	return out.String()
}
