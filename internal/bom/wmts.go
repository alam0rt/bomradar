package bom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A client for the Bureau's WMTS (Web Map Tile Service), which has the national
// rain picture and forecasts that are not on the FTP server.
//
// The Bureau answers programs with a page saying that automated access is
// blocked, so bomradar's server does not use this client for its pages:
// visitors' browsers load the tiles themselves, from what WMTSLayers,
// TileMatrices and BuildWMTSURL say. The client is for a service that does let
// programs in, such as one the Bureau has given access to. It says what it is
// and takes the Bureau's refusal for an answer.

const (
	// DefaultWMTS is the Bureau's own service.
	DefaultWMTS = "https://api.bom.gov.au/apikey/v1"

	wmtsPath = "/mapping/timeseries/wmts"

	minWMTSZoom = 0
	maxWMTSZoom = 10
	wmtsTimeout  = 10 * time.Second // unless a request has its own
	maxWMTSReply = 8 << 20          // bytes

	observedTileTTL = time.Hour
	forecastTileTTL = 30 * time.Minute // forecasts are revised
	maxCachedTiles  = 1000
)

// ============================================================================
// Errors
// ============================================================================

var (
	// ErrTileNotFound indicates the requested tile does not exist.
	ErrTileNotFound = errors.New("tile not found")

	// ErrAccessBlocked indicates BOM's automated access detection was triggered.
	ErrAccessBlocked = errors.New("access blocked by automated detection")

	// ErrTimeout indicates the request timed out.
	ErrTimeout = errors.New("request timed out")

	// ErrInvalidLayer indicates an unknown or unsupported layer.
	ErrInvalidLayer = errors.New("invalid layer")

	// ErrInvalidZoom indicates a zoom level outside the valid range.
	ErrInvalidZoom = errors.New("invalid zoom level")

	// ErrServerError indicates a server-side error (5xx).
	ErrServerError = errors.New("server error")

	// ErrBadRequest indicates an invalid request (4xx except 403/404).
	ErrBadRequest = errors.New("bad request")
)

// ============================================================================
// Layer IDs
// ============================================================================

// LayerID identifies a WMTS layer.
type LayerID string

const (
	// Observed rain layers (TileMatrixSetBoM)
	LayerRainRate         LayerID = "atm_surf_air_precip_rate_1hr_total_mm_h"
	LayerReflectivity     LayerID = "atm_surf_air_precip_reflectivity_dbz"
	LayerAccumulation1hr  LayerID = "atm_surf_air_precip_accumulation_1hr_total_mm"
	LayerAccumulation24hr LayerID = "atm_surf_air_precip_accumulation_24hr_total_mm"

	// Forecast rain layers (TileMatrixSetADFD)
	LayerForecastRain50pct      LayerID = "atm_surf_air_precip_exceeding_50percentchance_total_mm_3hourly"
	LayerForecastRain50pctDaily LayerID = "atm_surf_air_precip_exceeding_50percentchance_total_mm_daily"
	LayerForecastRain25pct      LayerID = "atm_surf_air_precip_exceeding_25percentchance_total_mm_3hourly"
	LayerForecastRainChance     LayerID = "atm_surf_air_precip_any_probability_percent_3hourly"

	// Wind layers (TileMatrixSetADFD)
	LayerWindSpeed     LayerID = "atm_surf_air_wind_speed_10m_avg_kmh_3hourly"
	LayerWindSpeedKt   LayerID = "atm_surf_air_wind_speed_10m_avg_kt_3hourly"
	LayerWindDirection LayerID = "atm_surf_air_wind_dirn_10m_deg_t_3hourly"

	// Wave layers (TileMatrixSetADFD)
	LayerWaveTotalHeight LayerID = "ocn_surf_water_wave_total_height_m_3hourly"
	LayerSwell1Height    LayerID = "ocn_surf_water_swell_1st_height_m_3hourly"
	LayerSwell1Direction LayerID = "ocn_surf_water_swell_1st_dirn_deg_t_3hourly"
)

// ============================================================================
// Tile Matrix Sets
// ============================================================================

// TileMatrixSetID identifies a tile matrix set.
type TileMatrixSetID string

const (
	// TileMatrixSetBoM is used for observed radar layers.
	// BOM's custom tile grid offset from standard Web Mercator.
	TileMatrixSetBoM TileMatrixSetID = "GoogleMapsCompatible_BoM"

	// TileMatrixSetADFD is used for forecast layers.
	// Australian Digital Forecast Database tile grid.
	TileMatrixSetADFD TileMatrixSetID = "GoogleMapsCompatible_BoM_ADFD"
)

// ============================================================================
// Time Modes
// ============================================================================

// TimeMode indicates whether a layer shows past or future times.
type TimeMode string

const (
	// TimeModePast indicates observed data (radar, rain rate).
	TimeModePast TimeMode = "past"

	// TimeModeForecast indicates predicted data (forecast models).
	TimeModeForecast TimeMode = "forecast"
)

// ============================================================================
// Layer Information
// ============================================================================

// WMTSLayerInfo contains metadata about a WMTS layer.
type WMTSLayerInfo struct {
	// ID is the WMTS layer identifier.
	ID LayerID

	// Name is a human-readable name.
	Name string

	// Category groups related layers (Observed rain, Forecast, Wind, etc).
	Category string

	// Unit is the measurement unit (mm/h, dBZ, km/h, etc).
	Unit string

	// TileMatrixSet is the tile grid this layer uses.
	TileMatrixSet TileMatrixSetID

	// TimeMode indicates past or forecast data.
	TimeMode TimeMode

	// StepMinutes is the typical time between frames (5 for radar, 180 for 3-hourly forecasts).
	StepMinutes int

	// LegendType indicates how the color scale should be rendered.
	LegendType string // "rainRadar" or "numerical"

	// Key is the layer's colour key, lowest first. Nil for directions.
	Key []ColourBand

	// LagMinutes is how long after its time an observed frame comes out.
	LagMinutes int

	// AnchorHour is the hour, in UTC, of daily frames.
	AnchorHour int

	// Frames is how many are there to be had: for a forecast, from now until
	// the end of the shortest one the Bureau publishes.
	Frames int
}

// GetLayerInfo returns metadata for a layer.
// Returns ErrInvalidLayer if the layer ID is unknown.
func GetLayerInfo(layer LayerID) (WMTSLayerInfo, error) {
	for _, info := range wmtsLayers {
		if info.ID == layer {
			return info, nil
		}
	}
	return WMTSLayerInfo{}, fmt.Errorf("%w: %q", ErrInvalidLayer, layer)
}

// ============================================================================
// Tile Matrix Offsets
// ============================================================================

// TileMatrixOffset describes the offset of BOM's tile grid from standard Web Mercator.
type TileMatrixOffset struct {
	// XOffset is the column offset for this zoom level, within the Bureau's
	// own numbering. That starts from 0 at every level, so this is 0. For
	// standard tile numbers, see WorldCol.
	XOffset int

	// YOffset is the row offset for this zoom level, also 0.
	YOffset int

	// WorldCol and WorldRow are the standard web map tile nearest to the
	// Bureau's column 0, row 0. Take them from a standard tile's x and y to get
	// the Bureau's column and row.
	WorldCol, WorldRow int

	// Width is the number of columns in the grid at this zoom.
	Width int

	// Height is the number of rows in the grid at this zoom.
	Height int

	// XShiftPx is how far right of that standard tile the Bureau's is, to the
	// nearest pixel. TileMatrices has the exact position.
	XShiftPx int

	// YShiftPx is how far down it is. Negative is up.
	YShiftPx int
}

// GetTileMatrixOffset returns the tile matrix offset for a given zoom level.
// Returns nil if the zoom level is invalid.
func GetTileMatrixOffset(set TileMatrixSetID, zoom int) *TileMatrixOffset {
	levels := tileMatrices[set]
	if zoom < 0 || zoom >= len(levels) {
		return nil
	}
	const halfWorld = math.Pi * 6378137 // metres, from the middle of the map to its edge
	level := levels[zoom]
	tile := 2 * halfWorld / math.Exp2(float64(zoom))
	x, y := (level.Left+halfWorld)/tile, (halfWorld-level.Top)/tile // in tiles
	col, row := math.Round(x), math.Round(y)
	return &TileMatrixOffset{
		WorldCol: int(col), WorldRow: int(row),
		Width: level.Width, Height: level.Height,
		XShiftPx: int(math.Round(256 * (x - col))), YShiftPx: int(math.Round(256 * (y - row))),
	}
}

// ============================================================================
// WMTS Client
// ============================================================================

// WMTSConfig configures a WMTS client.
type WMTSConfig struct {
	// BaseURL is the WMTS service endpoint, such as DefaultWMTS.
	BaseURL string

	// HTTPClient is an optional custom HTTP client.
	HTTPClient *http.Client

	// Cache is an optional tile cache.
	Cache *WMTSCache

	// UserAgent is sent in requests. The default is "bomradar".
	UserAgent string

	// Origin is sent as the Origin header, if set: the web site that the
	// requests are for.
	Origin string
}

// WMTSClient fetches tiles from a WMTS service.
type WMTSClient struct {
	baseURL    string
	httpClient *http.Client
	cache      *WMTSCache
	userAgent  string
	origin     string
}

// NewWMTSClient creates a new WMTS client with the given configuration.
func NewWMTSClient(config WMTSConfig) *WMTSClient {
	c := &WMTSClient{
		baseURL: config.BaseURL, httpClient: config.HTTPClient, cache: config.Cache,
		userAgent: config.UserAgent, origin: config.Origin,
	}
	if c.httpClient == nil {
		c.httpClient = &http.Client{}
	}
	if c.cache == nil {
		c.cache = NewWMTCache()
	}
	if c.userAgent == "" {
		c.userAgent = "bomradar"
	}
	return c
}

// WMTSTileRequest represents a tile request.
type WMTSTileRequest struct {
	// Layer is the WMTS layer identifier.
	Layer LayerID

	// TileMatrixSet is the tile grid identifier. Empty for the layer's own.
	TileMatrixSet TileMatrixSetID

	// Zoom is the tile matrix level (zoom).
	Zoom int

	// Row is the tile row (TILEROW).
	Row int

	// Col is the tile column (TILECOL).
	Col int

	// Time is the timestamp for the tile.
	Time time.Time

	// Timeout is the request timeout. 0 for the usual one.
	Timeout time.Duration

	// BaseURL overrides the client's base URL (optional).
	BaseURL string
}

// WMTSTile is a retrieved tile.
type WMTSTile struct {
	// Data is the tile image bytes (PNG).
	Data []byte

	// ContentType is the MIME type.
	ContentType string

	// Time is the timestamp this tile represents.
	Time time.Time

	// Expires is when the tile should be refreshed.
	Expires time.Time
}

// GetTile fetches a single tile from the WMTS service. Nobody may change what it
// returns, as others may get the same one from the cache.
func (c *WMTSClient) GetTile(ctx context.Context, req WMTSTileRequest) (*WMTSTile, error) {
	info, err := GetLayerInfo(req.Layer)
	if err != nil {
		return nil, err
	}
	if req.TileMatrixSet == "" {
		req.TileMatrixSet = info.TileMatrixSet
	}
	if req.TileMatrixSet != info.TileMatrixSet {
		return nil, fmt.Errorf("%w: layer %s has no tiles on grid %q", ErrBadRequest, req.Layer, req.TileMatrixSet)
	}
	if req.Zoom < minWMTSZoom || req.Zoom > maxWMTSZoom {
		return nil, fmt.Errorf("%w: %d is not from %d to %d", ErrInvalidZoom, req.Zoom, minWMTSZoom, maxWMTSZoom)
	}
	// Beyond the levels known about, only the service can say.
	grid := GetTileMatrixOffset(req.TileMatrixSet, req.Zoom)
	if req.Row < 0 || req.Col < 0 || grid != nil && (req.Row >= grid.Height || req.Col >= grid.Width) {
		return nil, fmt.Errorf("%w: row %d, column %d is off the grid at zoom %d", ErrTileNotFound, req.Row, req.Col, req.Zoom)
	}

	if req.BaseURL == "" {
		req.BaseURL = c.baseURL
	}
	key := WMTSCacheKey{
		Layer: req.Layer, TileMatrixSet: req.TileMatrixSet, Zoom: req.Zoom, Row: req.Row, Col: req.Col,
		Time: req.Time.Unix(), BaseURL: req.BaseURL,
	}
	if tile := c.cache.Get(key, time.Now()); tile != nil {
		return tile, nil
	}

	u := BuildWMTSURL(req.BaseURL, req)
	if u == nil {
		return nil, fmt.Errorf("%w: address %q", ErrBadRequest, req.BaseURL)
	}
	data, contentType, err := c.get(ctx, u, "image/png", req.Timeout)
	if err != nil {
		return nil, fmt.Errorf("fetching a tile of %s: %w", req.Layer, err)
	}
	if !completePNG(data) {
		return nil, fmt.Errorf("fetching a tile of %s: %w: the reply is not a complete image", req.Layer, ErrServerError)
	}
	ttl := observedTileTTL
	if info.TimeMode == TimeModeForecast {
		ttl = forecastTileTTL
	}
	tile := &WMTSTile{Data: data, ContentType: contentType, Time: req.Time, Expires: time.Now().Add(ttl)}
	c.cache.Set(key, tile, tile.Expires)
	return tile, nil
}

// get fetches an address and returns the reply and its type.
func (c *WMTSClient) get(ctx context.Context, u *url.URL, accept string, timeout time.Duration) ([]byte, string, error) {
	if timeout <= 0 {
		timeout = wmtsTimeout
	}
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(limited, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", c.userAgent)
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}

	failed := func(err error) ([]byte, string, error) {
		var timed interface{ Timeout() bool }
		if ctx.Err() == nil && errors.As(err, &timed) && timed.Timeout() {
			return nil, "", fmt.Errorf("%w: %w", ErrTimeout, err)
		}
		return nil, "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return failed(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWMTSReply))
	if err != nil {
		return failed(err)
	}
	// The Bureau's refusal is a web page, which may come with any status.
	if resp.StatusCode != http.StatusOK || saysBlocked(string(body)) {
		return nil, "", classifyWMTSError(resp.StatusCode, string(body))
	}
	return body, resp.Header.Get("Content-Type"), nil
}

// TimestampDiscoveryRequest configures timestamp discovery.
type TimestampDiscoveryRequest struct {
	// Layer is the layer to probe.
	Layer LayerID

	// TileMatrixSet is the tile grid.
	TileMatrixSet TileMatrixSetID

	// Start is the earliest time to check.
	Start time.Time

	// End is the latest time to check.
	End time.Time

	// Step is the interval between timestamps to probe.
	Step time.Duration

	// MaxConcurrency limits concurrent probes. At least one is made at a time.
	MaxConcurrency int
}

// DiscoverTimestamps finds available timestamps by probing tiles, and returns
// them oldest first. It stops at the first reply that is neither a tile nor the
// lack of one, so as not to keep asking a service that is down or says no.
func (c *WMTSClient) DiscoverTimestamps(ctx context.Context, req TimestampDiscoveryRequest) ([]time.Time, error) {
	if req.Step <= 0 {
		return nil, fmt.Errorf("%w: the step between timestamps is %v", ErrBadRequest, req.Step)
	}
	var times []time.Time
	for t := req.Start; !t.After(req.End); t = t.Add(req.Step) {
		times = append(times, t)
	}

	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var (
		wg    sync.WaitGroup
		slots = make(chan struct{}, max(req.MaxConcurrency, 1))
		found = make([]bool, len(times))
	)
	for i, t := range times {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			// At this zoom one tile has the whole country.
			_, err := c.GetTile(ctx, WMTSTileRequest{
				Layer: req.Layer, TileMatrixSet: req.TileMatrixSet, Zoom: minWMTSZoom, Time: t,
			})
			switch {
			case err == nil:
				found[i] = true
			case !errors.Is(err, ErrTileNotFound):
				stop(err)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	var available []time.Time
	for i, t := range times {
		if found[i] {
			available = append(available, t)
		}
	}
	return available, nil
}

// ============================================================================
// URL Construction
// ============================================================================

// BuildWMTSURL constructs a WMTS GetTile URL for the given request.
// Returns nil if baseURL is not an address.
func BuildWMTSURL(baseURL string, req WMTSTileRequest) *url.URL {
	u, err := url.Parse(strings.TrimSuffix(baseURL, "/"))
	if err != nil {
		return nil
	}
	u.Path += wmtsPath
	// Start with existing query params from the base URL
	query := u.Query()
	query.Set("SERVICE", "WMTS")
	query.Set("REQUEST", "GetTile")
	query.Set("VERSION", "1.0.0")
	query.Set("LAYER", string(req.Layer))
	query.Set("STYLE", "default")
	query.Set("FORMAT", "image/png")
	query.Set("TILEMATRIXSET", string(req.TileMatrixSet))
	query.Set("TILEMATRIX", strconv.Itoa(req.Zoom))
	query.Set("TILEROW", strconv.Itoa(req.Row))
	query.Set("TILECOL", strconv.Itoa(req.Col))
	query.Set("time", req.Time.UTC().Format("2006-01-02T15:04:05Z"))
	u.RawQuery = query.Encode()
	return u
}

// ============================================================================
// Cache
// ============================================================================

// WMTSCacheKey identifies a cached tile.
type WMTSCacheKey struct {
	Layer         LayerID
	TileMatrixSet TileMatrixSetID
	Zoom          int
	Row           int
	Col           int

	// Time is the frame's, in seconds since 1970. Without it every frame of a
	// loop would be the same one.
	Time int64

	// BaseURL is where the tile came from.
	BaseURL string
}

// WMTSCache is a thread-safe tile cache. It holds up to maxCachedTiles.
type WMTSCache struct {
	mu      sync.Mutex
	entries map[WMTSCacheKey]*cacheEntry
}

type cacheEntry struct {
	tile    *WMTSTile
	expires time.Time
}

// NewWMTCache creates a new tile cache.
func NewWMTCache() *WMTSCache {
	return &WMTSCache{
		entries: make(map[WMTSCacheKey]*cacheEntry),
	}
}

// Get retrieves a cached tile if not expired.
func (c *WMTSCache) Get(key WMTSCacheKey, now time.Time) *WMTSTile {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil {
		return nil
	}
	if !now.Before(entry.expires) {
		delete(c.entries, key)
		return nil
	}
	return entry.tile
}

// Set stores a tile with an expiry time.
func (c *WMTSCache) Set(key WMTSCacheKey, tile *WMTSTile, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; !ok && len(c.entries) >= maxCachedTiles {
		// Make room by dropping the one that has the least time left.
		var oldest WMTSCacheKey
		var soonest time.Time
		for k, e := range c.entries {
			if soonest.IsZero() || e.expires.Before(soonest) {
				oldest, soonest = k, e.expires
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[key] = &cacheEntry{tile, expires}
}

// ============================================================================
// Observations
// ============================================================================

// Bounds represents a geographic bounding box.
type Bounds struct {
	MinLat, MaxLat float64
	MinLon, MaxLon float64
}

// ObservationsRequest configures an observations fetch.
type ObservationsRequest struct {
	// Bounds limits stations returned.
	Bounds Bounds

	// Timeout is the request timeout.
	Timeout time.Duration
}

// contains reports whether a place is within the box.
func (b Bounds) contains(lat, lon float64) bool {
	return lat >= b.MinLat && lat <= b.MaxLat && lon >= b.MinLon && lon <= b.MaxLon
}

// GetObservations fetches weather observations for a geographic area.
//
// The address and the form of the reply are those of bomtest's stand-in. The
// Bureau does not document its own, so they are not known to be right.
// Client.Observations has the same from the FTP server.
func (c *WMTSClient) GetObservations(ctx context.Context, req ObservationsRequest) ([]Observation, error) {
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadRequest, err)
	}
	body, _, err := c.get(ctx, base.ResolveReference(&url.URL{Path: "/apikey/v1/observations"}), "application/json", req.Timeout)
	if err != nil {
		return nil, fmt.Errorf("fetching observations: %w", err)
	}
	var reply struct {
		Observations []Observation `json:"observations"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, fmt.Errorf("observations: %w", err)
	}
	var out []Observation
	for _, o := range reply.Observations {
		if !req.Bounds.contains(o.Lat, o.Lon) {
			continue
		}
		o.Name, o.WindDir = printable(o.Name), printable(o.WindDir)
		out = append(out, o)
	}
	return out, nil
}

// ============================================================================
// Error Classification
// ============================================================================

// classifyWMTSError converts HTTP status codes to typed errors.
func classifyWMTSError(statusCode int, body string) error {
	switch {
	// Seen from the real service with status 404, so this goes first.
	case saysBlocked(body), statusCode == http.StatusForbidden:
		return ErrAccessBlocked
	case statusCode == http.StatusNotFound:
		return ErrTileNotFound
	case statusCode >= 400 && statusCode < 500:
		return fmt.Errorf("%w: HTTP status %d", ErrBadRequest, statusCode)
	default:
		return fmt.Errorf("%w: HTTP status %d", ErrServerError, statusCode)
	}
}

// saysBlocked recognises the page the Bureau gives to programs: "Your access is
// blocked due to the detection of a potential automated access request."
func saysBlocked(body string) bool {
	return strings.Contains(body, "automated access")
}
