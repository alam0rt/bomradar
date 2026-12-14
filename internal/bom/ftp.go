package bom

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"time"
)

const (
	maxConns    = 4                // simultaneous connections to the Bureau
	idleTimeout = 60 * time.Second // keep a connection this long for reuse
	dialTimeout = 10 * time.Second
	xferTimeout = 30 * time.Second
	maxFileSize = 16 << 20
)

// ftpPool runs transfers over a small set of reused anonymous FTP connections.
// It implements only what the Bureau's server needs: binary, passive
// downloads and listings.
type ftpPool struct {
	addr  string
	slots chan struct{}

	mu   sync.Mutex
	idle []*ftpConn
}

type ftpConn struct {
	net      net.Conn
	text     *textproto.Conn
	lastUsed time.Time
}

func newFTPPool(addr string) *ftpPool {
	return &ftpPool{addr: addr, slots: make(chan struct{}, maxConns)}
}

// transfer runs one RETR or NLST command and returns the data it sends.
func (p *ftpPool) transfer(command string) ([]byte, error) {
	p.slots <- struct{}{}
	defer func() { <-p.slots }()

	for {
		conn, reused, err := p.take()
		if err != nil {
			return nil, err
		}
		data, err := conn.transfer(command)
		if err == nil || isNotFound(err) {
			p.put(conn)
			return data, err
		}
		conn.close()
		if !reused {
			return nil, err
		}
		// The server may have dropped an idle connection: try another.
	}
}

func (p *ftpPool) take() (conn *ftpConn, reused bool, err error) {
	p.closeIdle()
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		conn = p.idle[n-1]
		p.idle = p.idle[:n-1]
	}
	p.mu.Unlock()
	if conn != nil {
		return conn, true, nil
	}
	conn, err = dialFTP(p.addr)
	return conn, false, err
}

func (p *ftpPool) put(c *ftpConn) {
	c.lastUsed = time.Now()
	p.mu.Lock()
	p.idle = append(p.idle, c)
	p.mu.Unlock()
}

// closeIdle drops connections that have not been used for idleTimeout.
func (p *ftpPool) closeIdle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	keep := p.idle[:0]
	for _, c := range p.idle {
		if time.Since(c.lastUsed) < idleTimeout {
			keep = append(keep, c)
		} else {
			c.close()
		}
	}
	p.idle = keep
}

func dialFTP(addr string) (*ftpConn, error) {
	nc, err := net.DialTimeout("tcp", addr, dialTimeout)
	if err != nil {
		return nil, err
	}
	c := &ftpConn{net: nc, text: textproto.NewConn(nc)}
	if err := c.login(); err != nil {
		c.close()
		return nil, fmt.Errorf("ftp login: %w", err)
	}
	return c, nil
}

func (c *ftpConn) login() error {
	c.net.SetDeadline(time.Now().Add(dialTimeout))
	if _, _, err := c.text.ReadResponse(220); err != nil {
		return err
	}
	if _, err := c.cmd(331, "USER anonymous"); err != nil {
		return err
	}
	if _, err := c.cmd(230, "PASS anonymous@"); err != nil {
		return err
	}
	_, err := c.cmd(200, "TYPE I")
	return err
}

func (c *ftpConn) close() { c.net.Close() }

// cmd sends a command and checks the reply code, where expect may be a full
// code or just its leading digits.
func (c *ftpConn) cmd(expect int, line string) (string, error) {
	if strings.ContainsAny(line, "\r\n") {
		return "", errors.New("ftp: line break in command")
	}
	if err := c.text.PrintfLine("%s", line); err != nil {
		return "", err
	}
	_, msg, err := c.text.ReadResponse(expect)
	return msg, err
}

func (c *ftpConn) transfer(command string) ([]byte, error) {
	deadline := time.Now().Add(xferTimeout)
	c.net.SetDeadline(deadline)

	msg, err := c.cmd(229, "EPSV")
	if err != nil {
		return nil, err
	}
	var port int
	if i := strings.Index(msg, "(|||"); i < 0 {
		return nil, fmt.Errorf("ftp: bad EPSV reply %q", msg)
	} else if _, err := fmt.Sscanf(msg[i:], "(|||%d|)", &port); err != nil {
		return nil, fmt.Errorf("ftp: bad EPSV reply %q", msg)
	}
	host, _, err := net.SplitHostPort(c.net.RemoteAddr().String())
	if err != nil {
		return nil, err
	}
	data, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(port)), dialTimeout)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	data.SetDeadline(deadline)

	if _, err := c.cmd(1, command); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(data, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFileSize {
		return nil, fmt.Errorf("ftp: %s: larger than %d bytes", command, maxFileSize)
	}
	data.Close()
	if _, _, err := c.text.ReadResponse(2); err != nil {
		return nil, err
	}
	return body, nil
}

func isNotFound(err error) bool {
	var e *textproto.Error
	return errors.As(err, &e) && e.Code == 550
}
