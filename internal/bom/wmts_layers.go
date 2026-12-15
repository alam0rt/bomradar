package bom

import (
	"slices"
	"time"
)

// The Bureau's national map layers, and the grids their tiles are on.
//
// What is here was worked out, and checked against the Bureau's service, by
// https://github.com/AshtonAU/bom-radar-card, whose licence is in
// bom-radar-card-LICENSE.txt. The Bureau does not document any of it.

// ColourBand is an entry in a layer's colour key.
type ColourBand struct {
	Label  string `json:"label"`  // like "2 - 3", in the layer's unit
	Colour string `json:"colour"` // like "#b4b4ff"
}

const (
	everyFiveMinutes = 5
	everyThreeHours  = 3 * 60
	everyDay         = 24 * 60
)

// wmtsLayers are in the order to list them.
var wmtsLayers = []WMTSLayerInfo{
	observed(LayerRainRate, "Rain rate", "mm/h", 5, rainRateKey),
	observed(LayerReflectivity, "Reflectivity", "dBZ", 10, reflectivityKey),
	observed(LayerAccumulation1hr, "Rain in an hour", "mm", 5, hourTotalKey),
	{
		ID: LayerAccumulation24hr, Name: "Rain in 24 hours", Category: "Observed rain", Unit: "mm",
		TileMatrixSet: TileMatrixSetBoM, TimeMode: TimeModePast,
		StepMinutes: everyDay, AnchorHour: 9, Frames: 7, LegendType: "numerical", Key: dayTotalKey,
	},

	forecast(LayerForecastRainChance, "Chance of any rain in 3 hours", "Rain forecast", "%", 138, chanceKey),
	forecast(LayerForecastRain50pct, "Rain in 3 hours, 50% chance of at least", "Rain forecast", "mm", 138, forecast3HourKey),
	forecast(LayerForecastRain25pct, "Rain in 3 hours, 25% chance of at least", "Rain forecast", "mm", 138, forecast3HourKey),
	{
		ID: LayerForecastRain50pctDaily, Name: "Rain in a day, 50% chance of at least", Category: "Rain forecast", Unit: "mm",
		TileMatrixSet: TileMatrixSetADFD, TimeMode: TimeModeForecast,
		StepMinutes: everyDay, AnchorHour: 15, Frames: 7, LegendType: "numerical", Key: forecastDayKey,
	},

	forecast(LayerWindSpeed, "Wind speed", "Wind forecast", "km/h", 138, windKmhKey),
	forecast(LayerWindSpeedKt, "Wind speed in knots", "Wind forecast", "kt", 138, windKnotsKey),
	forecast(LayerWindDirection, "Wind direction", "Wind forecast", "°", 138, nil),

	forecast(LayerWaveTotalHeight, "Wave height", "Wave forecast", "m", 66, waveKey),
	forecast(LayerSwell1Height, "Main swell height", "Wave forecast", "m", 66, waveKey),
	forecast(LayerSwell1Direction, "Main swell direction", "Wave forecast", "°", 66, nil),
}

func observed(id LayerID, name, unit string, lagMinutes int, key []ColourBand) WMTSLayerInfo {
	legend := "numerical"
	if unit != "mm" {
		legend = "rainRadar"
	}
	return WMTSLayerInfo{
		ID: id, Name: name, Category: "Observed rain", Unit: unit,
		TileMatrixSet: TileMatrixSetBoM, TimeMode: TimeModePast,
		StepMinutes: everyFiveMinutes, LagMinutes: lagMinutes, Frames: 9, LegendType: legend, Key: key,
	}
}

func forecast(id LayerID, name, category, unit string, horizonHours int, key []ColourBand) WMTSLayerInfo {
	return WMTSLayerInfo{
		ID: id, Name: name, Category: category, Unit: unit,
		TileMatrixSet: TileMatrixSetADFD, TimeMode: TimeModeForecast,
		StepMinutes: everyThreeHours, Frames: horizonHours*60/everyThreeHours + 1, LegendType: "numerical", Key: key,
	}
}

// WMTSLayers returns every layer, in the order to list them.
func WMTSLayers() []WMTSLayerInfo { return slices.Clone(wmtsLayers) }

// Times returns the frames the Bureau should have at a given time, oldest
// first. It is worked out from how often each layer comes out: the Bureau's
// list of them cannot be read by programs, nor by other sites' pages. The
// newest observed frame can be a step late.
func (l WMTSLayerInfo) Times(now time.Time) []time.Time {
	step := time.Duration(l.StepMinutes) * time.Minute
	now = now.UTC().Add(-time.Duration(l.LagMinutes) * time.Minute)

	var first time.Time // the one nearest to now: the newest of past ones, or the current day
	if l.StepMinutes == everyDay {
		first = time.Date(now.Year(), now.Month(), now.Day(), l.AnchorHour, 0, 0, 0, time.UTC)
		if first.After(now) { // the day that has begun, whether observed or forecast
			first = first.AddDate(0, 0, -1)
		}
	} else {
		first = now.Truncate(step)
		if l.TimeMode == TimeModeForecast && first.Before(now) {
			first = first.Add(step)
		}
	}
	if l.TimeMode == TimeModePast {
		first = first.Add(-time.Duration(l.Frames-1) * step)
	}
	times := make([]time.Time, l.Frames)
	for i := range times {
		times[i] = first.Add(time.Duration(i) * step)
	}
	return times
}

// TileMatrix is one zoom level of a grid of tiles. Like the usual web map tiles
// they are 256 pixels across and 1/2^zoom of the world, but they do not start
// where those do, not even on the same lines.
type TileMatrix struct {
	// Left and Top are the outside corner of column 0, row 0, in metres on the
	// Web Mercator map (EPSG:3857).
	Left float64 `json:"left"`
	Top  float64 `json:"top"`

	Width  int `json:"width"` // in tiles
	Height int `json:"height"`
}

// TileMatrices returns a grid's levels from zoom 0 up, or nil if there is no
// such grid.
func TileMatrices(set TileMatrixSetID) []TileMatrix { return slices.Clone(tileMatrices[set]) }

var tileMatrices = map[TileMatrixSetID][]TileMatrix{
	TileMatrixSetBoM: {
		{11584952, 34168990.685578, 1, 1},
		{11584952, 14131482.342789, 1, 1},
		{11584952, 4112728.171395, 1, 1},
		{11584952, 4112728.171395, 2, 2},
		{11584952, 1608039.628546, 3, 3},
		{11584952, 355695.357122, 6, 5},
		{11584952, -270476.778591, 11, 9},
		{11584952, -583562.846447, 22, 17},
		{11584952, -740105.880375, 43, 33},
	},
	TileMatrixSetADFD: {
		{12462758.1832, 34449560.527478, 1, 1},
		{12462758.1832, 14412052.184689, 1, 1},
		{12462758.1832, 4393298.013295, 1, 1},
		{12462758.1832, -616079.072403, 1, 1},
		{12462758.1832, -616079.072403, 2, 2},
		{12462758.1832, -616079.072403, 4, 4},
		{12462758.1832, -616079.072403, 8, 8},
		{12462758.1832, -616079.072403, 16, 16},
		{12462758.1832, -772622.106331, 31, 31},
	},
}

// Colour keys. Layers of directions are arrows, and have none.
var (
	rainRateKey = []ColourBand{
		{"less than 2", "#f5f5ff"}, {"2 - 3", "#b4b4ff"}, {"3 - 5", "#7878ff"}, {"5 - 7", "#1414ff"},
		{"7 - 10", "#00d8c3"}, {"10 - 15", "#009690"}, {"15 - 25", "#006666"}, {"25 - 35", "#ffff00"},
		{"35 - 55", "#ffc800"}, {"55 - 80", "#ff9600"}, {"80 - 120", "#ff6400"}, {"120 - 180", "#ff0000"},
		{"180 - 270", "#c80000"}, {"270 - 400", "#780000"}, {"400+", "#280000"},
	}
	reflectivityKey = []ColourBand{
		{"12 - 23", "#f5f5ff"}, {"23 - 28", "#b4b4ff"}, {"28 - 31", "#7878ff"}, {"31 - 34", "#1414ff"},
		{"34 - 37", "#00d8c3"}, {"37 - 40", "#009690"}, {"40 - 43", "#006666"}, {"43 - 46", "#ffff00"},
		{"46 - 49", "#ffc800"}, {"49 - 52", "#ff9600"}, {"52 - 55", "#ff6400"}, {"55 - 58", "#ff0000"},
		{"58 - 61", "#c80000"}, {"61 - 64", "#780000"}, {"> 64", "#280000"},
	}
	hourTotalKey = []ColourBand{
		{"0.2 - 0.5", "#ffffd9"}, {"0.5 - 1", "#edf8b1"}, {"1 - 2", "#c7e9b4"}, {"2 - 3", "#8bd9c7"},
		{"3 - 5", "#65bcc6"}, {"5 - 10", "#4ca5dd"}, {"10 - 20", "#2787cd"}, {"20 - 50", "#1859aa"},
		{"50 - 100", "#022484"}, {"> 100", "#000000"},
	}
	dayTotalKey = []ColourBand{
		{"0.2 - 1", "#ffffd9"}, {"1 - 5", "#edf8b1"}, {"5 - 10", "#c7e9b4"}, {"10 - 15", "#89d6c4"},
		{"15 - 25", "#65bcc6"}, {"25 - 50", "#4ca5dd"}, {"50 - 100", "#2787cd"}, {"100 - 150", "#1859aa"},
		{"150 - 200", "#022484"}, {"> 200", "#000000"},
	}
	forecast3HourKey = []ColourBand{
		{"0 - 0.5", "#ffffd9"}, {"0.5 - 1", "#edf8b1"}, {"1 - 2", "#c7e9b4"}, {"2 - 3", "#89d6c4"},
		{"3 - 5", "#65bcc6"}, {"5 - 10", "#4ca5dd"}, {"10 - 20", "#2787cd"}, {"20 - 50", "#1859aa"},
		{"50 - 100", "#022484"}, {"> 100", "#000000"},
	}
	forecastDayKey = []ColourBand{
		{"0 - 1", "#ffffd9"}, {"1 - 5", "#edf8b1"}, {"5 - 10", "#c7e9b4"}, {"10 - 15", "#89d6c4"},
		{"15 - 25", "#65bcc6"}, {"25 - 50", "#4ca5dd"}, {"50 - 100", "#2787cd"}, {"100 - 150", "#1859aa"},
		{"150 - 200", "#022484"}, {"> 200", "#000000"},
	}
	chanceKey = []ColourBand{
		{"0 - 10", "#e5f2fa"}, {"10 - 25", "#cce6f7"}, {"25 - 50", "#99ceee"}, {"50 - 75", "#67b5e6"},
		{"75 - 90", "#349ddd"}, {"90 - 100", "#0184d5"},
	}
	windKmhKey = []ColourBand{
		{"0 - 10", "#f0e1fe"}, {"10 - 20", "#e8c9f7"}, {"20 - 30", "#dcadf3"}, {"30 - 40", "#c58ae2"},
		{"40 - 50", "#d6733d"}, {"50 - 60", "#ce5b1c"}, {"60 - 70", "#b7480c"}, {"70 - 80", "#933103"},
		{"80 - 90", "#601f01"}, {"> 90", "#361a00"},
	}
	windKnotsKey = []ColourBand{
		{"0 - 5", "#ebf8fe"}, {"5 - 10", "#cef3ff"}, {"10 - 15", "#a8edfd"}, {"15 - 20", "#79f1b2"},
		{"20 - 25", "#43e978"}, {"25 - 30", "#d2a42b"}, {"30 - 35", "#e66c3e"}, {"35 - 45", "#cb232d"},
		{"45 - 55", "#8a0000"}, {"> 55", "#420001"},
	}
	waveKey = []ColourBand{
		{"0 - 0.5", "#d1fae9"}, {"0.5 - 1", "#97f6cd"}, {"1 - 1.5", "#71edb8"}, {"1.5 - 2", "#6ec0f3"},
		{"2 - 3", "#279ee8"}, {"3 - 5", "#3169ee"}, {"5 - 8", "#8f0cc9"}, {"8 - 11", "#670286"},
		{"> 11", "#3d0143"},
	}
)
