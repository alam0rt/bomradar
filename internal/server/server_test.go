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

	addr, _ := bomtest.FTP(t, files, 0)
	home, _ := bom.ParseProduct("IDR023")
	srv := httptest.NewServer(handler(t, addr, home, DefaultTiles))
	t.Cleanup(srv.Close)
	return srv
}

func handler(t *testing.T, ftp string, home bom.Product, tiles string) *Server {
	t.Helper()
	s, err := New(bom.NewClient(ftp), home, tiles)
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
		if _, err := New(bom.NewClient("127.0.0.1:1"), home, bad); err == nil {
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
	srv := site(t, time.Now())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	open := func() int {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/?loop&w=20", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp.StatusCode
	}
	for i := range maxLoops {
		if status := open(); status != 200 {
			t.Fatalf("animation %d: got %d", i+1, status)
		}
	}
	if status := open(); status != 503 {
		t.Errorf("one too many: got %d, want 503", status)
	}
	cancel() // hang up, which should make room
	for range 100 {
		if resp, _ := http.Get(srv.URL + "/?loop&w=20"); resp != nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("no room after the others hung up")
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
