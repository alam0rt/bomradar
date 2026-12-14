package bom

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	if none, err := c.Frames(ctx, Sites[0]); err != nil || len(none) != 0 {
		t.Errorf("radar with no images: got %v, %v", none, err)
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

// TestCache runs on a fake clock, which moves on when everything is waiting.
func TestCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &cache{entries: map[string]*entry{}}
		down := errors.New("down")
		var fetches atomic.Int32
		// get asks for a value that is good for a minute, when fetching it
		// would take some time and then give next and fail.
		get := func(next string, takes time.Duration, fail error) string {
			start := time.Now()
			v, err := cached(t.Context(), c, "k", time.Minute, func() (string, error) {
				fetches.Add(1)
				time.Sleep(takes)
				return next, fail
			})
			return fmt.Sprintf("%s %v after %v", v, err, time.Since(start))
		}
		check := func(what, got, want string, wantFetches int32) {
			t.Helper()
			if n := fetches.Load(); got != want || n != wantFetches {
				t.Errorf("%s: got %q and %d fetches, want %q and %d", what, got, n, want, wantFetches)
			}
		}

		check("first", get("one", time.Second, nil), "one <nil> after 1s", 1)
		check("cached", get("-", 0, nil), "one <nil> after 0s", 1)
		time.Sleep(2 * time.Minute)
		check("quick refresh", get("two", time.Second, nil), "two <nil> after 1s", 2)

		time.Sleep(2 * time.Minute)
		check("slow refresh", get("three", 20*time.Second, nil), "two <nil> after 3s", 3)
		check("during it", get("-", 0, nil), "two <nil> after 0s", 3)
		time.Sleep(18 * time.Second)
		check("after it", get("-", 0, nil), "three <nil> after 0s", 3)

		time.Sleep(2 * time.Minute)
		check("slow failure", get("", 20*time.Second, down), "three <nil> after 3s", 4)
		time.Sleep(17*time.Second + errorTTL)
		check("failure remembered", get("-", 0, nil), "three <nil> after 0s", 4)
		time.Sleep(time.Second)
		check("failure forgotten", get("", 0, down), "three <nil> after 0s", 5)

		time.Sleep(time.Hour)
		check("too old to use", get("", 0, down), " down after 0s", 6)
		time.Sleep(time.Minute)
		check("too slow", get("four", time.Minute, nil), " "+errSlow.Error()+" after 25s", 7)
		time.Sleep(35 * time.Second)
		check("but not wasted", get("-", 0, nil), "four <nil> after 0s", 7)
	})
}

func TestFTPQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newFTPPool("")
		for range maxConns {
			p.slots <- struct{}{}
		}
		start := time.Now()
		if _, err := p.transfer("RETR x"); err == nil || time.Since(start) != queueTimeout {
			t.Errorf("got %v after %v, want an error after %v", err, time.Since(start), queueTimeout)
		}
	})
}

// A server that has stopped answering would take as long to fail again on
// every other open connection.
func TestFTPTimeoutIsNotRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newFTPPool("")
		for range 2 {
			conn, _ := net.Pipe() // nobody reads the other end
			p.put(&ftpConn{net: conn, text: textproto.NewConn(conn)})
		}
		if _, err := p.transfer("RETR x"); !isTimeout(err) {
			t.Errorf("got %v, want a timeout", err)
		}
		if len(p.idle) != 1 {
			t.Errorf("%d connections left, want 1", len(p.idle))
		}
	})
}

func TestFTPServerDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var calls atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			calls.Add(1)
			c.Close()
		}
	}()
	p := newFTPPool(ln.Addr().String())
	for range 3 {
		if _, err := p.transfer("RETR x"); err == nil {
			t.Error("no error")
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("called a server that is down %d times, want once", n)
	}
	p.downUntil = time.Now()
	p.transfer("RETR x")
	if n := calls.Load(); n != 2 {
		t.Errorf("%d calls, want another after a while", n)
	}
}
