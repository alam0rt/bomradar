package server

import (
	"bytes"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

// Animations, unlike other requests, last until the client hangs up. These
// keep a few forgotten or greedy ones from shutting everyone else out.
const (
	maxLoops          = 10
	maxLoopsPerClient = 3
	maxLoopTime       = time.Hour
)

// loopLimit counts the animations being sent. The zero value is ready to use.
type loopLimit struct {
	mu      sync.Mutex
	total   int
	clients map[string]int
}

// start makes room for one more animation. The caller must call done when it
// has ended, unless problem says why it may not start.
func (l *loopLimit) start(client string) (done func(), problem string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.clients[client] >= maxLoopsPerClient:
		return nil, "You have too many animations running. Stop one, or leave out loop."
	case l.total >= maxLoops:
		return nil, "Too many animations are running. Try again later, or leave out loop."
	}
	if l.clients == nil {
		l.clients = map[string]int{}
	}
	l.total++
	l.clients[client]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.total--
		if l.clients[client]--; l.clients[client] == 0 {
			delete(l.clients, client)
		}
	}, ""
}

// clientAddr is the address a request came from. A proxy's word is taken for it
// only from this machine or network.
func clientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if visitor := r.Header.Get("X-Real-IP"); visitor != "" && err == nil && (peer.IsLoopback() || peer.IsPrivate()) {
		return visitor
	}
	return host
}

// maxPNGs is enough for about ten views. Each is some tens of kilobytes.
const maxPNGs = 200

// pngCache holds images made from the Bureau's, which take much longer to make
// than to send. The zero value is ready to use.
type pngCache struct {
	mu    sync.Mutex
	made  map[string]madePNG
	order []string // keys, oldest first
}

type madePNG struct{ from, data []byte }

// get returns what was last made for key, or calls create if there is nothing
// or the image it is made from has changed since.
func (c *pngCache) get(key string, from []byte, create func() ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	old, ok := c.made[key]
	c.mu.Unlock()
	if ok && bytes.Equal(old.from, from) {
		return old.data, nil
	}
	data, err := create()
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.made == nil {
		c.made = map[string]madePNG{}
	}
	if _, ok := c.made[key]; !ok {
		c.order = append(c.order, key)
		if len(c.order) > maxPNGs {
			delete(c.made, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.made[key] = madePNG{from, data}
	return data, nil
}
