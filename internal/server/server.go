// Package server is the HTTP side: a web page for browsers, and the same
// radar as coloured text for curl.
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alam0rt/bomradar/internal/bom"
	"github.com/alam0rt/bomradar/internal/render"
)

//go:embed static
var staticFiles embed.FS

// page is index.html, with each of the files it names given an address that
// changes with what is in the file. Browsers fetch the new ones as soon as a new
// version is running, rather than keep the old ones for as long as Cloudflare
// tells them to, which is hours.
var page = func() []byte {
	html, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		panic(err)
	}
	return regexp.MustCompile(`"/static/[^"?]+"`).ReplaceAllFunc(html, func(quoted []byte) []byte {
		name := string(quoted[len(`"/static/`) : len(quoted)-1])
		file, err := staticFiles.ReadFile("static/" + name)
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(file)
		return fmt.Appendf(nil, `"/static/%s?v=%x"`, name, sum[:8])
	})
}()

// Server handles all requests.
type Server struct {
	bom  *bom.Client
	home bom.Product
	mux  *http.ServeMux

	tiles  string // address of the street map's tiles, or ""
	wmts   string // address of the Bureau's map tiles, or ""
	policy string // Content-Security-Policy

	loops      loopLimit
	loopsEnded context.Context
	recoloured pngCache

	// EndLoops ends all animations, which would otherwise hold up shutdown.
	EndLoops context.CancelFunc
}

// DefaultTiles is OpenStreetMap's own tile server. Browsers fetch from it
// directly, as its usage policy prefers:
// https://operations.osmfoundation.org/policies/tiles/
const DefaultTiles = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"

// New returns a handler that shows home at the root URL. The street map uses
// tiles, an address like DefaultTiles, or is not offered if that is empty. The
// national layers go on it, and use wmts, an address like bom.DefaultWMTS, in
// the same way.
func New(client *bom.Client, home bom.Product, tiles, wmts string) (*Server, error) {
	s := &Server{
		bom: client, home: home, mux: http.NewServeMux(),
		tiles: tiles, wmts: wmts, policy: "default-src 'self'",
	}
	s.loopsEnded, s.EndLoops = context.WithCancel(context.Background())
	if tiles != "" {
		origin, err := tileOrigin(tiles)
		if err != nil {
			return nil, err
		}
		// Leaflet swaps tiles it no longer needs for an empty data: image.
		s.policy += "; img-src 'self' data: " + origin
	}
	if wmts != "" {
		if tiles == "" {
			return nil, errors.New("the national layers need the street map")
		}
		origin, err := originOf(wmts)
		if err != nil {
			return nil, err
		}
		s.policy += " " + origin
	}
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	files := http.StripPrefix("/static/", http.FileServerFS(static))
	s.mux.HandleFunc("GET /static/{file}", func(w http.ResponseWriter, r *http.Request) {
		// Leaflet has its version in its name, and the others in their address.
		if strings.HasPrefix(r.PathValue("file"), "leaflet-") || r.URL.Query().Has("v") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
	s.mux.HandleFunc("GET /bom/{file}", s.image)
	s.mux.HandleFunc("GET /api/layers", s.apiLayers)
	s.mux.HandleFunc("GET /api/map", s.apiMap)
	s.mux.HandleFunc("GET /api/palettes", s.apiPalettes)
	s.mux.HandleFunc("GET /api/radars", s.apiRadars)
	s.mux.HandleFunc("GET /api/{radar}", s.apiRadar)
	s.mux.HandleFunc("GET /help", s.help)
	s.mux.HandleFunc("GET /products/{page}", s.oldAddress)
	s.mux.HandleFunc("GET /{$}", s.radar)
	s.mux.HandleFunc("GET /{radar}", s.radar)
	s.mux.HandleFunc("GET /{radar}/{view}", s.radar)
	return s, nil
}

// tileOrigin returns the scheme and host of a street map's tile address.
func tileOrigin(tiles string) (string, error) {
	for _, part := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(tiles, part) {
			return "", fmt.Errorf("tile address %q has no %s", tiles, part)
		}
	}
	return originOf(tiles)
}

// originOf returns the scheme and host of an address that browsers are to get
// tiles from.
func originOf(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || strings.ContainsAny(u.Host, "{}; ,'\"") {
		return "", fmt.Errorf("tile address %q should start with https:// and a plain host name", address)
	}
	return u.Scheme + "://" + u.Host, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", s.policy)
	w.Header().Set("Cache-Control", "no-cache")
	s.mux.ServeHTTP(w, r)
}

// product works out which radar a URL means: /, /IDR023, /melbourne or
// /melbourne/256.
func (s *Server) product(r *http.Request) (bom.Product, bool) {
	name, view := r.PathValue("radar"), r.PathValue("view")
	if name == "" {
		return s.home, true
	}
	if p, ok := bom.ParseProduct(name); ok && view == "" {
		return p, true
	}
	site, ok := bom.FindSite(name)
	if !ok {
		return bom.Product{}, false
	}
	if view == "" {
		view = bom.DefaultView
	}
	return site.View(view)
}

func (s *Server) radar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "Accept")
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "text"
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			format = "html"
		}
	}
	p, ok := s.product(r)
	if !ok {
		http.Error(w, "No such radar or view. See /help for the list.", http.StatusNotFound)
		return
	}
	style, err := styleOf(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch format {
	case "html":
		if r.URL.Path != "/"+p.ProductID() {
			http.Redirect(w, r, "/"+p.ProductID(), http.StatusFound)
			return
		}
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(page))
	case "text", "kitty":
		s.text(w, r, p, style, format == "kitty")
	case "png":
		s.png(w, r, p, style)
	case "json":
		s.writeRadar(w, r, p)
	default:
		http.Error(w, "Unknown format. Use html, text, kitty, png or json.", http.StatusBadRequest)
	}
}

// styleOf reads the colours asked for in a URL: ?palette=viridis&dark.
func styleOf(query url.Values) (render.Style, error) {
	scheme, ok := render.FindScheme(query.Get("palette"))
	if !ok {
		var slugs []string
		for _, s := range render.Schemes {
			slugs = append(slugs, s.Slug)
		}
		return render.Style{}, errors.New("Unknown palette. Use one of: " + strings.Join(slugs, ", ") + ".")
	}
	return render.Style{Scheme: scheme, Dark: query.Has("dark")}, nil
}

// oldAddress makes links to the Bureau's pages work with just the host
// changed: /products/IDR023.loop.shtml.
func (s *Server) oldAddress(w http.ResponseWriter, r *http.Request) {
	id, _, _ := strings.Cut(r.PathValue("page"), ".")
	p, ok := bom.ParseProduct(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/"+p.ProductID(), http.StatusFound)
}

// image serves one of the Bureau's images, as it is or in other colours.
func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	style, err := styleOf(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	file := r.PathValue("file")
	data, err := s.bom.Image(r.Context(), file)
	if err == nil && !style.Plain() {
		key := fmt.Sprintf("%s %s %t", file, style.Scheme.Slug, style.Dark)
		data, err = s.recoloured.get(key, data, func() ([]byte, error) {
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			return render.PNG(style.Apply(img, file))
		})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(data)
}

func (s *Server) png(w http.ResponseWriter, r *http.Request, p bom.Product, style render.Style) {
	snap, err := s.snapshot(r.Context(), p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := snap.picture(style)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(data)
}

// fail reports an error, which is nearly always the Bureau's server being
// unreachable.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case r.Context().Err() != nil: // the client has gone
	case errors.Is(err, bom.ErrNotFound):
		http.Error(w, "Not found.", http.StatusNotFound)
	default:
		log.Printf("%s: %v", r.URL.Path, err)
		http.Error(w, "Could not get data from the Bureau of Meteorology: "+err.Error(), http.StatusBadGateway)
	}
}

// snapshot is everything needed to draw the latest image for a product.
type snapshot struct {
	bom.Product
	frames []bom.Frame
	layers map[string]image.Image // all the same size; blank if missing
	legend image.Image            // nil if missing
	radar  image.Image            // latest image; nil if there are none
	obs    []bom.Observation
}

// snapshot fetches a product's images and weather. Only the radar itself has to
// be there: it is still worth showing without some of the map, the legend or
// the weather, so those are logged if missing.
func (s *Server) snapshot(ctx context.Context, p bom.Product) (*snapshot, error) {
	all, err := s.bom.Frames(ctx, p.Site)
	if err != nil {
		return nil, err
	}
	snap := &snapshot{Product: p, frames: all[p.Suffix], layers: map[string]image.Image{}}
	var (
		wg sync.WaitGroup
		mu sync.Mutex // for snap.layers
	)
	missing := func(err error) {
		if ctx.Err() == nil {
			log.Printf("%s: %v", p.ProductID(), err)
		}
	}
	for _, name := range []string{"background", "topography", "range", "locations"} {
		wg.Go(func() {
			img, err := s.decode(ctx, p.LayerFile(name))
			if err != nil {
				missing(err)
				img = blankLayer(name)
			}
			mu.Lock()
			defer mu.Unlock()
			snap.layers[name] = img
		})
	}
	wg.Go(func() {
		var err error
		if snap.legend, err = s.decode(ctx, p.Kind.LegendFile()); err != nil {
			missing(err)
		}
	})
	wg.Go(func() {
		var err error
		if snap.obs, err = s.bom.Observations(ctx, p); err != nil {
			missing(err)
		}
	})
	if n := len(snap.frames); n > 0 {
		snap.radar, err = s.decode(ctx, snap.frames[n-1].File)
	}
	wg.Wait()
	return snap, err
}

// blankLayer stands in for a map layer that is missing: plain land for the
// background, which the others go on top of, and otherwise nothing at all.
func blankLayer(name string) image.Image {
	colour := color.RGBA{}
	if name == "background" {
		colour = color.RGBA{231, 220, 189, 255} // the Bureau's
	}
	return image.NewPaletted(image.Rect(0, 0, bom.ImageSize, bom.ImageSize), color.Palette{colour})
}

func (s *Server) decode(ctx context.Context, file string) (image.Image, error) {
	data, err := s.bom.Image(ctx, file)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(data))
}

// picture draws the page's default view of the latest image.
func (s *snapshot) picture(style render.Style) ([]byte, error) {
	var layers []image.Image
	if s.legend != nil {
		layers = append(layers, style.Apply(s.legend, s.Kind.LegendFile()))
	}
	layers = append(layers, s.layer("background", style), s.layer("topography", style))
	if s.radar != nil {
		layers = append(layers, style.Apply(s.radar, s.frames[len(s.frames)-1].File))
	}
	return render.PNG(render.Stack(append(layers, s.layer("range", style), s.layer("locations", style))...))
}

func (s *snapshot) layer(name string, style render.Style) image.Image {
	return style.Apply(s.layers[name], s.LayerFile(name))
}

type radarJSON struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Radar    string            `json:"radar"`
	State    string            `json:"state"`
	Lat      float64           `json:"lat"`
	Lon      float64           `json:"lon"`
	Timezone string            `json:"timezone"`
	RangeKm  int               `json:"range_km"`
	Stale    bool              `json:"stale"` // images have stopped arriving
	Frames   []frameJSON       `json:"frames"`
	Layers   map[string]string `json:"layers"`
	Legend   string            `json:"legend"`
	// Colours are those of each level in its images, lowest first, by palette.
	Colours  map[string][][3]uint8 `json:"colours"`
	Views    []viewJSON            `json:"views"`
	Nearby   []nearbyJSON          `json:"nearby"`
	Obs      []bom.Observation     `json:"observations"`
	ObsError string                `json:"observations_error,omitempty"`
	Official string                `json:"official_page"`
}

type frameJSON struct {
	URL  string    `json:"url"`
	Time time.Time `json:"time"`
}

type viewJSON struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Rainfall  bool   `json:"rainfall"`
	Available bool   `json:"available"`
}

type nearbyJSON struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Direction string  `json:"direction"`
	Km        float64 `json:"distance_km"`
}

func (s *Server) apiRadar(w http.ResponseWriter, r *http.Request) {
	p, ok := s.product(r)
	if !ok {
		http.Error(w, "No such radar.", http.StatusNotFound)
		return
	}
	s.writeRadar(w, r, p)
}

func (s *Server) writeRadar(w http.ResponseWriter, r *http.Request, p bom.Product) {
	all, err := s.bom.Frames(r.Context(), p.Site)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	frames := all[p.Suffix]
	out := radarJSON{
		ID: p.ProductID(), Title: p.Title(), Radar: p.FullName, State: p.State,
		Lat: p.Lat, Lon: p.Lon, Timezone: p.Location().String(), RangeKm: p.RangeKm,
		Stale:    bom.Stale(frames, time.Now()),
		Frames:   []frameJSON{},
		Layers:   map[string]string{},
		Legend:   "/bom/" + p.Kind.LegendFile(),
		Colours:  map[string][][3]uint8{},
		Nearby:   []nearbyJSON{},
		Obs:      []bom.Observation{},
		Official: officialPage(p),
	}
	for _, f := range frames {
		out.Frames = append(out.Frames, frameJSON{"/bom/" + f.File, f.Time})
	}
	for _, l := range bom.LayerNames {
		out.Layers[l] = "/bom/" + p.LayerFile(l)
	}
	for _, scheme := range render.Schemes {
		for _, c := range (render.Style{Scheme: scheme}).Palette(p.Kind).Colours {
			out.Colours[scheme.Slug] = append(out.Colours[scheme.Slug], [3]uint8{c.R, c.G, c.B})
		}
	}
	for _, v := range bom.Views {
		id := bom.Product{Site: p.Site, View: v}.ProductID()
		out.Views = append(out.Views, viewJSON{id, v.Label, v.Kind == bom.Rainfall, len(all[v.Suffix]) > 0})
	}
	for _, n := range p.Nearby() {
		// Stay on the same scale when moving to a neighbour.
		id := bom.Product{Site: n.Site, View: p.View}.ProductID()
		out.Nearby = append(out.Nearby, nearbyJSON{id, n.Name, n.Direction, n.Km})
	}
	obs, err := s.bom.Observations(r.Context(), p)
	if err != nil {
		log.Printf("%s: %v", p.ProductID(), err)
		out.ObsError = err.Error()
	}
	out.Obs = append(out.Obs, obs...)
	writeJSON(w, out)
}

// apiMap tells the page where to get its street map.
func (s *Server) apiMap(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{"tiles": s.tiles})
}

type layersJSON struct {
	// Grids are the tiles' positions at each zoom level, from 0, by name.
	Grids  map[bom.TileMatrixSetID][]bom.TileMatrix `json:"grids"`
	Layers []layerJSON                              `json:"layers"`
}

type layerJSON struct {
	ID       bom.LayerID         `json:"id"`
	Name     string              `json:"name"`
	Category string              `json:"category"`
	Unit     string              `json:"unit"`
	Grid     bom.TileMatrixSetID `json:"grid"`
	Forecast bool                `json:"forecast"`
	// URL is that of one tile. For the others, change TILEMATRIX (the zoom
	// level), TILEROW, TILECOL and time.
	URL   string           `json:"url"`
	Times []time.Time      `json:"times"` // oldest first
	Key   []bom.ColourBand `json:"key"`   // lowest first; none for directions
}

// apiLayers tells the page where to get the national layers. The tiles do not
// come through here: the Bureau turns programs away, and does not mind
// browsers.
func (s *Server) apiLayers(w http.ResponseWriter, r *http.Request) {
	out := layersJSON{map[bom.TileMatrixSetID][]bom.TileMatrix{}, []layerJSON{}}
	if s.wmts != "" {
		for _, l := range bom.WMTSLayers() {
			out.Grids[l.TileMatrixSet] = bom.TileMatrices(l.TileMatrixSet)
			times := l.Times(time.Now())
			out.Layers = append(out.Layers, layerJSON{
				ID: l.ID, Name: l.Name, Category: l.Category, Unit: l.Unit, Grid: l.TileMatrixSet,
				Forecast: l.TimeMode == bom.TimeModeForecast, Times: times, Key: append([]bom.ColourBand{}, l.Key...),
				URL: bom.BuildWMTSURL(s.wmts, bom.WMTSTileRequest{
					Layer: l.ID, TileMatrixSet: l.TileMatrixSet, Time: times[0],
				}).String(),
			})
		}
	}
	writeJSON(w, out)
}

func (s *Server) apiRadars(w http.ResponseWriter, r *http.Request) {
	type site struct {
		ID    string  `json:"id"`
		Slug  string  `json:"slug"`
		Name  string  `json:"name"`
		State string  `json:"state"`
		Lat   float64 `json:"lat"`
		Lon   float64 `json:"lon"`
		// Backup radars only work while the main one nearby does not.
		Backup bool `json:"backup"`
	}
	var out []site
	for _, b := range bom.Sites {
		out = append(out, site{b.ID, b.Slug(), b.FullName, b.State, b.Lat, b.Lon, b.Backup})
	}
	slices.SortStableFunc(out, func(a, b site) int {
		return strings.Compare(a.State+a.Name, b.State+b.Name)
	})
	writeJSON(w, out)
}

func (s *Server) apiPalettes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, render.Schemes)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

// officialPage is the page this one stands in for, which also says when a
// radar is down for maintenance.
func officialPage(p bom.Product) string {
	return "https://reg.bom.gov.au/products/" + p.ProductID() + ".loop.shtml"
}
