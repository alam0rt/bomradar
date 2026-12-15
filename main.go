// Command bomradar serves the Bureau of Meteorology's radar loops from your
// own machine, to browsers and to curl.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alam0rt/bomradar/internal/bom"
	"github.com/alam0rt/bomradar/internal/server"
)

// version is set when building a release.
var version = "development"

// shutdownTimeout is how long requests have to finish when the program is told
// to stop. One that needs the Bureau's server can take several seconds.
const shutdownTimeout = 10 * time.Second

func main() {
	addr := flag.String("addr", "127.0.0.1:8023", "address to listen on; use :8023 to allow other machines")
	homeID := flag.String("home", "IDR023", "product to show at /, by the Bureau's ID")
	tiles := flag.String("tiles", server.DefaultTiles, "where browsers get the street map, as OpenStreetMap tiles; empty for no street map")
	wmts := flag.String("wmts", "", "where browsers get national rain and forecasts for the street map, such as "+bom.DefaultWMTS+"; empty for none")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	home, ok := bom.ParseProduct(*homeID)
	if !ok {
		log.Fatalf("unknown product %q: expected something like IDR023", *homeID)
	}

	handler, err := server.New(bom.NewClient(bom.DefaultServer), home, *tiles, *wmts)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // so that a second Ctrl-C does not wait

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      2 * time.Minute, // the Bureau's server can be slow
		IdleTimeout:       2 * time.Minute,
	}
	srv.RegisterOnShutdown(handler.EndLoops)
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s radar at http://%s", home.Name, *addr)
	if err := serve(ctx, srv, listener); err != nil {
		log.Fatal(err)
	}
}

// serve answers requests until ctx ends, and then finishes those it has.
func serve(ctx context.Context, srv *http.Server, listener net.Listener) error {
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	timeout, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(timeout); !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	log.Print("Stopping with requests unanswered")
	return nil
}
