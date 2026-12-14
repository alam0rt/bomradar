// Package bomtest is a stand-in for the Bureau's FTP server, for tests.
package bomtest

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
)

// FTP serves files over just enough FTP. Control connections are dropped
// after dropAfter transfers, as the real server does to idle ones; 0 means never.
func FTP(t *testing.T, files map[string]string, dropAfter int) (addr string, transfers *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	transfers = new(atomic.Int32)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFTP(c, files, dropAfter, transfers)
		}
	}()
	return ln.Addr().String(), transfers
}

func serveFTP(c net.Conn, files map[string]string, dropAfter int, transfers *atomic.Int32) {
	defer c.Close()
	reply := func(s string) { fmt.Fprintf(c, "%s\r\n", s) }
	reply("220-Welcome\r\n220-More text\r\n220 ")
	var data net.Listener
	done := 0
	for in := bufio.NewScanner(c); in.Scan(); {
		cmd, arg, _ := strings.Cut(in.Text(), " ")
		switch cmd {
		case "USER":
			reply("331 Password please")
		case "PASS":
			reply("230 OK")
		case "TYPE":
			reply("200 OK")
		case "EPSV":
			data, _ = net.Listen("tcp", "127.0.0.1:0")
			reply(fmt.Sprintf("229 Extended Passive Mode (|||%d|)", data.Addr().(*net.TCPAddr).Port))
		case "RETR", "NLST":
			d, _ := data.Accept()
			data.Close()
			if body, ok := files[arg]; ok {
				transfers.Add(1)
				reply("150 Here it comes")
				fmt.Fprint(d, body)
				d.Close()
				reply("226 Done")
			} else {
				d.Close()
				if cmd == "NLST" {
					reply("450 No files found")
				} else {
					reply("550 No such file")
				}
			}
			if done++; done == dropAfter {
				return
			}
		}
	}
}
