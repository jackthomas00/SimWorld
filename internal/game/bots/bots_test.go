package bots

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/game"
	"github.com/jackthomas00/simworld/internal/inputlog"
	"github.com/jackthomas00/simworld/internal/sim"
)

// serve runs a game server on a 32x32 default world at hz until the test
// ends or stop is called, and returns its URL and recording directory.
// stop halts the ticks and closes the log.
func serve(t *testing.T, hz float64) (url, dir string, srv *game.Server, stop func()) {
	t.Helper()
	e := sim.DefaultExperiment()
	c := e.Config
	scale := func(n int) int { return n * 32 * 32 / int(c.Width*c.Height) }
	c.InitialPlants, c.InitialHerbivores, c.InitialPredators = scale(c.InitialPlants), scale(c.InitialHerbivores), scale(c.InitialPredators)
	c.Width, c.Height, c.RegionWidth, c.RegionHeight = 32, 32, 32, 32
	w, err := sim.NewPopulatedWorld("bots-test", c, e.Initial, sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior))
	if err != nil {
		t.Fatal(err)
	}
	return serveWorld(t, w, hz)
}

// serveWorld is serve for a world of the caller's.
func serveWorld(t *testing.T, w *sim.World, hz float64) (url, dir string, srv *game.Server, stop func()) {
	t.Helper()
	dir = t.TempDir()
	s, err := game.New(w, game.Options{Dir: dir, CheckpointEvery: 20})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, time.Duration(float64(time.Second)/hz)) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("server: %v", err)
			}
			ts.Close()
		})
	}
	t.Cleanup(stop)
	return ts.URL, dir, s, stop
}

func TestBotsPlayAndMeasure(t *testing.T) {
	url, dir, srv, stop := serve(t, 20)
	r, err := Run(context.Background(), Config{URL: url, Bots: 6, Duration: 2 * time.Second, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + r.Summary())
	if r.Failures > 0 {
		t.Fatalf("request failures: %v", r.Errors)
	}
	if r.TicksSeen < 6*20 || r.TickRate < 10 {
		t.Fatalf("saw %d ticks at %.1f/s", r.TicksSeen, r.TickRate)
	}
	if r.Inputs < 50 || r.Latency.P50 <= 0 || r.TickLag[1] == 0 {
		t.Fatalf("inputs %d, latency %+v, tick lag %v", r.Inputs, r.Latency, r.TickLag)
	}
	if r.Outcomes["move: accepted"] == 0 {
		t.Fatalf("no move happened: %v", r.Outcomes)
	}
	if r.BytesPerTick < 100 {
		t.Fatalf("%.0f bytes per tick is less than an event header", r.BytesPerTick)
	}

	st := srv.Stats()
	if st.Ticks == 0 || st.Step.Mean <= 0 || st.EventsSent == 0 || st.EventBytes <= 0 {
		t.Fatalf("server stats %+v", st)
	}

	// The bots' session is recorded like any other and replays exactly.
	stop()
	log, err := inputlog.Load(filepath.Join(dir, game.LogFile))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := checkpoint.Load(filepath.Join(dir, game.CheckpointFile(0)))
	if err != nil {
		t.Fatal(err)
	}
	replay, err := sim.Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sim.Replay(replay, log.Records); err != nil {
		t.Fatal(err)
	}
	if uint64(replay.Tick()) != srv.Stats().Ticks || replay.StateHash() != log.Records[len(log.Records)-1].Hash {
		t.Fatalf("replay ends at tick %d, server ran %d ticks", replay.Tick(), srv.Stats().Ticks)
	}
}

// In the game's own world, with trees, bots take wood and build walls and
// doors with it.
func TestBotsGatherAndBuild(t *testing.T) {
	s := game.DefaultWorldSettings()
	s.Trees = 250  // a tree next to almost everyone
	s.Villages = 0 // it would cover much of so small a world, and nobody builds there
	w, err := game.NewWorld(1, 32, s)
	if err != nil {
		t.Fatal(err)
	}
	url, _, _, _ := serveWorld(t, w, 50)
	r, err := Run(context.Background(), Config{URL: url, Bots: 10, Duration: 3 * time.Second, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.Failures > 0 || r.Outcomes["gather: accepted"] == 0 || r.Outcomes["build: accepted"] == 0 || r.Outcomes["plant: accepted"] == 0 {
		t.Fatalf("failures %v, outcomes %v", r.Errors, r.Outcomes)
	}
	doors := 0
	for _, st := range w.StructureList() {
		if st.Kind == sim.StructureDoor {
			doors++
		}
	}
	if doors == 0 {
		t.Fatal("no bot built a door")
	}
}

// Latency added in each direction shows up in the end-to-end latency: at
// least one trip each way, plus the wait for the tick.
func TestLatencyIsInjected(t *testing.T) {
	url, _, _, _ := serve(t, 20)
	const oneWay = 60 * time.Millisecond
	r, err := Run(context.Background(), Config{URL: url, Bots: 3, Duration: 2 * time.Second, Latency: oneWay, Seed: 2})
	if err != nil {
		t.Fatal(err)
	}
	if r.Inputs == 0 || r.Latency.P50 < 2*oneWay {
		t.Fatalf("p50 %s with %s each way (%d inputs)", r.Latency.P50, oneWay, r.Inputs)
	}
}
