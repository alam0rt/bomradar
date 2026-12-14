package bom

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Observation is the latest report from a weather station. Measurements the
// station did not report are nil.
type Observation struct {
	Name     string    `json:"name"`
	Lat      float64   `json:"lat"`
	Lon      float64   `json:"lon"`
	Time     time.Time `json:"time"`
	Temp     *float64  `json:"temp_c"`
	Apparent *float64  `json:"apparent_temp_c"`
	DewPoint *float64  `json:"dew_point_c"`
	Humidity *float64  `json:"humidity_pct"`
	WindDir  string    `json:"wind_dir,omitempty"` // compass point, or "CALM"
	WindDeg  *float64  `json:"wind_dir_deg"`
	Wind     *float64  `json:"wind_kmh"`
	Gust     *float64  `json:"gust_kmh"`
	Rain     *float64  `json:"rain_since_9am_mm"`

	// Position relative to the radar view it was requested for.
	Km float64 `json:"distance_km"`
	X  float64 `json:"x"` // image coordinates
	Y  float64 `json:"y"`
}

// obsFile is a state observations product and the area its stations cover.
// Antarctic and far offshore stations are left out of the areas.
type obsFile struct {
	name                     string
	south, north, west, east float64
}

var obsFiles = []obsFile{
	{"IDN60920.xml", -37.4, -28.1, 140.9, 168.0},
	{"IDV60920.xml", -39.3, -33.9, 140.9, 150.0},
	{"IDQ60920.xml", -29.2, -10.0, 138.0, 155.6},
	{"IDS60920.xml", -38.1, -26.0, 129.0, 141.0},
	{"IDW60920.xml", -35.2, -13.5, 112.9, 129.1},
	{"IDT60920.xml", -43.8, -39.4, 143.7, 148.6},
	{"IDD60920.xml", -26.1, -10.9, 129.0, 138.1},
}

// obsFilesFor returns the files with stations that could be in view.
func (p Product) obsFilesFor() []string {
	dLat := float64(p.RangeKm) / kmPerDeg
	dLon := dLat / math.Cos((math.Abs(p.Lat)+dLat)*math.Pi/180)
	var names []string
	for _, f := range obsFiles {
		if p.Lat+dLat >= f.south && p.Lat-dLat <= f.north && p.Lon+dLon >= f.west && p.Lon-dLon <= f.east {
			names = append(names, f.name)
		}
	}
	return names
}

func parseObservations(data []byte) ([]Observation, error) {
	var doc struct {
		Stations []struct {
			Name        string  `xml:"stn-name,attr"`
			Description string  `xml:"description,attr"`
			Lat         float64 `xml:"lat,attr"`
			Lon         float64 `xml:"lon,attr"`
			Periods     []struct {
				Time     string `xml:"time-utc,attr"`
				Elements []struct {
					Type  string `xml:"type,attr"`
					Value string `xml:",chardata"`
				} `xml:"level>element"`
			} `xml:"period"`
		} `xml:"observations>station"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("observations: %w", err)
	}

	var out []Observation
	for _, s := range doc.Stations {
		if len(s.Periods) == 0 {
			continue
		}
		period := s.Periods[0]
		o := Observation{Name: printable(s.Description), Lat: s.Lat, Lon: s.Lon}
		if o.Name == "" {
			o.Name = printable(s.Name)
		}
		var err error
		if o.Time, err = time.Parse(time.RFC3339, period.Time); err != nil {
			continue
		}
		for _, e := range period.Elements {
			switch e.Type {
			case "air_temperature":
				o.Temp = number(e.Value)
			case "apparent_temp":
				o.Apparent = number(e.Value)
			case "dew_point":
				o.DewPoint = number(e.Value)
			case "rel-humidity":
				o.Humidity = number(e.Value)
			case "wind_dir":
				o.WindDir = printable(e.Value)
			case "wind_dir_deg":
				o.WindDeg = number(e.Value)
			case "wind_spd_kmh":
				o.Wind = number(e.Value)
			case "gust_kmh":
				o.Gust = number(e.Value)
			case "rainfall":
				o.Rain = number(e.Value)
			}
		}
		out = append(out, o)
	}
	return out, nil
}

func number(s string) *float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// printable drops control characters. This text arrives over plain FTP and is
// written to terminals, where an escape sequence could do harm.
func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
}
