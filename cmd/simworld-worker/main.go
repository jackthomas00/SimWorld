// Command simworld-worker computes region intents for a distributed
// coordinator (cmd/simworld -worker-addrs). It is stateless: every request
// carries the region, its halo and the rules, so any worker can serve any
// request and a crashed worker loses nothing.
//
// It prints "listening on ADDR" once it accepts connections, so -addr may
// use port 0.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackthomas00/simworld/internal/distrib"
)

func main() {
	addr := flag.String("addr", "localhost:8100", "address to listen on")
	maxBytes := flag.Int64("max-request-bytes", distrib.DefaultMaxBodyBytes, "largest task body accepted")
	flag.Parse()
	if err := serve(*addr, *maxBytes); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serve(addr string, maxBytes int64) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           distrib.NewWorker(distrib.WorkerOptions{MaxRequestBytes: maxBytes}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("listening on %s\n", ln.Addr())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
