package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alam0rt/bomradar/internal/bom"
	"github.com/alam0rt/bomradar/internal/bom/bomtest"
	"github.com/alam0rt/bomradar/internal/render"
)

// site starts a server for Melbourne, with images at the given times, whose
// data comes from a fake Bureau. Sydney has maps but no images.
func site(t *testing.T, times ...time.Time) *httptest.Server {
	t.Helper()
	srv, _ := serve(t, files(t, times...))
	return srv
}

func serve(t *testing.T, files map[string]string) (*httptest.Server, *Server) {
	t.Helper()
	addr, _ := bomtest.FTP(t, files, 0)
	home, _ := bom.ParseProduct("IDR023")
	s := handler(t, addr, home, DefaultTiles)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return srv, s
}

// files is what the fake Bureau has.
func files(t *testing.T, times ...time.Time) map[string]string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	img.Set(300, 300, color.RGBA{255, 255, 0, 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"/anon/gen/radar/IDR71?.T.*":                      "",
		"/anon/gen/radar_transparencies/IDR.legend.0.png": buf.String(),
		"/anon/gen/fwo/IDV60920.xml": `<product><observations>
			<station lat="-37.8565" lon="144.7565" description="Laverton">
			<period time-utc="2026-12-14T21:30:00+00:00"><level><element type="air_temperature">17.2</element></level></period>
			</station></observations></product>`,
	}
	for _, id := range []string{"IDR023", "IDR713"} {
		for _, layer := range []string{"background", "topography", "range", "locations"} {
			files["/anon/gen/radar_transparencies/"+id+"."+layer+".png"] = buf.String()
		}
	}
	var list strings.Builder
	for _, at := range times {
		name := "/anon/gen/radar/IDR023.T." + at.UTC().Format("200601021504") + ".png"
		files[name] = buf.String()
		fmt.Fprintf(&list, "%s\r\n", name)
	}
	files["/anon/gen/radar/IDR02?.T.*"] = list.String()
	return files
}

func handler(t *testing.T, ftp string, home bom.Product, tiles string) *Server {
	t.Helper()
	s, err := New(bom.NewClient(ftp), home, tiles, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func get(t *testing.T, url, accept string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Accept", accept)
	resp, err := http.DefaultTransport.RoundTrip(req) // without following redirects
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

func TestRoutes(t *testing.T) {
	const curl, browser = "*/*", "text/html,application/xhtml+xml,*/*;q=0.8"
	scheme, _ := render.FindScheme("viridis")
	c := render.Style{Scheme: scheme}.Palette(bom.Reflectivity).Colours[7]
	viridis8 := fmt.Sprintf("8;2;%d;%d;%dm", c.R, c.G, c.B)

	now := time.Now()
	srv := site(t, now.Add(-7*time.Minute), now.Add(-2*time.Minute))
	for _, tt := range []struct {
		path, accept string
		status       int
		want         string // in the body, or the Location of a redirect
	}{
		{"/", curl, 200, "128 km Melbourne Radar Loop"},
		{"/", curl, 200, "image 2 of 2"},
		{"/", curl, 200, "strongest moderate (level 8 of 15)"},
		{"/", curl, 200, "Laverton                    17.2°"},
		{"/", browser, 302, "/IDR023"},
		{"/IDR023", browser, 200, "<!DOCTYPE html>"},
		{"/IDR023", browser, 200, `<script src="/static/app.js?v=`},
		{"/IDR023", curl, 200, "128 km Melbourne"},
		{"/melbourne/128", curl, 200, "128 km Melbourne"},
		{"/Melbourne", browser, 302, "/IDR023"},
		{"/melbourne/doppler", browser, 302, "/IDR02I"},
		{"/products/IDR023.loop.shtml", browser, 302, "/IDR023"},
		{"/sydney", curl, 200, "No images from this radar"},
		{"/sydney?loop", curl, 200, "No images from this radar"},
		{"/sydney?format=kitty", curl, 200, "No images from this radar"},
		{"/?format=kitty", curl, 200, "\x1b_Ga=T,f=100,q=2,m="},
		{"/?format=png", browser, 200, "\x89PNG"},
		{"/?format=json", curl, 200, `"id": "IDR023"`},
		{"/?palette=viridis&dark", curl, 200, "strongest moderate (level 8 of 15)"},
		{"/?palette=viridis&dark", curl, 200, viridis8},
		{"/?palette=plasma&format=png", curl, 200, "\x89PNG"},
		{"/api/radars", curl, 200, `"slug": "melbourne"`},
		{"/api/radars", curl, 200, `"backup": true`},
		{"/api/palettes", curl, 200, `"slug": "viridis"`},
		{"/help", curl, 200, "wagga-wagga"},
		{"/static/app.js", browser, 200, "use strict"},
		{"/static/leaflet-1.9.4.js", browser, 200, "Leaflet 1.9.4"},
		{"/api/map", browser, 200, DefaultTiles},
		{"/bom/IDR023.range.png", browser, 200, "\x89PNG"},
		{"/bom/IDR023.range.png?palette=nexrad&dark", browser, 200, "\x89PNG"},

		{"/atlantis", curl, 404, "/help"},
		{"/melbourne/7", curl, 404, "/help"},
		{"/api/atlantis", curl, 404, "No such radar"},
		{"/bom/..%2Ffwo%2FIDV60920.xml", curl, 404, ""},
		{"/bom/IDR023.T.200001010000.png", curl, 404, ""},
		{"/bom/IDR023.range.png?palette=mauve", curl, 400, "viridis"},
		{"/?palette=mauve", curl, 400, "viridis"},
		{"/?w=100000", curl, 400, "20 to 300"},
		{"/?w=wide", curl, 400, "20 to 300"},
		{"/?format=gif", curl, 400, "Unknown format"},
		{"/?format=kitty&loop", curl, 400, "loop"},
	} {
		resp, body := get(t, srv.URL+tt.path, tt.accept)
		if resp.StatusCode == 302 {
			body = resp.Header.Get("Location")
		}
		if resp.StatusCode != tt.status || !strings.Contains(body, tt.want) {
			t.Errorf("%s: got %d %.300q, want %d with %q", tt.path, resp.StatusCode, body, tt.status, tt.want)
		}
	}
}

// TestTiles checks that browsers are allowed to fetch the street map from where
// they are told to, and from nowhere else.
func TestTiles(t *testing.T) {
	home, _ := bom.ParseProduct("IDR023")
	for _, tt := range []struct{ tiles, policy string }{
		{"", "default-src 'self'"},
		{DefaultTiles, "default-src 'self'; img-src 'self' data: https://tile.openstreetmap.org"},
		{"http://maps.lan:8080/{z}/{x}/{y}.png?key=1", "default-src 'self'; img-src 'self' data: http://maps.lan:8080"},
	} {
		srv := httptest.NewServer(handler(t, "127.0.0.1:1", home, tt.tiles))
		resp, body := get(t, srv.URL+"/api/map", "*/*")
		srv.Close()
		if got := resp.Header.Get("Content-Security-Policy"); got != tt.policy {
			t.Errorf("%q: policy %q, want %q", tt.tiles, got, tt.policy)
		}
		var reply struct{ Tiles string }
		if err := json.Unmarshal([]byte(body), &reply); err != nil || reply.Tiles != tt.tiles {
			t.Errorf("%q: page is told %q, %v", tt.tiles, body, err)
		}
	}
	for _, bad := range []string{
		"tile.example/{z}/{x}/{y}.png", "javascript:{z}{x}{y}", "https://tile.example/{z}/{x}.png",
		"https://{s}.tile.example/{z}/{x}/{y}.png", "https://a;script-src/{z}/{x}/{y}.png",
	} {
		if _, err := New(bom.NewClient("127.0.0.1:1"), home, bad, ""); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

// TestLayers checks that browsers are told of the national layers, and allowed
// to fetch them, only when they have been turned on.
func TestLayers(t *testing.T) {
	home, _ := bom.ParseProduct("IDR023")
	ask := func(wmts string) (layersJSON, string) {
		s, err := New(bom.NewClient("127.0.0.1:1"), home, DefaultTiles, wmts)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(s)
		defer srv.Close()
		resp, body := get(t, srv.URL+"/api/layers", "*/*")
		var reply layersJSON
		if err := json.Unmarshal([]byte(body), &reply); err != nil || strings.Contains(body, "null") {
			t.Errorf("%q: page is told %.300q, %v", wmts, body, err)
		}
		return reply, resp.Header.Get("Content-Security-Policy")
	}

	const policy = "default-src 'self'; img-src 'self' data: https://tile.openstreetmap.org"
	if reply, got := ask(""); len(reply.Layers) != 0 || got != policy {
		t.Errorf("off: %d layers and policy %q", len(reply.Layers), got)
	}
	reply, got := ask("http://weather.lan:81/v1/")
	if got != policy+" http://weather.lan:81" {
		t.Errorf("policy %q", got)
	}
	if len(reply.Layers) != 14 {
		t.Errorf("%d layers, want 14", len(reply.Layers))
	}
	for _, l := range reply.Layers {
		if len(reply.Grids[l.Grid]) != 9 || len(l.Times) == 0 || !strings.HasPrefix(l.URL, "http://weather.lan:81/v1/mapping/timeseries/wmts?") {
			t.Errorf("%s: %d levels, %d times, address %s", l.ID, len(reply.Grids[l.Grid]), len(l.Times), l.URL)
		}
	}

	for _, bad := range [][2]string{
		{"", bom.DefaultWMTS}, // nothing to put the layers on
		{DefaultTiles, "api.bom.gov.au/apikey/v1"}, {DefaultTiles, "https://a;script-src"}, {DefaultTiles, "javascript:x"},
	} {
		if _, err := New(bom.NewClient("127.0.0.1:1"), home, bad[0], bad[1]); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestAPI(t *testing.T) {
	srv := site(t, time.Now().Add(-3*time.Hour))
	_, body := get(t, srv.URL+"/api/IDR023", "*/*")
	var got radarJSON
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Stale || len(got.Frames) != 1 || len(got.Obs) != 1 || len(got.Views) != len(bom.Views) {
		t.Errorf("wrong reply: %s", body)
	}
	for _, v := range got.Views {
		if v.Available != (v.ID == "IDR023") {
			t.Errorf("%s: available = %v", v.ID, v.Available)
		}
	}
	for _, s := range render.Schemes {
		if n := len(got.Colours[s.Slug]); n != 15 {
			t.Errorf("%s: %d colours, want 15", s.Slug, n)
		}
	}
	// Every address it hands out should work.
	if resp, _ := get(t, srv.URL+got.Frames[0].URL, "*/*"); resp.StatusCode != 200 {
		t.Errorf("%s: %s", got.Frames[0].URL, resp.Status)
	}
}

func TestLoop(t *testing.T) {
	now := time.Now()
	srv := site(t, now.Add(-7*time.Minute), now.Add(-2*time.Minute))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/?loop", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got strings.Builder
	buf := make([]byte, 4096)
	// Round to the first image again.
	for strings.Count(got.String(), "image 1 of 2") < 2 {
		n, err := resp.Body.Read(buf)
		if err != nil {
			t.Fatalf("stream ended: %v", err)
		}
		got.Write(buf[:n])
	}
	if n := strings.Count(got.String(), "image 2 of 2"); n != 1 {
		t.Errorf("second image shown %d times, want once", n)
	}
}

func TestTooManyLoops(t *testing.T) {
	srv, s := serve(t, files(t, time.Now()))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	open := func(ctx context.Context, client string) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/?loop&w=20", nil)
		req.Header.Set("X-Real-IP", client) // as from a proxy
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	for i := range maxLoops {
		if resp := open(ctx, fmt.Sprint("client ", i/maxLoopsPerClient)); resp.StatusCode != 200 {
			t.Fatalf("animation %d: got %s", i+1, resp.Status)
		}
	}
	for client, want := range map[string]string{"client 0": "You have too many", "someone else": "Too many"} {
		resp := open(ctx, client)
		if body, _ := io.ReadAll(resp.Body); resp.StatusCode != 503 || !strings.HasPrefix(string(body), want) {
			t.Errorf("%s: got %s %q, want 503 %q", client, resp.Status, body, want)
		}
	}

	cancel() // hang up, which should make room
	var last *http.Response
	for range 100 {
		if last = open(t.Context(), "client 0"); last.StatusCode == 200 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if last.StatusCode != 200 {
		t.Fatal("no room after the others hung up")
	}
	time.AfterFunc(100*time.Millisecond, s.EndLoops)
	if _, err := io.ReadAll(last.Body); err != nil {
		t.Errorf("animation did not end cleanly: %v", err)
	}
}

func TestClientAddr(t *testing.T) {
	for _, tt := range []struct{ remote, header, want string }{
		{"203.0.113.5:1234", "", "203.0.113.5"},
		{"203.0.113.5:1234", "198.51.100.1", "203.0.113.5"}, // anyone can send a header
		{"127.0.0.1:1234", "198.51.100.1", "198.51.100.1"},
		{"[::1]:1234", "2001:db8::1", "2001:db8::1"},
		{"172.17.0.1:1234", "198.51.100.1", "198.51.100.1"},
		{"127.0.0.1:1234", "", "127.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tt.remote
		r.Header.Set("X-Real-IP", tt.header)
		if got := clientAddr(r); got != tt.want {
			t.Errorf("%s with header %q: got %s, want %s", tt.remote, tt.header, got, tt.want)
		}
	}
}

// The radar is worth showing without the things around it.
func TestOnlyRadar(t *testing.T) {
	all := files(t, time.Now())
	maps.DeleteFunc(all, func(name, _ string) bool { return !strings.HasPrefix(name, "/anon/gen/radar/") })
	srv, _ := serve(t, all)
	for path, want := range map[string]string{
		"/":                                 "strongest moderate (level 8 of 15)",
		"/?dark":                            "No weather observations",
		"/?format=png&palette=viridis&dark": "\x89PNG",
	} {
		if resp, body := get(t, srv.URL+path, "*/*"); resp.StatusCode != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: got %s %.300q, want %q", path, resp.Status, body, want)
		}
	}
}

func TestPNGCache(t *testing.T) {
	var c pngCache
	made := 0
	get := func(key, from string) string {
		data, err := c.get(key, []byte(from), func() ([]byte, error) {
			made++
			return fmt.Append(nil, from, " made ", made), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, tt := range []struct{ key, from, want string }{
		{"a", "x", "x made 1"}, {"a", "x", "x made 1"}, {"b", "x", "x made 2"},
		{"a", "y", "y made 3"}, {"a", "y", "y made 3"}, // the Bureau changed it
	} {
		if got := get(tt.key, tt.from); got != tt.want {
			t.Errorf("%s from %s: got %q, want %q", tt.key, tt.from, got, tt.want)
		}
	}
	for i := range 2 * maxPNGs {
		get(fmt.Sprint(i), "x")
	}
	if len(c.made) != maxPNGs || len(c.order) != maxPNGs {
		t.Errorf("holds %d images in an order of %d, want %d", len(c.made), len(c.order), maxPNGs)
	}
}

func TestBureauUnreachable(t *testing.T) {
	home, _ := bom.ParseProduct("IDR023")
	srv := httptest.NewServer(handler(t, "127.0.0.1:1", home, ""))
	defer srv.Close()
	for _, path := range []string{"/", "/?format=png", "/api/IDR023", "/bom/IDR023.range.png"} {
		if resp, body := get(t, srv.URL+path, "*/*"); resp.StatusCode != 502 {
			t.Errorf("%s: got %d %q, want 502", path, resp.StatusCode, body)
		}
	}
}
