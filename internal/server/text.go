package server

import (
	"context"
	"fmt"
	"image"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alam0rt/bomradar/internal/bom"
	"github.com/alam0rt/bomradar/internal/render"
)

const (
	defaultCols = 80
	maxStations = 10

	frameDelay = 300 * time.Millisecond // as on the Bureau's page
	lastDelay  = 3 * frameDelay
)

// text writes the radar and nearby weather for a terminal.
func (s *Server) text(w http.ResponseWriter, r *http.Request, p bom.Product, style render.Style, picture bool) {
	query := r.URL.Query()
	cols := defaultCols
	if v := query.Get("w"); v != "" {
		var err error
		if cols, err = strconv.Atoi(v); err != nil || cols < 20 || cols > 300 {
			http.Error(w, "w is the map's width in characters, from 20 to 300.", http.StatusBadRequest)
			return
		}
	}
	if picture && query.Has("loop") {
		http.Error(w, "loop does not work with format=kitty.", http.StatusBadRequest)
		return
	}

	snap, err := s.snapshot(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")

	if picture {
		data, err := snap.picture(style)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		fmt.Fprint(w, snap.header(len(snap.frames)-1, snap.summary(snap.radar)), "\n", render.Kitty(data), "\n", snap.footer())
		return
	}

	palette := style.Palette(p.Kind)
	base := render.Stack(snap.layer("background", style), snap.layer("topography", style), snap.layer("range", style))
	textMap := render.NewTextMap(base, palette, snap.labels(), cols)
	draw := func(radar image.Image) drawing {
		summary := snap.summary(radar)
		if radar == nil {
			radar = image.Transparent
		}
		return drawing{summary, textMap.Render(radar) + palette.Legend() + "\n\n"}
	}
	if !query.Has("loop") || len(snap.frames) == 0 {
		d := draw(snap.radar)
		fmt.Fprint(w, snap.header(len(snap.frames)-1, d.summary), "\n", d.picture, snap.footer())
		return
	}
	done, problem := s.loops.start(clientAddr(r))
	if problem != "" {
		http.Error(w, problem, http.StatusServiceUnavailable)
		return
	}
	defer done()
	s.loop(w, r, snap, draw)
}

// drawing is the part of the screen that depends only on the radar image.
type drawing struct{ summary, picture string }

// loop animates the images, picking up new ones as they are published, until
// the client hangs up or has had maxLoopTime.
func (s *Server) loop(w http.ResponseWriter, r *http.Request, snap *snapshot, draw func(image.Image) drawing) {
	ctx, cancel := context.WithTimeout(r.Context(), maxLoopTime)
	defer cancel()
	defer context.AfterFunc(s.loopsEnded, cancel)()

	out := http.NewResponseController(w)
	drawn := map[string]drawing{} // by file: drawing takes far longer than sending
	fmt.Fprint(w, "\x1b[2J")
	for {
		maps.DeleteFunc(drawn, func(file string, _ drawing) bool {
			return !slices.ContainsFunc(snap.frames, func(f bom.Frame) bool { return f.File == file })
		})
		for i, f := range snap.frames {
			delay := frameDelay
			if i == len(snap.frames)-1 {
				delay = lastDelay
			}
			d, ok := drawn[f.File]
			if !ok {
				if radar, err := s.decode(ctx, f.File); err == nil {
					d, ok = draw(radar), true
					drawn[f.File] = d
				}
			}
			if ok {
				// Redraw in place, clearing what is left of longer lines.
				text := strings.ReplaceAll(snap.header(i, d.summary)+"\n"+d.picture+snap.footer(), "\n", "\x1b[K\n")
				out.SetWriteDeadline(time.Now().Add(30 * time.Second)) // in place of the server's
				if _, err := fmt.Fprint(w, "\x1b[H", text, "\x1b[J"); err != nil || out.Flush() != nil {
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		if all, err := s.bom.Frames(ctx, snap.Site); err == nil && len(all[snap.Suffix]) > 0 {
			snap.frames = all[snap.Suffix]
		}
		if obs, err := s.bom.Observations(ctx, snap.Product); err == nil {
			snap.obs = obs
		}
	}
}

// summary says how much rain an image shows, or nothing if there is no image.
func (s *snapshot) summary(radar image.Image) string {
	if radar == nil {
		return ""
	}
	return render.Summary(radar, render.Style{}.Palette(s.Kind))
}

// header is the title, the time of image i and a summary of it.
func (s *snapshot) header(i int, summary string) string {
	out := "\x1b[1m" + s.Title() + "\x1b[0m\n"
	if i < 0 {
		return out + "\x1b[33mNo images from this radar at the moment. It may be down: see\n" + officialPage(s.Product) + "\x1b[0m\n"
	}
	t := s.frames[i].Time
	out += fmt.Sprintf("%s (%s ago)", t.In(s.Location()).Format("15:04 MST Mon 2 Jan 2006"), age(time.Since(t)))
	if len(s.frames) > 1 {
		out += fmt.Sprintf("  image %d of %d", i+1, len(s.frames))
	}
	out += "\n"
	if summary != "" {
		out += summary + "\n"
	}
	if bom.Stale(s.frames, time.Now()) {
		out += "\x1b[33mNo new images lately. The radar may be down: see\n" + officialPage(s.Product) + "\x1b[0m\n"
	}
	return out
}

func age(d time.Duration) string {
	switch {
	case d < 2*time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}

// labels names stations on the map, with their temperatures.
func (s *snapshot) labels() []render.Label {
	var out []render.Label
	seen := map[string]bool{}
	for _, o := range s.obs {
		// Shorten "Melbourne (Olympic Park)" and "Essendon Airport".
		name, _, _ := strings.Cut(o.Name, " (")
		name, _, _ = strings.Cut(name, " - ")
		name = strings.TrimSuffix(strings.TrimSuffix(name, " Airport"), " Racecourse")
		// Portable stations are named after the equipment, not the place.
		portable := strings.Contains(strings.ToLower(name), "portable")
		if o.Temp == nil || portable || seen[name] {
			continue
		}
		seen[name] = true
		label := render.Label{X: o.X, Y: o.Y, Text: fmt.Sprintf("%s %.0f°", name, *o.Temp)}
		if name == s.Name { // the city itself goes first, so it is sure to fit
			out = slices.Insert(out, 0, label)
		} else {
			out = append(out, label)
		}
	}
	return out
}

// footer is the weather at the stations nearest the radar, and the source.
func (s *snapshot) footer() string {
	var out strings.Builder
	if len(s.obs) == 0 {
		out.WriteString("No weather observations available.\n")
	} else {
		fmt.Fprintf(&out, "\x1b[1m%-26s %6s %6s %5s  %-15s %8s  %5s\x1b[0m\n",
			"Nearest stations", "Temp", "Feels", "Hum.", "Wind km/h", "Rain mm*", "Time")
	}
	for _, o := range s.obs[:min(maxStations, len(s.obs))] {
		wind := "-"
		if o.Wind != nil && *o.Wind == 0 {
			wind = "calm"
		} else if o.Wind != nil {
			wind = strings.TrimSpace(o.WindDir + " " + measure("%.0f", o.Wind))
			if o.Gust != nil {
				wind += fmt.Sprintf(" gust %.0f", *o.Gust)
			}
		}
		fmt.Fprintf(&out, "%s %6s %6s %5s  %-15s %8s  %5s\n", pad(o.Name, 26),
			measure("%.1f°", o.Temp), measure("%.1f°", o.Apparent), measure("%.0f%%", o.Humidity),
			wind, measure("%.1f", o.Rain), o.Time.In(s.Location()).Format("15:04"))
	}
	if len(s.obs) > 0 {
		out.WriteString("* since 9 am\n")
	}
	out.WriteString("\nData: Bureau of Meteorology, http://www.bom.gov.au  More: /help\n")
	return out.String()
}

func measure(format string, v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf(format, *v)
}

func pad(s string, width int) string {
	if n := utf8.RuneCountInString(s); n > width {
		s = string([]rune(s)[:width-1]) + "…"
	} else {
		s += strings.Repeat(" ", width-n)
	}
	return s
}

func (s *Server) help(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	host := r.Host
	if r.Header.Get("X-Forwarded-Proto") == "https" {
		host = "https://" + host // curl does not follow a redirect to it
	}
	fmt.Fprintf(w, `BoM radar, enhanced

  curl %[1]s                       the home radar (%[2]s)
  curl %[1]s/sydney                another radar, by name
  curl %[1]s/sydney/256            another view of it
  curl %[1]s/IDR713                the same, by the Bureau's product ID
  curl -N '%[1]s/?loop'            animated, for up to an hour; Ctrl-C to stop
  curl '%[1]s/?w=120'              wider map, in characters
  curl '%[1]s/?palette=viridis&dark'  other colours, on a dark map
  curl '%[1]s/?format=kitty'       a real picture (kitty, Ghostty, WezTerm)
  curl '%[1]s/?format=png' -o radar.png
  curl '%[1]s/?format=json'        everything, for scripts

Views:
`, host, s.home.Name)
	for _, v := range bom.Views {
		fmt.Fprintf(w, "  %-10s %s\n", v.Slug, v.Label)
	}
	fmt.Fprint(w, "\nPalettes:\n")
	for _, s := range render.Schemes {
		fmt.Fprintf(w, "  %-10s %s\n", s.Slug, s.Label)
	}
	fmt.Fprint(w, "\nRadars:\n")
	state := ""
	for _, site := range bom.Sites {
		if site.State != state {
			state = site.State
			fmt.Fprintf(w, "  %s\n", state)
		}
		fmt.Fprintf(w, "    %-16s %s\n", site.Slug(), site.FullName)
	}
}
