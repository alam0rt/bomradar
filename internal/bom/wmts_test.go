package bom

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alam0rt/bomradar/internal/bom/bomtest"
)

// ============================================================================
// WMTS Client Tests
// ============================================================================

// TestWMTSGetTile verifies basic tile retrieval from the WMTS service.
func TestWMTSGetTile(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	available := []time.Time{now.Add(-5 * time.Minute), now}
	baseURL, requests := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(available))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	// Test retrieving a valid tile
	tile, err := client.GetTile(ctx, WMTSTileRequest{
		Layer:         LayerRainRate,
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           12,
		Col:           25,
		Time:          now,
		Timeout:       5 * time.Second,
	})
	if err != nil {
		t.Fatalf("GetTile failed: %v", err)
	}
	if tile == nil {
		t.Fatal("tile is nil")
	}
	if len(tile.Data) == 0 {
		t.Error("tile data is empty")
	}
	if tile.ContentType != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", tile.ContentType)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

// TestWMTSGetTile_NotFound verifies handling of 404 responses.
func TestWMTSGetTile_NotFound(t *testing.T) {
	ctx := context.Background()
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.NotFoundHandler)

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	_, err := client.GetTile(ctx, WMTSTileRequest{
		Layer:         LayerRainRate,
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           999,
		Col:           999,
		Time:          time.Now(),
		Timeout:       5 * time.Second,
	})
	if err == nil {
		t.Error("expected error for not found tile")
	}
	if !errors.Is(err, ErrTileNotFound) {
		t.Errorf("error = %v, want ErrTileNotFound", err)
	}
}

// TestWMTSGetTile_Blocked verifies handling of BOM's automated access detection.
func TestWMTSGetTile_Blocked(t *testing.T) {
	ctx := context.Background()
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.BlockedHandler)

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	_, err := client.GetTile(ctx, WMTSTileRequest{
		Layer:         LayerRainRate,
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           0,
		Col:           0,
		Time:          time.Now(),
		Timeout:       5 * time.Second,
	})
	if err == nil {
		t.Error("expected error for blocked access")
	}
	if !errors.Is(err, ErrAccessBlocked) {
		t.Errorf("error = %v, want ErrAccessBlocked", err)
	}
}

// TestWMTSGetTile_Timeout verifies handling of slow server responses.
func TestWMTSGetTile_Timeout(t *testing.T) {
	ctx := context.Background()
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.SlowHandler(10*time.Second))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	_, err := client.GetTile(ctx, WMTSTileRequest{
		Layer:         LayerRainRate,
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           0,
		Col:           0,
		Time:          time.Now(),
		Timeout:       100 * time.Millisecond,
	})
	if err == nil {
		t.Error("expected timeout error")
	}
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("error = %v, want ErrTimeout", err)
	}
}

// TestWMTSGetTile_Caching verifies that tiles are cached properly.
func TestWMTSGetTile_Caching(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Truncate(time.Minute)
	available := []time.Time{now}
	baseURL, requests := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(available))

	client := NewWMTSClient(WMTSConfig{
		BaseURL: baseURL,
		Cache:   NewWMTCache(),
	})

	req := WMTSTileRequest{
		Layer:         LayerRainRate,
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           12,
		Col:           25,
		Time:          now,
		Timeout:       5 * time.Second,
	}

	// First request should hit the server
	_, err := client.GetTile(ctx, req)
	if err != nil {
		t.Fatalf("first GetTile failed: %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("first request: %d server hits, want 1", n)
	}

	// Second request should come from cache
	_, err = client.GetTile(ctx, req)
	if err != nil {
		t.Fatalf("second GetTile failed: %v", err)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("second request: %d server hits, want 1 (cached)", n)
	}
}

// TestWMTSGetTile_InvalidLayer verifies error handling for unknown layers.
func TestWMTSGetTile_InvalidLayer(t *testing.T) {
	ctx := context.Background()
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(nil))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	_, err := client.GetTile(ctx, WMTSTileRequest{
		Layer:         LayerID("invalid_layer"),
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           0,
		Col:           0,
		Time:          time.Now(),
		Timeout:       5 * time.Second,
	})
	if err == nil {
		t.Error("expected error for invalid layer")
	}
	if !errors.Is(err, ErrInvalidLayer) {
		t.Errorf("error = %v, want ErrInvalidLayer", err)
	}
}

// TestWMTSGetTile_InvalidZoom verifies error handling for invalid zoom levels.
func TestWMTSGetTile_InvalidZoom(t *testing.T) {
	ctx := context.Background()
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(nil))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	tests := []struct {
		name  string
		zoom  int
		valid bool
	}{
		{"too low", -1, false},
		{"minimum valid", 0, true},
		{"maximum valid", 10, true},
		{"too high", 11, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := client.GetTile(ctx, WMTSTileRequest{
				Layer:         LayerRainRate,
				TileMatrixSet: TileMatrixSetBoM,
				Zoom:          tt.zoom,
				Row:           0,
				Col:           0,
				Time:          time.Now(),
				Timeout:       5 * time.Second,
			})
			if tt.valid {
				if err != nil && errors.Is(err, ErrInvalidZoom) {
					t.Errorf("zoom %d should be valid", tt.zoom)
				}
			} else {
				if err == nil || !errors.Is(err, ErrInvalidZoom) {
					t.Errorf("zoom %d should be invalid, got error: %v", tt.zoom, err)
				}
			}
		})
	}
}

// ============================================================================
// WMTS Timestamp Discovery Tests
// ============================================================================

// TestWMTSDiscoverTimestamps verifies timestamp discovery for a layer.
func TestWMTSDiscoverTimestamps(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Truncate(time.Minute)
	available := []time.Time{
		now.Add(-10 * time.Minute),
		now.Add(-5 * time.Minute),
		now,
	}
	baseURL, requests := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(available))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	timestamps, err := client.DiscoverTimestamps(ctx, TimestampDiscoveryRequest{
		Layer:          LayerRainRate,
		TileMatrixSet:  TileMatrixSetBoM,
		Start:          now.Add(-15 * time.Minute),
		End:            now.Add(5 * time.Minute),
		Step:           5 * time.Minute,
		MaxConcurrency: 3,
	})
	if err != nil {
		t.Fatalf("DiscoverTimestamps failed: %v", err)
	}
	if len(timestamps) != 3 {
		t.Errorf("got %d timestamps, want 3", len(timestamps))
	}
	// Should probe until it finds available times
	if n := requests.Load(); n == 0 {
		t.Error("no requests made during discovery")
	}
}

// TestWMTSDiscoverTimestamps_EmptyResult verifies handling when no timestamps are available.
func TestWMTSDiscoverTimestamps_EmptyResult(t *testing.T) {
	ctx := context.Background()
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.NotFoundHandler)

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	timestamps, err := client.DiscoverTimestamps(ctx, TimestampDiscoveryRequest{
		Layer:          LayerRainRate,
		TileMatrixSet:  TileMatrixSetBoM,
		Start:          time.Now().Add(-30 * time.Minute),
		End:            time.Now(),
		Step:           5 * time.Minute,
		MaxConcurrency: 3,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(timestamps) != 0 {
		t.Errorf("got %d timestamps, want 0", len(timestamps))
	}
}

// ============================================================================
// WMTS Layer Configuration Tests
// ============================================================================

// TestWMTSLayerConfig tests layer configuration validation.
func TestWMTSLayerConfig(t *testing.T) {
	tests := []struct {
		name     string
		layer    LayerID
		expected WMTSLayerInfo
	}{
		{
			name:     "rain rate",
			layer:    LayerRainRate,
			expected: WMTSLayerInfo{TileMatrixSet: TileMatrixSetBoM, TimeMode: TimeModePast},
		},
		{
			name:     "reflectivity",
			layer:    LayerReflectivity,
			expected: WMTSLayerInfo{TileMatrixSet: TileMatrixSetBoM, TimeMode: TimeModePast},
		},
		{
			name:     "forecast rain",
			layer:    LayerForecastRain50pct,
			expected: WMTSLayerInfo{TileMatrixSet: TileMatrixSetADFD, TimeMode: TimeModeForecast},
		},
		{
			name:     "wind speed",
			layer:    LayerWindSpeed,
			expected: WMTSLayerInfo{TileMatrixSet: TileMatrixSetADFD, TimeMode: TimeModeForecast},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := GetLayerInfo(tt.layer)
			if err != nil {
				t.Fatalf("GetLayerInfo failed: %v", err)
			}
			if info.TileMatrixSet != tt.expected.TileMatrixSet {
				t.Errorf("TileMatrixSet = %q, want %q", info.TileMatrixSet, tt.expected.TileMatrixSet)
			}
			if info.TimeMode != tt.expected.TimeMode {
				t.Errorf("TimeMode = %q, want %q", info.TimeMode, tt.expected.TimeMode)
			}
		})
	}
}

// ============================================================================
// WMTS Tile Matrix Tests
// ============================================================================

// TestWMTSTileMatrixOffset verifies tile coordinate offset calculation.
func TestWMTSTileMatrixOffset(t *testing.T) {
	tests := []struct {
		zoom     int
		x        int
		y        int
		wantCol  int
		wantRow  int
		inBounds bool
	}{
		// These offsets come from the actual BOM tile matrix sets
		{8, 25, 12, 25, 12, true}, // Valid tile within bounds
		{8, 0, 0, 0, 0, true},     // Edge tile
		{8, 44, 34, 0, 0, false},  // Out of bounds (grid is 43x33 at z=8)
		{4, 5, 5, 0, 0, false},    // Out of bounds (grid is 3x3 at z=4)
	}

	for _, tt := range tests {
		t.Run("", func(t *testing.T) {
			offset := GetTileMatrixOffset(TileMatrixSetBoM, tt.zoom)
			if offset == nil {
				t.Fatalf("no offset for zoom %d", tt.zoom)
			}
			col := tt.x - offset.XOffset
			row := tt.y - offset.YOffset
			valid := col >= 0 && col < offset.Width && row >= 0 && row < offset.Height
			if valid != tt.inBounds {
				t.Errorf("bounds check: valid=%v, want %v", valid, tt.inBounds)
			}
		})
	}
}

// TestWMTSTileMatrix_InvalidZoom verifies handling of invalid zoom levels.
func TestWMTSTileMatrix_InvalidZoom(t *testing.T) {
	offset := GetTileMatrixOffset(TileMatrixSetBoM, 20)
	if offset != nil {
		t.Error("expected nil offset for invalid zoom level")
	}
}

// ============================================================================
// WMTS URL Construction Tests
// ============================================================================

// TestWMTSBuildURL verifies WMTS URL construction.
func TestWMTSBuildURL(t *testing.T) {
	tests := []struct {
		name       string
		req        WMTSTileRequest
		wantPath   string
		wantParams url.Values
	}{
		{
			name: "basic rain rate tile",
			req: WMTSTileRequest{
				Layer:         LayerRainRate,
				TileMatrixSet: TileMatrixSetBoM,
				Zoom:          8,
				Row:           12,
				Col:           25,
				Time:          time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC),
			},
			wantPath: "/mapping/timeseries/wmts",
			wantParams: url.Values{
				"SERVICE":       []string{"WMTS"},
				"REQUEST":       []string{"GetTile"},
				"VERSION":       []string{"1.0.0"},
				"LAYER":         []string{"atm_surf_air_precip_rate_1hr_total_mm_h"},
				"STYLE":         []string{"default"},
				"FORMAT":        []string{"image/png"},
				"TILEMATRIXSET": []string{"GoogleMapsCompatible_BoM"},
				"TILEMATRIX":    []string{"8"},
				"TILEROW":       []string{"12"},
				"TILECOL":       []string{"25"},
				"time":          []string{"2026-12-15T10:30:00Z"},
			},
		},
		{
			name: "base URL with query params",
			req: WMTSTileRequest{
				BaseURL:      "https://weather.example/v1?key=secret",
				Layer:        LayerRainRate,
				TileMatrixSet: TileMatrixSetBoM,
				Zoom:         8,
				Row:          12,
				Col:          25,
				Time:         time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC),
			},
			wantPath: "/v1/mapping/timeseries/wmts",
			wantParams: url.Values{
				"key":           []string{"secret"},
				"SERVICE":       []string{"WMTS"},
				"REQUEST":       []string{"GetTile"},
				"VERSION":       []string{"1.0.0"},
				"LAYER":         []string{"atm_surf_air_precip_rate_1hr_total_mm_h"},
				"STYLE":         []string{"default"},
				"FORMAT":        []string{"image/png"},
				"TILEMATRIXSET": []string{"GoogleMapsCompatible_BoM"},
				"TILEMATRIX":    []string{"8"},
				"TILEROW":       []string{"12"},
				"TILECOL":       []string{"25"},
				"time":          []string{"2026-12-15T10:30:00Z"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := BuildWMTSURL(tt.req.BaseURL, tt.req)
			if u == nil {
				t.Fatal("URL is nil")
			}
			if u.Path != tt.wantPath {
				t.Errorf("path = %q, want %q", u.Path, tt.wantPath)
			}
			for key, wantValues := range tt.wantParams {
				got := u.Query().Get(key)
				if got != wantValues[0] {
					t.Errorf("param %q = %q, want %q", key, got, wantValues[0])
				}
			}
		})
	}
}

// ============================================================================
// WMTS Cache Tests
// ============================================================================

// TestWMTSCache_Expiry verifies cache entry expiry.
func TestWMTSCache_Expiry(t *testing.T) {
	cache := NewWMTCache()

	now := time.Now()
	tile := &WMTSTile{Data: []byte(bomtest.SampleValidPNG)}
	key := WMTSCacheKey{
		Layer:         LayerRainRate,
		TileMatrixSet: TileMatrixSetBoM,
		Zoom:          8,
		Row:           12,
		Col:           25,
	}

	// Set with short TTL
	cache.Set(key, tile, now.Add(1*time.Second))

	// Should be present immediately
	if got := cache.Get(key, now); got == nil {
		t.Error("tile should be cached")
	}

	// Should be expired after TTL
	if got := cache.Get(key, now.Add(2*time.Second)); got != nil {
		t.Error("tile should be expired")
	}
}

// TestWMTSCache_Concurrency verifies thread-safe cache access.
func TestWMTSCache_Concurrency(t *testing.T) {
	cache := NewWMTCache()
	var done atomic.Int32

	// Concurrent writers
	for i := range 10 {
		go func(i int) {
			defer done.Add(1)
			key := WMTSCacheKey{Layer: LayerRainRate, TileMatrixSet: TileMatrixSetBoM, Zoom: 8, Row: i, Col: i}
			cache.Set(key, &WMTSTile{Data: []byte{byte(i)}}, time.Now().Add(time.Hour))
		}(i)
	}

	// Concurrent readers
	for i := range 10 {
		go func(i int) {
			defer done.Add(1)
			key := WMTSCacheKey{Layer: LayerRainRate, TileMatrixSet: TileMatrixSetBoM, Zoom: 8, Row: i, Col: i}
			_ = cache.Get(key, time.Now())
		}(i)
	}

	// Wait for all goroutines
	for done.Load() < 20 {
		time.Sleep(10 * time.Millisecond)
	}
}

// ============================================================================
// WMTS Observations Tests
// ============================================================================

// TestWMTSObservations verifies fetching observations via the new API.
func TestWMTSObservations(t *testing.T) {
	ctx := context.Background()
	stations := []map[string]any{
		{"name": "Sydney", "lat": -33.87, "lon": 151.21, "temp_c": 25.5},
		{"name": "Melbourne", "lat": -37.81, "lon": 144.96, "temp_c": 18.2},
	}
	baseURL, requests := bomtest.WMTSServer(t, bomtest.ObservationsHandler(stations))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	obs, err := client.GetObservations(ctx, ObservationsRequest{
		Bounds: Bounds{
			MinLat: -45.0,
			MaxLat: -10.0,
			MinLon: 110.0,
			MaxLon: 155.0,
		},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("GetObservations failed: %v", err)
	}
	if len(obs) != 2 {
		t.Errorf("got %d observations, want 2", len(obs))
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

// TestWMTSObservations_NoStations verifies handling when no stations are in bounds.
func TestWMTSObservations_NoStations(t *testing.T) {
	ctx := context.Background()
	stations := []map[string]any{
		{"name": "Sydney", "lat": -33.87, "lon": 151.21, "temp_c": 25.5},
	}
	baseURL, _ := bomtest.WMTSServer(t, bomtest.ObservationsHandler(stations))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	// Request bounds outside any station
	obs, err := client.GetObservations(ctx, ObservationsRequest{
		Bounds: Bounds{
			MinLat: 0.0,
			MaxLat: 10.0,
			MinLon: 0.0,
			MaxLon: 10.0,
		},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("GetObservations failed: %v", err)
	}
	if len(obs) != 0 {
		t.Errorf("got %d observations, want 0 (out of bounds)", len(obs))
	}
}

// ============================================================================
// WMTS Error Handling Tests
// ============================================================================

// TestWMTSErrorTypes verifies error types are properly categorized.
func TestWMTSErrorTypes(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantError  error
	}{
		{"not found", 404, "tile not found", ErrTileNotFound},
		{"blocked", 403, "automated access", ErrAccessBlocked},
		{"server error", 500, "internal error", ErrServerError},
		{"bad request", 400, "invalid parameter", ErrBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyWMTSError(tt.statusCode, tt.body)
			if !errors.Is(got, tt.wantError) {
				t.Errorf("classifyWMTSError(%d, %q) = %v, want %v", tt.statusCode, tt.body, got, tt.wantError)
			}
		})
	}
}

// ============================================================================
// WMTS Client Configuration Tests
// ============================================================================

// TestWMTSClientConfig tests client configuration options.
func TestWMTSClientConfig(t *testing.T) {
	httpClient := &http.Client{Timeout: 30 * time.Second}
	cache := NewWMTCache()

	client := NewWMTSClient(WMTSConfig{
		BaseURL:    "https://api.bom.gov.au/apikey/v1",
		HTTPClient: httpClient,
		Cache:      cache,
		UserAgent:  "bomradar-test/1.0",
		Origin:     "http://localhost:8023",
	})

	// Verify configuration is applied
	if client.httpClient != httpClient {
		t.Error("HTTPClient not set")
	}
	if client.cache != cache {
		t.Error("Cache not set")
	}
	if client.userAgent != "bomradar-test/1.0" {
		t.Errorf("UserAgent = %q", client.userAgent)
	}
}

// TestWMTSClientConfig_Defaults tests default configuration values.
func TestWMTSClientConfig_Defaults(t *testing.T) {
	client := NewWMTSClient(WMTSConfig{BaseURL: "https://example.com"})

	if client.httpClient == nil {
		t.Error("default HTTPClient is nil")
	}
	if client.cache == nil {
		t.Error("default Cache is nil")
	}
	if client.userAgent == "" {
		t.Error("default UserAgent is empty")
	}
}

// ============================================================================
// Integration-style Tests (with realistic scenarios)
// ============================================================================

// TestWMTSRealScenario_RainLoop simulates fetching a typical radar loop.
func TestWMTSRealScenario_RainLoop(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)

	// Simulate 5-minute frames going back 30 minutes
	available := make([]time.Time, 7)
	for i := range 7 {
		available[i] = now.Add(-time.Duration(i) * 5 * time.Minute)
	}

	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(available))
	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	// Fetch a sequence of tiles for animation
	var frames []*WMTSTile
	for i := range 7 {
		tile, err := client.GetTile(ctx, WMTSTileRequest{
			Layer:         LayerRainRate,
			TileMatrixSet: TileMatrixSetBoM,
			Zoom:          8,
			Row:           12,
			Col:           25,
			Time:          available[i],
			Timeout:       5 * time.Second,
		})
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		frames = append(frames, tile)
	}

	if len(frames) != 7 {
		t.Errorf("got %d frames, want 7", len(frames))
	}
}

// TestWMTSRealScenario_MultiLayer fetches multiple layers for the same view.
func TestWMTSRealScenario_MultiLayer(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Truncate(time.Minute)
	available := []time.Time{now}
	baseURL, _ := bomtest.WMTSServer(t, bomtest.WMTSHandlers.TileHandler(available))

	client := NewWMTSClient(WMTSConfig{BaseURL: baseURL})

	layers := []LayerID{LayerRainRate, LayerReflectivity, LayerAccumulation1hr}
	for _, layer := range layers {
		_, err := client.GetTile(ctx, WMTSTileRequest{
			Layer:         layer,
			TileMatrixSet: TileMatrixSetBoM,
			Zoom:          8,
			Row:           12,
			Col:           25,
			Time:          now,
			Timeout:       5 * time.Second,
		})
		if err != nil {
			t.Errorf("layer %s: %v", layer, err)
		}
	}
}
