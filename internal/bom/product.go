package bom

import (
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // radar-local times must work without system zoneinfo
)

// DefaultView is the suffix of the view shown when none is asked for.
const DefaultView = "3"

// Site is one radar.
type Site struct {
	ID       string // two or three digits, as used in product IDs
	Name     string
	FullName string
	State    string
	Lat, Lon float64
	Backup   bool
}

// Slug is the site's name as used in URLs, such as "nw-tasmania".
func (s Site) Slug() string {
	return strings.ReplaceAll(strings.ToLower(s.Name), " ", "-")
}

// Location is the radar's time zone.
func (s Site) Location() *time.Location {
	zone := map[string]string{
		"NSW": "Australia/Sydney",
		"NT":  "Australia/Darwin",
		"QLD": "Australia/Brisbane",
		"SA":  "Australia/Adelaide",
		"TAS": "Australia/Hobart",
		"VIC": "Australia/Melbourne",
		"WA":  "Australia/Perth",
	}[s.State]
	if s.Name == "Norfolk Is" {
		zone = "Pacific/Norfolk"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Kind is what the colours of a view measure.
type Kind int

const (
	Reflectivity Kind = iota
	Rainfall
	Doppler
)

// LegendFile is the image explaining the colours.
func (k Kind) LegendFile() string {
	return [...]string{"IDR.legend.0.png", "IDR.legend.1.png", "IDR.legend.2.png"}[k]
}

// View is one of the products available for a radar.
type View struct {
	Suffix  string // last character of the product ID
	Slug    string // name used in URLs
	Label   string
	Kind    Kind
	RangeKm int    // distance from the radar to the edge of the image
	layers  string // suffix of the products whose map layers it uses
}

// Views lists the products in the order the Bureau's page shows them.
var Views = []View{
	{"4", "64", "64 km", Reflectivity, 64, "4"},
	{"3", "128", "128 km", Reflectivity, 128, "3"},
	{"2", "256", "256 km", Reflectivity, 256, "2"},
	{"1", "512", "512 km composite", Reflectivity, 512, "1"},
	{"I", "doppler", "Doppler wind", Doppler, 128, "3"},
	{"A", "5min", "5 min rainfall", Rainfall, 128, "3"},
	{"B", "1hour", "1 hour rainfall", Rainfall, 128, "3"},
	{"C", "9am", "Rainfall since 9 am", Rainfall, 128, "3"},
	{"D", "24hour", "24 hour rainfall", Rainfall, 128, "3"},
}

// Product is a view from a radar, such as IDR023.
type Product struct {
	Site
	View
}

// ProductID is the Bureau's identifier, such as "IDR023".
func (p Product) ProductID() string { return "IDR" + p.Site.ID + p.Suffix }

// Title is the heading the Bureau's page uses.
func (p Product) Title() string { return p.Label + " " + p.Name + " Radar Loop" }

// LayerNames are the map overlays, from bottom to top.
var LayerNames = []string{
	"background", "topography", "waterways", // below the radar image
	"range", "roads", "rail", "wthrDistricts", "catchments", "locations",
}

// LayerFile is the image file for one of LayerNames.
func (p Product) LayerFile(layer string) string {
	return "IDR" + p.Site.ID + p.layers + "." + layer + ".png"
}

var productRe = regexp.MustCompile(`^IDR(\d{2,3})([1-4A-DI])$`)

// ParseProduct looks up a product ID such as "IDR023", in any case.
func ParseProduct(id string) (Product, bool) {
	m := productRe.FindStringSubmatch(strings.ToUpper(id))
	if m == nil {
		return Product{}, false
	}
	for _, s := range Sites {
		if s.ID == m[1] {
			return s.View(m[2])
		}
	}
	return Product{}, false
}

// View returns the site's product for a view's suffix or slug.
func (s Site) View(view string) (Product, bool) {
	for _, v := range Views {
		if strings.EqualFold(v.Slug, view) || v.Suffix == view {
			return Product{s, v}, true
		}
	}
	return Product{}, false
}

// FindSite looks up a radar by name or number. Spaces, hyphens and case in
// names do not matter.
func FindSite(name string) (Site, bool) {
	squash := func(s string) string {
		return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(s))
	}
	for _, s := range Sites {
		if squash(s.Name) == squash(name) || s.ID == name || s.ID == "0"+name {
			return s, true
		}
	}
	return Site{}, false
}
