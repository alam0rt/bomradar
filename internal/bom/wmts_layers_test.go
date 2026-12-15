package bom

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alam0rt/bomradar/internal/bom/bomtest"
)

// Tests of what the tests in wmts_test.go leave out.

// tileServer answers with a different tile for each time asked for, and
// records the headers of the last request.
func tileServer(t *testing.T) (string, *atomic.Int32, *atomic.Pointer[http.Header]) {
	var requests atomic.Int32
	var headers atomic.Pointer[http.Header]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		headers.Store(&r.Header)
		fmt.Fprintf(w, "\x89PNG\r\n\x1a\n%sIEND\xaeB`\x82", r.URL.Query().Get("time"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &requests, &headers
}

// TestWMTSFrames checks that the frames of a loop are not all the first one.
func TestWMTSFrames(t *testing.T) {
	base, requests, _ := tileServer(t)
	client := NewWMTSClient(WMTSConfig{BaseURL: base})
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for range 2 {
		for i := range 3 {
			when := start.Add(time.Duration(i) * 5 * time.Minute)
			tile, err := client.GetTile(t.Context(), WMTSTileRequest{Layer: LayerRainRate, Zoom: 3, Row: 1, Col: 1, Time: when})
			if err != nil {
				t.Fatal(err)
			}
			if want := when.Format("15:04"); !strings.Contains(string(tile.Data), want) {
				t.Errorf("tile for %s is %q", want, tile.Data)
			}
		}
	}
	if n := requests.Load(); n != 3 {
		t.Errorf("%d requests for 3 tiles twice, want 3", n)
	}
}

// TestWMTSHeaders checks that the client says what it is, and does not make up
// a web site to be from.
func TestWMTSHeaders(t *testing.T) {
	base, _, headers := tileServer(t)
	for _, tt := range []struct{ config, agent, origin string }{
		{"", "bomradar", ""},
		{"https://radar.example", "bomradar", "https://radar.example"},
	} {
		client := NewWMTSClient(WMTSConfig{BaseURL: base, Origin: tt.config})
		if _, err := client.GetTile(t.Context(), WMTSTileRequest{Layer: LayerWindSpeed, Zoom: 1, Time: time.Now()}); err != nil {
			t.Fatal(err)
		}
		h := *headers.Load()
		if h.Get("User-Agent") != tt.agent || h.Get("Origin") != tt.origin {
			t.Errorf("%q: sent User-Agent %q, Origin %q", tt.config, h.Get("User-Agent"), h.Get("Origin"))
		}
	}
}

// TestWMTSRefused checks the Bureau's refusal as it really comes, with status
// 404, and a reply that is not a tile at all.
func TestWMTSRefused(t *testing.T) {
	const page = `<html><body><p>Your access is blocked due to the detection of a potential automated access request.</p></body></html>`
	for _, tt := range []struct {
		status int
		body   string
		want   error
	}{
		{404, page, ErrAccessBlocked},
		{200, page, ErrAccessBlocked},
		{200, "<html>maintenance</html>", ErrServerError},
		{200, "\x89PNG\r\n\x1a\ncut short", ErrServerError},
		{429, "slow down", ErrBadRequest},
		{502, "", ErrServerError},
	} {
		base, requests := bomtest.WMTSServer(t, func(string, url.Values) ([]byte, int) { return []byte(tt.body), tt.status })
		client := NewWMTSClient(WMTSConfig{BaseURL: base})
		for range 2 {
			_, err := client.GetTile(t.Context(), WMTSTileRequest{Layer: LayerRainRate, Zoom: 1, Time: time.Now()})
			if !errors.Is(err, tt.want) {
				t.Errorf("%d %q: got %v, want %v", tt.status, tt.body, err, tt.want)
			}
		}
		if n := requests.Load(); n != 2 {
			t.Errorf("%d %q: %d requests, want 2: failures are not cached", tt.status, tt.body, n)
		}
	}
}

// TestWMTSNotAsked checks requests that are turned down without asking.
func TestWMTSNotAsked(t *testing.T) {
	base, requests := bomtest.WMTSServer(t, bomtest.WMTSHandlers.NotFoundHandler)
	client := NewWMTSClient(WMTSConfig{BaseURL: base})
	when := time.Now()
	for _, tt := range []struct {
		req  WMTSTileRequest
		want error
	}{
		{WMTSTileRequest{Layer: LayerRainRate, Zoom: 8, Row: 33, Col: 0, Time: when}, ErrTileNotFound},
		{WMTSTileRequest{Layer: LayerRainRate, Zoom: 8, Row: 0, Col: 43, Time: when}, ErrTileNotFound},
		{WMTSTileRequest{Layer: LayerRainRate, Zoom: 2, Row: -1, Col: 0, Time: when}, ErrTileNotFound},
		{WMTSTileRequest{Layer: LayerWindSpeed, Zoom: 3, Row: 1, Col: 0, Time: when}, ErrTileNotFound}, // 1 by 1
		{WMTSTileRequest{Layer: LayerRainRate, TileMatrixSet: TileMatrixSetADFD, Zoom: 1, Time: when}, ErrBadRequest},
		{WMTSTileRequest{Layer: LayerRainRate, Zoom: 1, Time: when, BaseURL: "http://%zz"}, ErrBadRequest},
	} {
		if _, err := client.GetTile(t.Context(), tt.req); !errors.Is(err, tt.want) {
			t.Errorf("%+v: got %v, want %v", tt.req, err, tt.want)
		}
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests, want none", n)
	}
}

// TestWMTSCancelled checks that a request that is called off is not said to
// have taken too long.
func TestWMTSCancelled(t *testing.T) {
	base, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.SlowHandler(time.Second))
	client := NewWMTSClient(WMTSConfig{BaseURL: base})
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := client.GetTile(ctx, WMTSTileRequest{Layer: LayerRainRate, Zoom: 1, Time: time.Now()})
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTimeout) {
		t.Errorf("got %v", err)
	}
}

// TestWMTSDiscoverStops checks that discovery stops asking when it is turned
// away, and that it needs a step.
func TestWMTSDiscoverStops(t *testing.T) {
	base, requests := bomtest.WMTSServer(t, bomtest.WMTSHandlers.BlockedHandler)
	client := NewWMTSClient(WMTSConfig{BaseURL: base})
	end := time.Now()
	req := TimestampDiscoveryRequest{Layer: LayerRainRate, Start: end.Add(-4 * time.Hour), End: end, Step: 5 * time.Minute, MaxConcurrency: 2}
	if _, err := client.DiscoverTimestamps(t.Context(), req); !errors.Is(err, ErrAccessBlocked) {
		t.Errorf("got %v", err)
	}
	if n := requests.Load(); n > 3 {
		t.Errorf("%d requests after being turned away", n)
	}
	req.Step = 0
	if _, err := client.DiscoverTimestamps(t.Context(), req); !errors.Is(err, ErrBadRequest) {
		t.Errorf("no step: got %v", err)
	}
}

// TestWMTSCacheSize checks that the cache does not grow without end.
func TestWMTSCacheSize(t *testing.T) {
	cache := NewWMTCache()
	now := time.Now()
	for i := range maxCachedTiles + 10 {
		cache.Set(WMTSCacheKey{Layer: LayerRainRate, Time: int64(i)}, &WMTSTile{}, now.Add(time.Hour+time.Duration(i)))
	}
	if n := len(cache.entries); n != maxCachedTiles {
		t.Errorf("%d tiles cached", n)
	}
	if cache.Get(WMTSCacheKey{Layer: LayerRainRate, Time: 0}, now) != nil {
		t.Error("the tile that would have expired first is still there")
	}
}

// TestWMTSGrid checks where each grid's tiles are, against the usual web map
// tiles: Melbourne's GPO should be in the same place on both.
func TestWMTSGrid(t *testing.T) {
	const world = 2 * math.Pi * 6378137
	// Melbourne's GPO, in metres on the Web Mercator map
	x := 144.9631 * world / 360
	y := math.Log(math.Tan(math.Pi/4+(-37.8136*math.Pi/180)/2)) * 6378137

	for _, set := range []TileMatrixSetID{TileMatrixSetBoM, TileMatrixSetADFD} {
		for zoom := range len(TileMatrices(set)) {
			grid := GetTileMatrixOffset(set, zoom)
			level := TileMatrices(set)[zoom]
			tile := world / math.Exp2(float64(zoom))
			// In pixels from the corner of standard tile 0, 0
			px, py := (x+world/2)/tile*256, (world/2-y)/tile*256

			// The Bureau's tile, and where in it, from its grid
			col, row := math.Floor((x-level.Left)/tile), math.Floor((level.Top-y)/tile)
			inX, inY := (x-level.Left)/tile*256-col*256, (level.Top-y)/tile*256-row*256

			// The same from the offset
			gotX := (float64(grid.WorldCol)+col)*256 + float64(grid.XShiftPx) + inX
			gotY := (float64(grid.WorldRow)+row)*256 + float64(grid.YShiftPx) + inY
			if math.Abs(gotX-px) > .5 || math.Abs(gotY-py) > .5 {
				t.Errorf("%s zoom %d: %+v puts Melbourne %.1f, %.1f pixels out", set, zoom, *grid, gotX-px, gotY-py)
			}
			if zoom >= 3 && (col < 0 || row < 0 || int(col) >= level.Width || int(row) >= level.Height) {
				t.Errorf("%s zoom %d: Melbourne is off the grid, at column %v, row %v", set, zoom, col, row)
			}
		}
	}
	if got := *GetTileMatrixOffset(TileMatrixSetBoM, 8); got.WorldCol != 202 || got.WorldRow != 133 || got.XShiftPx != 1 || got.YShiftPx != -70 {
		t.Errorf("rain at zoom 8: %+v", got)
	}
}

func TestWMTSTimes(t *testing.T) {
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	for _, tt := range []struct {
		layer        LayerID
		now          time.Time
		first, last  time.Time
		frames       int
		hoursBetween float64
	}{
		// Rain comes out five minutes late, and reflectivity ten.
		{LayerRainRate, at(15, 10, 47), at(15, 10, 0), at(15, 10, 40), 9, 1.0 / 12},
		{LayerRainRate, at(15, 10, 45), at(15, 10, 0), at(15, 10, 40), 9, 1.0 / 12},
		{LayerReflectivity, at(15, 10, 47), at(15, 9, 55), at(15, 10, 35), 9, 1.0 / 12},
		// Days to 9 UTC, the last of them over.
		{LayerAccumulation24hr, at(15, 8, 59), at(8, 9, 0), at(14, 9, 0), 7, 24},
		{LayerAccumulation24hr, at(15, 9, 0), at(9, 9, 0), at(15, 9, 0), 7, 24},
		// Forecasts from the next three hours on, to their end.
		{LayerForecastRain50pct, at(15, 10, 47), at(15, 12, 0), at(21, 6, 0), 47, 3},
		{LayerWindSpeed, at(15, 12, 0), at(15, 12, 0), at(21, 6, 0), 47, 3},
		{LayerWaveTotalHeight, at(15, 10, 47), at(15, 12, 0), at(18, 6, 0), 23, 3},
		// Days from 15 UTC, starting with today's: the Bureau had 14 December
		// 15:00 to 20 December 15:00 at 15 December 2:14.
		{LayerForecastRain50pctDaily, at(15, 2, 14), at(14, 15, 0), at(20, 15, 0), 7, 24},
		{LayerForecastRain50pctDaily, at(15, 10, 47), at(14, 15, 0), at(20, 15, 0), 7, 24},
		{LayerForecastRain50pctDaily, at(15, 16, 0), at(15, 15, 0), at(21, 15, 0), 7, 24},
	} {
		info, _ := GetLayerInfo(tt.layer)
		local, _ := time.LoadLocation("Australia/Melbourne")
		times := info.Times(tt.now.In(local))
		if len(times) != tt.frames || !times[0].Equal(tt.first) || !times[len(times)-1].Equal(tt.last) ||
			times[1].Sub(times[0]).Hours() != tt.hoursBetween || times[0].Location() != time.UTC {
			t.Errorf("%s at %s: %d from %s to %s", tt.layer, tt.now.Format(time.Kitchen), len(times), times[0], times[len(times)-1])
		}
	}
}

// TestWMTSLayers checks that every layer has what the page needs.
func TestWMTSLayers(t *testing.T) {
	seen := map[LayerID]bool{}
	for _, l := range WMTSLayers() {
		if seen[l.ID] {
			t.Errorf("%s twice", l.ID)
		}
		seen[l.ID] = true
		if l.Name == "" || l.Category == "" || l.Unit == "" || l.Frames < 7 || TileMatrices(l.TileMatrixSet) == nil {
			t.Errorf("%+v", l)
		}
		if direction := strings.Contains(string(l.ID), "_dirn_"); direction != (l.Key == nil) {
			t.Errorf("%s: %d colours", l.ID, len(l.Key))
		}
		for _, band := range l.Key {
			if len(band.Colour) != 7 || band.Label == "" {
				t.Errorf("%s: %+v", l.ID, band)
			}
		}
	}
	if len(seen) != 14 {
		t.Errorf("%d layers", len(seen))
	}
}
