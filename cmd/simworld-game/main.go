// Command simworld-game runs the G1 game server (see docs/game.md): one world
// that players join over HTTP, ticking at a fixed rate, with every tick
// recorded in an input log next to periodic checkpoints.
//
//	go run ./cmd/simworld-game -addr localhost:8090 -dir game-data/run1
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

	"github.com/jackthomas00/simworld/internal/game"
	"github.com/jackthomas00/simworld/internal/sim"
)

func main() {
	addr := flag.String("addr", "localhost:8090", "listen address")
	dir := flag.String("dir", "", "directory for the input log and checkpoints (default game-data/<timestamp>)")
	seed := flag.Uint64("seed", 3, "world seed")
	size := flag.Int("size", 40, "world width and height; populations scale with area")
	hz := flag.Float64("hz", 5, "ticks per second")
	cpEvery := flag.Int("checkpoint-every", 100, "ticks between checkpoints")
	syncEvery := flag.Int("sync-every", 1, "ticks between input log syncs (a crash loses at most this many)")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected arguments: %v\n", flag.Args())
		os.Exit(2)
	}
	if *hz <= 0 || *size < 4 {
		fmt.Fprintln(os.Stderr, "-hz must be positive and -size at least 4")
		os.Exit(2)
	}
	if *dir == "" {
		*dir = "game-data/" + time.Now().Format("20060102-150405")
	}

	world, err := newWorld(*seed, int32(*size))
	if err != nil {
		log.Fatal(err)
	}
	srv, err := game.New(world, game.Options{Dir: *dir, CheckpointEvery: *cpEvery, SyncEvery: *syncEvery})
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Event streams end when ctx does, so shutdown does not wait on them.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 2)
	go func() {
		log.Printf("simworld game server on %s: %dx%d world, %g ticks/s, recording to %s", *addr, *size, *size, *hz, *dir)
		errc <- httpSrv.ListenAndServe()
	}()
	go func() {
		errc <- srv.Run(ctx, time.Duration(float64(time.Second) / *hz))
	}()

	select {
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print(err)
		}
		stop()
	case <-ctx.Done():
		log.Print("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	if err := srv.Close(); err != nil {
		log.Printf("close input log: %v", err)
	}
	log.Printf("world stopped at tick %d; session recorded in %s", world.Tick(), *dir)
}

// newWorld is the default ecosystem on a size x size grid, with populations
// scaled from DefaultExperiment's densities.
func newWorld(seed uint64, size int32) (*sim.World, error) {
	e := sim.DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * int(size) * int(size) / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants)
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = size, size, size, size
	config.Seed = seed
	return sim.NewPopulatedWorld(fmt.Sprintf("game-seed-%d", seed), config, e.Initial, sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior))
}
