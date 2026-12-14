// Package bom fetches radar images and weather observations from the Bureau
// of Meteorology's anonymous FTP server.
package bom

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultServer is the Bureau's public FTP server.
	DefaultServer = "ftp.bom.gov.au:21"

	radarDir = "/anon/gen/radar/"
	layerDir = "/anon/gen/radar_transparencies/"
	obsDir   = "/anon/gen/fwo/"

	listTTL  = time.Minute     // new images arrive about every five minutes
	obsTTL   = 5 * time.Minute // stations report every ten minutes or so
	frameTTL = 3 * time.Hour   // a published image never changes
	layerTTL = 24 * time.Hour
)

// ErrNotFound means there is no such file.
var ErrNotFound = errors.New("not found")

// Client fetches and caches the Bureau's files. Nothing is fetched until it
// is asked for.
type Client struct {
	ftp   *ftpPool
	cache *cache
}

// NewClient returns a client for the FTP server at addr.
func NewClient(addr string) *Client {
	c := &Client{ftp: newFTPPool(addr), cache: &cache{entries: map[string]*entry{}}}
	go func() {
		for range time.Tick(time.Minute) {
			c.cache.sweep()
			c.ftp.closeIdle()
		}
	}()
	return c
}

// Frame is one radar image.
type Frame struct {
	File string
	Time time.Time
}

var (
	frameRe  = regexp.MustCompile(`^(IDR\d{2,3}[1-4A-DI])\.T\.(\d{12})\.png$`)
	layerRe  = regexp.MustCompile(`^(IDR\d{2,3}[1-4])\.([A-Za-z]+)\.png$`)
	legendRe = regexp.MustCompile(`^IDR\.legend\.[012]\.png$`)
)

// Frames returns the images available for each view of a site, oldest first,
// keyed by view suffix.
func (c *Client) Frames(ctx context.Context, s Site) (map[string][]Frame, error) {
	return cached(ctx, c.cache, "list "+s.ID, listTTL, func() (map[string][]Frame, error) {
		data, err := c.ftp.transfer("NLST " + radarDir + "IDR" + s.ID + "?.T.*")
		if err != nil && !isReply(err, noFile, noMatches) {
			return nil, fmt.Errorf("listing radar images: %w", err)
		}
		return parseListing(string(data)), nil
	})
}

func parseListing(list string) map[string][]Frame {
	frames := map[string][]Frame{}
	for _, line := range strings.Fields(list) {
		file := path.Base(line)
		m := frameRe.FindStringSubmatch(file)
		if m == nil {
			continue
		}
		t, err := time.Parse("200601021504", m[2])
		if err != nil {
			continue
		}
		suffix := m[1][len(m[1])-1:]
		frames[suffix] = append(frames[suffix], Frame{file, t})
	}
	for _, f := range frames {
		slices.SortFunc(f, func(a, b Frame) int { return a.Time.Compare(b.Time) })
	}
	return frames
}

// Stale reports whether images have stopped arriving: the newest is more than
// three times the usual interval old, and at least half an hour.
func Stale(frames []Frame, now time.Time) bool {
	n := len(frames)
	if n == 0 {
		return true
	}
	limit := 30 * time.Minute
	if n > 1 {
		interval := frames[n-1].Time.Sub(frames[0].Time) / time.Duration(n-1)
		limit = max(limit, 3*interval)
	}
	return now.Sub(frames[n-1].Time) > limit
}

// Image returns a radar image, map layer or legend by file name.
func (c *Client) Image(ctx context.Context, file string) ([]byte, error) {
	dir, ttl := layerDir, layerTTL
	if m := frameRe.FindStringSubmatch(file); m != nil {
		p, ok := ParseProduct(m[1])
		if !ok {
			return nil, ErrNotFound
		}
		// Do not trouble the Bureau for images it never listed.
		if !c.cache.has(file) {
			all, err := c.Frames(ctx, p.Site)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(all[p.Suffix], func(f Frame) bool { return f.File == file }) {
				return nil, ErrNotFound
			}
		}
		dir, ttl = radarDir, frameTTL
	} else if m := layerRe.FindStringSubmatch(file); m != nil {
		if _, ok := ParseProduct(m[1]); !ok || !slices.Contains(LayerNames, m[2]) {
			return nil, ErrNotFound
		}
	} else if !legendRe.MatchString(file) {
		return nil, ErrNotFound
	}

	return cached(ctx, c.cache, file, ttl, func() ([]byte, error) {
		data, err := c.ftp.transfer("RETR " + dir + file)
		if isReply(err, noFile) && strings.Contains(file, "wthrDistricts") {
			// A few radars have this layer under a different spelling.
			data, err = c.ftp.transfer("RETR " + dir + strings.Replace(file, "wthrDistricts", "wthrdistricts", 1))
		}
		if isReply(err, noFile) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("fetching %s: %w", file, err)
		}
		if !completePNG(data) {
			return nil, fmt.Errorf("fetching %s: incomplete image", file)
		}
		return data, nil
	})
}

// completePNG guards against caching a file caught part way through upload.
func completePNG(data []byte) bool {
	return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) &&
		bytes.HasSuffix(data, []byte("IEND\xaeB`\x82"))
}

// Observations returns the latest weather at the stations within a product's
// view, nearest the radar first. It returns what it has along with any error.
func (c *Client) Observations(ctx context.Context, p Product) ([]Observation, error) {
	var (
		out  []Observation
		errs []error
	)
	// For all the files together, which are fetched in turn.
	ctx, cancel := context.WithTimeoutCause(ctx, waitLimit, errSlow)
	defer cancel()
	for _, file := range p.obsFilesFor() {
		all, err := cached(ctx, c.cache, file, obsTTL, func() ([]Observation, error) {
			data, err := c.ftp.transfer("RETR " + obsDir + file)
			if err != nil {
				return nil, fmt.Errorf("fetching observations: %w", err)
			}
			return parseObservations(data)
		})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, o := range all {
			o.X, o.Y = p.Pixel(o.Lat, o.Lon)
			if o.X < 0 || o.Y < 0 || o.X >= ImageSize || o.Y >= ImageSize {
				continue
			}
			o.Km, _ = p.Distance(o.Lat, o.Lon)
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, func(a, b Observation) int { return int(a.Km*1000) - int(b.Km*1000) })
	return out, errors.Join(errs...)
}
