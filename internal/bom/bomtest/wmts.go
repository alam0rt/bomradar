// Package bomtest is a stand-in for the Bureau's WMTS server, for tests.
package bomtest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// WMTSServer serves tiles and metadata over HTTP, mimicking api.bom.gov.au.
// It tracks request counts for verification in tests.
func WMTSServer(t *testing.T, handler func(path string, query url.Values) ([]byte, int)) (baseURL string, requests *atomic.Int32) {
	t.Helper()
	requests = new(atomic.Int32)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, status := handler(r.URL.Path, r.URL.Query())
		w.Header().Set("Content-Type", http.DetectContentType(body))
		w.WriteHeader(status)
		w.Write(body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { srv.Close() })
	return srv.URL, requests
}

// SampleValidPNG is a minimal valid PNG for tile responses.
const SampleValidPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82"

// WMTSHandlers provides standard handlers for common WMTS operations.
var WMTSHandlers = struct {
	// TileHandler returns PNG tiles for valid requests.
	TileHandler func(availableTimes []time.Time) func(path string, query url.Values) ([]byte, int)
	// NotFoundHandler returns 404 for unavailable tiles.
	NotFoundHandler func(path string, query url.Values) ([]byte, int)
	// BlockedHandler simulates BOM's automated access detection.
	BlockedHandler func(path string, query url.Values) ([]byte, int)
	// SlowHandler simulates a slow server (times out).
	SlowHandler func(delay time.Duration) func(path string, query url.Values) ([]byte, int)
}{
	TileHandler: func(availableTimes []time.Time) func(path string, query url.Values) ([]byte, int) {
		available := make(map[string]bool)
		for _, t := range availableTimes {
			available[t.UTC().Format("2006-01-02T15:04:05Z")] = true
		}
		return func(path string, query url.Values) ([]byte, int) {
			if !strings.HasPrefix(path, "/mapping/timeseries/wmts") {
				return []byte("not found"), 404
			}
			if query.Get("SERVICE") != "WMTS" || query.Get("REQUEST") != "GetTile" {
				return []byte("invalid request"), 400
			}
			tileTime := query.Get("time")
			if tileTime == "" {
				return []byte("missing time parameter"), 400
			}
			if !available[tileTime] {
				return []byte("tile not available for this time"), 404
			}
			return []byte(SampleValidPNG), 200
		}
	},
	NotFoundHandler: func(path string, query url.Values) ([]byte, int) {
		return []byte("tile not found"), 404
	},
	BlockedHandler: func(path string, query url.Values) ([]byte, int) {
		return []byte(`<p>Your access is blocked due to the detection of a potential automated access request.</p>`), 403
	},
	SlowHandler: func(delay time.Duration) func(path string, query url.Values) ([]byte, int) {
		return func(path string, query url.Values) ([]byte, int) {
			time.Sleep(delay)
			return []byte(SampleValidPNG), 200
		}
	},
}

// ObservationsHandler returns JSON observations for the observations API.
func ObservationsHandler(stations []map[string]any) func(path string, query url.Values) ([]byte, int) {
	return func(path string, query url.Values) ([]byte, int) {
		if !strings.HasPrefix(path, "/apikey/v1/observations") {
			return []byte("not found"), 404
		}
		data := map[string]any{
			"observations": stations,
		}
		body, _ := json.Marshal(data)
		return body, 200
	}
}

// TileMatrixSetHandler returns a mock WMTS capabilities document.
func TileMatrixSetHandler() func(path string, query url.Values) ([]byte, int) {
	return func(path string, query url.Values) ([]byte, int) {
		if query.Get("request") == "GetCapabilities" {
			xml := `<?xml version="1.0" encoding="UTF-8"?>
<Capabilities xmlns="http://www.opengis.net/wmts/1.0">
  <Layer>
    <Identifier>atm_surf_air_precip_rate_1hr_total_mm_h</Identifier>
    <Title>Rain Rate</Title>
  </Layer>
  <Layer>
    <Identifier>atm_surf_air_precip_reflectivity_dbz</Identifier>
    <Title>Rain Reflectivity</Title>
  </Layer>
  <TileMatrixSet>
    <Identifier>GoogleMapsCompatible_BoM</Identifier>
  </TileMatrixSet>
</Capabilities>`
			return []byte(xml), 200
		}
		return []byte("unknown request"), 400
	}
}

// ParseTileParams extracts tile coordinates and time from a WMTS query.
// Returns (z, row, col, time) or an error string if parsing fails.
func ParseTileParams(query url.Values) (z, row, col int, t time.Time, err string) {
	tileMatrix := query.Get("TILEMATRIX")
	tileRow := query.Get("TILEROW")
	tileCol := query.Get("TILECOL")
	timeStr := query.Get("time")

	if tileMatrix == "" || tileRow == "" || tileCol == "" || timeStr == "" {
		return 0, 0, 0, time.Time{}, "missing required parameter"
	}

	var parseErr error
	z, parseErr = strconv.Atoi(tileMatrix)
	if parseErr != nil {
		return 0, 0, 0, time.Time{}, "invalid TILEMATRIX"
	}
	row, parseErr = strconv.Atoi(tileRow)
	if parseErr != nil {
		return 0, 0, 0, time.Time{}, "invalid TILEROW"
	}
	col, parseErr = strconv.Atoi(tileCol)
	if parseErr != nil {
		return 0, 0, 0, time.Time{}, "invalid TILECOL"
	}
	t, parseErr = time.Parse(time.RFC3339, timeStr)
	if parseErr != nil {
		return 0, 0, 0, time.Time{}, "invalid time format"
	}
	return z, row, col, t, ""
}
