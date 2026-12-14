package bom

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/alam0rt/bomradar/internal/bom/bomtest"
)

func melbourne(t *testing.T, view string) Product {
	t.Helper()
	p, ok := ParseProduct("IDR02" + view)
	if !ok {
		t.Fatalf("IDR02%s not found", view)
	}
	return p
}

func TestParseProduct(t *testing.T) {
	for id, want := range map[string]string{
		"IDR023":   "Melbourne 128 km",
		"idr02i":   "Melbourne Doppler wind",
		"IDR1061":  "Townsville 512 km composite",
		"IDR101":   "Darwin Ap 512 km composite", // radar 10, not 101
		"IDR02D":   "Melbourne 24 hour rainfall",
		"IDR025":   "",
		"IDR02":    "",
		"IDR993":   "", // no such radar
		"xIDR023":  "",
		"IDR023\n": "",
	} {
		got := ""
		if p, ok := ParseProduct(id); ok {
			got = p.Name + " " + p.Label
			if !strings.EqualFold(p.ProductID(), id) {
				t.Errorf("ParseProduct(%q).ProductID() = %q", id, p.ProductID())
			}
		}
		if got != want {
			t.Errorf("ParseProduct(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestSites(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Sites {
		if seen[s.ID] || seen[s.Slug()] {
			t.Errorf("duplicate site %s %s", s.ID, s.Slug())
		}
		seen[s.ID], seen[s.Slug()] = true, true
		if s.Location() == time.UTC {
			t.Errorf("%s has no time zone", s.Name)
		}
		if p, _ := s.View(DefaultView); len(p.obsFilesFor()) == 0 {
			t.Errorf("%s has no observations file", s.Name)
		}
	}
}

// The expected values are from the Bureau's own page for IDR023, which rounds
// the radars' positions a little differently.
func TestNearbyMatchesBureauPage(t *testing.T) {
	want := []struct {
		dir, name string
		km        float64
	}{
		{"NW", "Rainbow", 319}, {"N", "Hillston", 483}, {"NE", "Yarrawonga", 231},
		{"W", "Mt Gambier", 349}, {"E", "Bairnsdale", 247},
		{"S", "NW Tasmania", 377}, {"SE", "Hobart", 639},
	}
	got := melbourne(t, "3").Nearby()
	if len(got) != len(want) {
		t.Fatalf("got %d radars, want %d", len(got), len(want))
	}
	for i, w := range want {
		if g := got[i]; g.Direction != w.dir || g.Name != w.name || math.Abs(g.Km-w.km) > 1.5 {
			t.Errorf("got %s %s %.0f km, want %v", g.Direction, g.Name, g.Km, w)
		}
	}
}

// The expected pixels are town markers drawn on IDR021.locations.png, far
// enough from the radar to tell one map projection from another.
func TestPixelMatchesMap(t *testing.T) {
	for _, tt := range []struct {
		name     string
		lat, lon float64
		x, y     float64
	}{
		{"Mildura", -34.188, 142.158, 136, 54},
		{"Canberra", -35.282, 149.128, 454, 118},
	} {
		x, y := melbourne(t, "1").Pixel(tt.lat, tt.lon)
		if math.Hypot(x-tt.x, y-tt.y) > 1.5 {
			t.Errorf("%s at %.1f,%.1f, want %.0f,%.0f", tt.name, x, y, tt.x, tt.y)
		}
	}
}

func TestParseObservations(t *testing.T) {
	obs, err := parseObservations([]byte(`<?xml version="1.0"?>
<product><observations>
 <station tz="Australia/Melbourne" stn-name="LAVERTON RAAF" lat="-37.8565" lon="144.7565" description="Laverton&#x9b;31m">
  <period index="0" time-utc="2026-12-14T21:30:00+00:00"><level index="0" type="surface">
   <element units="Celsius" type="air_temperature">17.2</element>
   <element type="wind_dir">W</element>
   <element units="km/h" type="wind_spd_kmh">11</element>
   <element units="mm" type="rainfall">0.0</element>
   <element units="mm" type="rainfall_24hr">5.5</element>
   <element units="%" type="rel-humidity"></element>
  </level></period>
 </station>
 <station stn-name="SILENT" lat="-37" lon="144" description="Silent"/>
</observations></product>`))
	if err != nil || len(obs) != 1 {
		t.Fatalf("got %d observations, err %v", len(obs), err)
	}
	o := obs[0]
	if o.Name != "Laverton31m" {
		t.Errorf("control character kept in %q", o.Name)
	}
	if o.Temp == nil || *o.Temp != 17.2 || o.Rain == nil || *o.Rain != 0 || o.WindDir != "W" {
		t.Errorf("wrong measurements: %+v", o)
	}
	if o.Humidity != nil || o.Gust != nil {
		t.Errorf("missing measurements should be nil: %+v", o)
	}
}

func TestStale(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	every := func(interval, age time.Duration) []Frame {
		return []Frame{{Time: now.Add(-age - interval)}, {Time: now.Add(-age)}}
	}
	for _, tt := range []struct {
		frames []Frame
		want   bool
	}{
		{nil, true},
		{every(5*time.Minute, 8*time.Minute), false},
		{every(5*time.Minute, 40*time.Minute), true},
		{every(24*time.Hour, 30*time.Hour), false},
	} {
		if got := Stale(tt.frames, now); got != tt.want {
			t.Errorf("Stale(%v) = %v", tt.frames, got)
		}
	}
}

const fakePNG = "\x89PNG\r\n\x1a\n...IEND\xaeB`\x82"

func TestClient(t *testing.T) {
	ctx := context.Background()
	addr, transfers := bomtest.FTP(t, map[string]string{
		"/anon/gen/radar/IDR02?.T.*": "/anon/gen/radar/IDR023.T.202612142139.png\r\n" +
			"/anon/gen/radar/IDR023.T.202612142134.png\r\n/anon/gen/radar/IDR02I.T.202612142138.png\r\n",
		"/anon/gen/radar/IDR023.T.202612142139.png":               fakePNG,
		"/anon/gen/radar/IDR023.T.202612142134.png":               fakePNG[:12],
		"/anon/gen/radar_transparencies/IDR023.wthrdistricts.png": fakePNG,
		"/anon/gen/radar_transparencies/IDR.legend.0.png":         fakePNG,
	}, 1) // every reuse of a connection finds it closed
	c := NewClient(addr)

	frames, err := c.Frames(ctx, melbourne(t, "3").Site)
	if err != nil {
		t.Fatal(err)
	}
	if f := frames["3"]; len(f) != 2 || f[0].File != "IDR023.T.202612142134.png" || len(frames["I"]) != 1 {
		t.Errorf("wrong frames: %v", frames)
	}

	for range 3 {
		if _, err := c.Image(ctx, "IDR023.T.202612142139.png"); err != nil {
			t.Fatal(err)
		}
	}
	if n := transfers.Load(); n != 2 {
		t.Errorf("%d transfers, want 2: the image should be cached", n)
	}
	if _, err := c.Image(ctx, "IDR023.wthrDistricts.png"); err != nil {
		t.Errorf("alternative layer spelling: %v", err)
	}
	if _, err := c.Image(ctx, "IDR.legend.0.png"); err != nil {
		t.Error(err)
	}
	if _, err := c.Image(ctx, "IDR023.T.202612142134.png"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("truncated image: got error %v", err)
	}
	for _, file := range []string{
		"IDR023.T.202612140000.png", // expired
		"IDR993.T.202612142139.png",
		"IDR023.secrets.png",
		"../fwo/IDV60920.xml",
		"IDR023.T.202612142139.png\r\nDELE x",
	} {
		if _, err := c.Image(ctx, file); !errors.Is(err, ErrNotFound) {
			t.Errorf("Image(%q) error = %v, want ErrNotFound", file, err)
		}
	}
}

func TestCacheServesStaleOnError(t *testing.T) {
	ctx := context.Background()
	c := &cache{entries: map[string]*entry{}}
	get := func(v string, err error) (string, error) {
		return cached(ctx, c, "k", -time.Second, func() (string, error) { return v, err })
	}
	if v, err := get("old", nil); v != "old" || err != nil {
		t.Fatal(v, err)
	}
	if v, err := get("", errors.New("down")); v != "old" || err != nil {
		t.Errorf("got %q, %v, want the old value", v, err)
	}
	c.entries["k"].expires = time.Time{}
	c.entries["k"].fresh = time.Now().Add(-time.Hour)
	if _, err := get("", errors.New("down")); err == nil {
		t.Error("an hour old value should not be served")
	}
}
