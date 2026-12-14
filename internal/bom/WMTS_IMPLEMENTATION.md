# WMTS Data Source - Implementation Plan

## Overview

This document describes the test suite and implementation plan for adding BOM's WMTS (Web Map Tile Service) API as a modern data source alongside the legacy FTP client.

## Architecture

```
┌─────────────────────────────────────────────────────────────────────┐
│                         bomradar server                              │
├─────────────────────────────────────────────────────────────────────┤
│  FTP Client (legacy)              │  WMTS Client (new)               │
│  - Per-radar products             │  - National mosaic               │
│  - Range-specific images          │  - Forecast layers               │
│  - RadidScan PNGs                 │  - Wind/wave/UV layers           │
│  - FTP connection pool            │  - HTTP client with caching      │
├────────────────────────────────────┴──────────────────────────────────┤
│  internal/bom                                                       │
│  ├── client.go (FTP)        → wmts.go (WMTS)                         │
│  ├── cache.go               → wmts.go (WMTSCache)                     │
│  ├── ftp.go                 → (HTTP client built-in)                  │
│  └── obs.go                 → wmts.go (GetObservations)              │
└───────────────────────────────────────────────────────────────────────┘
```

## New Files

### `internal/bom/wmts.go`
Core WMTS client implementation with:
- **Types**: `LayerID`, `TileMatrixSetID`, `TimeMode`, `WMTSTile`
- **Client**: `WMTSClient` with `GetTile()`, `DiscoverTimestamps()`, `GetObservations()`
- **Cache**: `WMTSCache` for tile caching
- **URL Builder**: `BuildWMTSURL()` for WMTS GetTile requests
- **Tile Matrix**: `GetTileMatrixOffset()` for BOM's non-standard grid

### `internal/bom/bomtest/wmts.go`
Test helper providing mock WMTS server:
- `WMTSServer()` - HTTP test server
- `WMTSHandlers.TileHandler()` - Serves tiles for specified timestamps
- `WMTSHandlers.BlockedHandler()` - Simulates BOM's automated access detection
- `WMTSHandlers.SlowHandler()` - Simulates timeouts
- `ObservationsHandler()` - Mock observations API

### `internal/bom/wmts_test.go`
Comprehensive test suite covering:

## Test Coverage

### 1. Tile Retrieval Tests
| Test | Purpose |
|------|---------|
| `TestWMTSGetTile` | Basic tile fetch with valid PNG response |
| `TestWMTSGetTile_NotFound` | 404 handling for missing tiles |
| `TestWMTSGetTile_Blocked` | BOM's automated access detection (403) |
| `TestWMTSGetTile_Timeout` | Request timeout handling |
| `TestWMTSGetTile_Caching` | Tile cache hits and misses |
| `TestWMTSGetTile_InvalidLayer` | Unknown layer error |
| `TestWMTSGetTile_InvalidZoom` | Zoom range validation |

### 2. Timestamp Discovery Tests
| Test | Purpose |
|------|---------|
| `TestWMTSDiscoverTimestamps` | Probing for available timestamps |
| `TestWMTSDiscoverTimestamps_EmptyResult` | No tiles available scenario |

### 3. Layer Configuration Tests
| Test | Purpose |
|------|---------|
| `TestWMTSLayerConfig` | Layer metadata and tile matrix set mapping |

### 4. Tile Matrix Tests
| Test | Purpose |
|------|---------|
| `TestWMTSTileMatrixOffset` | BOM's offset tile grid handling |
| `TestWMTSTileMatrix_InvalidZoom` | Bounds checking |

### 5. URL Construction Tests
| Test | Purpose |
|------|---------|
| `TestWMTSBuildURL` | WMTS GetTile URL parameters |

### 6. Cache Tests
| Test | Purpose |
|------|---------|
| `TestWMTSCache_Expiry` | Cache entry TTL enforcement |
| `TestWMTSCache_Concurrency` | Thread-safe access |

### 7. Observations Tests
| Test | Purpose |
|------|---------|
| `TestWMTSObservations` | JSON observations API |
| `TestWMTSObservations_NoStations` | Empty result handling |

### 8. Error Handling Tests
| Test | Purpose |
|------|---------|
| `TestWMTSErrorTypes` | Error classification from HTTP status |

### 9. Integration-Style Tests
| Test | Purpose |
|------|---------|
| `TestWMTSRealScenario_RainLoop` | Fetching animation sequence |
| `TestWMTSRealScenario_MultiLayer` | Multiple layer types |

## Layer Registry

### Observed Layers (TileMatrixSetBoM)
| Layer ID | WMTS Layer Name | Category |
|----------|-----------------|----------|
| `LayerRainRate` | `atm_surf_air_precip_rate_1hr_total_mm_h` | Observed rain |
| `LayerReflectivity` | `atm_surf_air_precip_reflectivity_dbz` | Observed rain |
| `LayerAccumulation1hr` | `atm_surf_air_precip_accumulation_1hr_total_mm` | Observed rain |
| `LayerAccumulation24hr` | `atm_surf_air_precip_accumulation_24hr_total_mm` | Observed rain |

### Forecast Layers (TileMatrixSetADFD)
| Layer ID | WMTS Layer Name | Category |
|----------|-----------------|----------|
| `LayerForecastRain50pct` | `atm_surf_air_precip_exceeding_50percentchance_total_mm_3hourly` | Rain forecast |
| `LayerForecastRain25pct` | `atm_surf_air_precip_exceeding_25percentchance_total_mm_3hourly` | Rain forecast |
| `LayerForecastRainChance` | `atm_surf_air_precip_any_probability_percent_3hourly` | Rain forecast |
| `LayerWindSpeed` | `atm_surf_air_wind_speed_10m_avg_kmh_3hourly` | Wind |
| `LayerWindDirection` | `atm_surf_air_wind_dirn_10m_deg_t_3hourly` | Wind |
| `LayerWaveTotalHeight` | `ocn_surf_water_wave_total_height_m_3hourly` | Waves |

## Tile Matrix Sets

BOM uses **non-standard Web Mercator tile grids** that are offset from the standard XYZ tile scheme:

### GoogleMapsCompatible_BoM (Observed)
| Zoom | Top-Left X | Top-Left Y | Width | Height |
|------|------------|------------|-------|--------|
| 0 | 11584952 | 34168990 | 1 | 1 |
| 4 | 11584952 | 1608039 | 3 | 3 |
| 8 | 11584952 | -740105 | 43 | 33 |

### GoogleMapsCompatible_BoM_ADFD (Forecast)
| Zoom | Top-Left X | Top-Left Y | Width | Height |
|------|------------|------------|-------|--------|
| 8 | 12462758 | -772622 | 31 | 31 |

The implementation must translate standard tile requests to BOM's offset coordinates.

## WMTS URL Format

```
GET {baseURL}/mapping/timeseries/wmts
  ?SERVICE=WMTS
  &REQUEST=GetTile
  &VERSION=1.0.0
  &LAYER={layerID}
  &STYLE=default
  &FORMAT=image/png
  &TILEMATRIXSET={tileMatrixSet}
  &TILEMATRIX={zoom}
  &TILEROW={row}
  &TILECOL={col}
  &time={timestamp}
```

Example:
```
https://api.bom.gov.au/apikey/v1/mapping/timeseries/wmts
  ?SERVICE=WMTS&REQUEST=GetTile&VERSION=1.0.0
  &LAYER=atm_surf_air_precip_rate_1hr_total_mm_h
  &STYLE=default&FORMAT=image/png
  &TILEMATRIXSET=GoogleMapsCompatible_BoM
  &TILEMATRIX=8&TILEROW=12&TILECOL=25
  &time=2026-12-15T10:30:00Z
```

## Implementation Order

1. **Phase 1: Core Client**
   - [ ] `NewWMTSClient()` with default HTTP client
   - [ ] `BuildWMTSURL()` URL construction
   - [ ] `GetTile()` basic tile retrieval
   - [ ] Error classification (`classifyWMTSError`)

2. **Phase 2: Tile Matrix**
   - [ ] `TileMatrixOffset` constants for both tile matrix sets
   - [ ] `GetTileMatrixOffset()` lookup
   - [ ] Tile coordinate transformation

3. **Phase 3: Caching**
   - [ ] `WMTSCache` implementation
   - [ ] Cache key structure
   - [ ] TTL-based expiry

4. **Phase 4: Layer Registry**
   - [ ] `WMTSLayerInfo` constants for all layers
   - [ ] `GetLayerInfo()` lookup
   - [ ] Layer validation

5. **Phase 5: Timestamp Discovery**
   - [ ] `DiscoverTimestamps()` via tile probing
   - [ ] Concurrent timestamp checking
   - [ ] Timestamp generation for forecasts

6. **Phase 6: Observations**
   - [ ] `GetObservations()` JSON API client
   - [ ] Bounds filtering

7. **Phase 7: Server Integration**
   - [ ] HTTP endpoints for WMTS proxy
   - [ ] Fallback to FTP when blocked
   - [ ] Feature flag for WMTS/FTP selection

## BOM Server Blocking

**Critical**: BOM detects and blocks server-side automated access to `api.bom.gov.au`.

### Mitigation Strategies

1. **Browser-Direct Fetch**: Let browsers request tiles directly with `Origin`/`Referer` headers
2. **FTP Fallback**: Use FTP client when WMTS returns 403
3. **Registered User**: Contact BOM for API access (paid service)

### Testing the Blocked Response

The test helper `WMTSHandlers.BlockedHandler()` simulates this response:
```go
<body><p>Your access is blocked due to the detection of a potential automated access request.</p></body>
```

Tests should verify `ErrAccessBlocked` is returned and fallback logic works.

## References

- **BOM Radar Card** (GitHub): https://github.com/AshtonAU/bom-radar-card
- **BOM GIS2Web User Guide**: https://reg.bom.gov.au/catalogue/Bureau_of_Meteorology_Evaluation_Account_GIS2Web_Service_user_guide.pdf
- **BOM Spatial Data User Guide**: https://www.bom.gov.au/catalogue/Bureau_of_Meteorology_spatial_data_user_guide.pdf
