package scheduler

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

// testWorld is the 24x24, seed-42 world the checkpoint tests use.
func testWorld(t *testing.T) *sim.World {
	t.Helper()
	e := sim.DefaultExperiment()
	config := e.Config
	config.Width, config.Height = 24, 24
	config.RegionWidth, config.RegionHeight = 24, 24
	config.InitialPlants, config.InitialHerbivores, config.InitialPredators = 108, 28, 4
	config.Seed = 42
	w, err := sim.NewPopulatedWorld("sched", config, e.Initial, sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior))
	if err != nil {
		t.Fatalf("NewPopulatedWorld: %v", err)
	}
	return w
}

// referenceHashes steps a fresh test world directly and returns the hash
// after each tick; index i is the hash at tick i.
func referenceHashes(t *testing.T, ticks int) []sim.StateHash {
	t.Helper()
	w := testWorld(t)
	hashes := []sim.StateHash{w.StateHash()}
	for range ticks {
		if err := w.Step(); err != nil {
			t.Fatalf("reference tick %d: %v", w.Tick()+1, err)
		}
		hashes = append(hashes, w.StateHash())
	}
	return hashes
}

func newRunner(t *testing.T, w *sim.World) *Runner {
	t.Helper()
	r := New(w)
	t.Cleanup(r.Close)
	return r
}

func TestStepMatchesDirectRun(t *testing.T) {
	const ticks = 60
	want := referenceHashes(t, ticks)
	r := newRunner(t, testWorld(t))
	ctx := context.Background()

	for i := 1; i <= ticks; i++ {
		st, err := r.Step(ctx, 1)
		if err != nil {
			t.Fatalf("Step: %v", err)
		}
		if st.Tick != sim.Tick(i) || st.Hash != want[i] {
			t.Fatalf("tick %d: got tick %d hash %s, want %s", i, st.Tick, st.Hash, want[i])
		}
	}
}

func TestStartUntilStopsAtTick(t *testing.T) {
	const until = 120
	want := referenceHashes(t, until)
	r := newRunner(t, testWorld(t))
	ctx := context.Background()

	if _, err := r.Start(ctx, StartOptions{Until: until}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	st, err := r.Wait(ctx, time.Millisecond)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if st.Running || st.Tick != until || st.Hash != want[until] {
		t.Fatalf("got running=%v tick %d hash %s, want paused at %d with %s", st.Running, st.Tick, st.Hash, until, want[until])
	}
	if _, err := r.Start(ctx, StartOptions{Until: until}); !errors.Is(err, ErrUntilReached) {
		t.Fatalf("Start at the stop tick: got %v, want ErrUntilReached", err)
	}
}

// TestControlCommandsDoNotChangeOutcome interleaves runs, pauses, steps and
// reads at random and checks that the world passes through exactly the
// states of an uninterrupted run.
func TestControlCommandsDoNotChangeOutcome(t *testing.T) {
	const target, maxStep = 200, 10
	// A Step that races a run reaching the target goes past it, by at most
	// maxStep ticks.
	want := referenceHashes(t, target+maxStep)
	r := newRunner(t, testWorld(t))
	ctx := context.Background()
	rng := rand.New(rand.NewSource(7))

	for {
		st, err := r.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Hash != want[st.Tick] {
			t.Fatalf("tick %d: hash %s, want %s", st.Tick, st.Hash, want[st.Tick])
		}
		if st.Tick >= target {
			break
		}
		switch rng.Intn(4) {
		case 0:
			n := min(1+rng.Intn(maxStep), target-int(st.Tick))
			if !st.Running {
				if _, err := r.Step(ctx, n); err != nil {
					t.Fatalf("Step: %v", err)
				}
				break
			}
			// st is already stale: the run may have paused itself at the
			// target before Step arrived. That is the only way it stops
			// without a Pause from here, so a Step that succeeds must start
			// from the target.
			stepped, err := r.Step(ctx, n)
			switch {
			case errors.Is(err, ErrRunning):
			case err != nil:
				t.Fatalf("Step while running: got %v, want ErrRunning", err)
			case stepped.Tick != target+sim.Tick(n) || stepped.Hash != want[stepped.Tick]:
				t.Fatalf("Step after the run stopped: tick %d hash %s, want tick %d hash %s",
					stepped.Tick, stepped.Hash, target+n, want[target+n])
			}
		case 1:
			if !st.Running {
				if _, err := r.Start(ctx, StartOptions{Until: target}); err != nil {
					t.Fatalf("Start: %v", err)
				}
			}
		case 2:
			if _, err := r.Pause(ctx); err != nil {
				t.Fatalf("Pause: %v", err)
			}
		case 3:
			state, st, err := r.State(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if state.Tick != st.Tick || state.Hash() != st.Hash {
				t.Fatalf("State and status disagree: tick %d/%d", state.Tick, st.Tick)
			}
		}
	}
}

func TestCheckpointRestoreResumes(t *testing.T) {
	const n, m = 80, 80
	want := referenceHashes(t, n+m)
	ctx := context.Background()

	first := newRunner(t, testWorld(t))
	if _, err := first.Step(ctx, n); err != nil {
		t.Fatal(err)
	}
	cp, err := first.Checkpoint(ctx)
	if err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}

	// Restore into a runner whose world is elsewhere entirely.
	second := newRunner(t, testWorld(t))
	if _, err := second.Step(ctx, 5); err != nil {
		t.Fatal(err)
	}
	st, err := second.Restore(ctx, cp)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if st.ID != "sched" || st.Tick != n || st.Hash != want[n] {
		t.Fatalf("restored to id %q tick %d hash %s, want tick %d %s", st.ID, st.Tick, st.Hash, n, want[n])
	}
	for i := n + 1; i <= n+m; i++ {
		st, err := second.Step(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if st.Hash != want[i] {
			t.Fatalf("tick %d after restore: hash %s, want %s", i, st.Hash, want[i])
		}
	}
}

func TestRunningRefusesStepAndRestore(t *testing.T) {
	r := newRunner(t, testWorld(t))
	ctx := context.Background()
	cp, err := r.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(ctx, StartOptions{Interval: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(ctx, StartOptions{}); !errors.Is(err, ErrRunning) {
		t.Errorf("Start while running: got %v, want ErrRunning", err)
	}
	if _, err := r.Step(ctx, 1); !errors.Is(err, ErrRunning) {
		t.Errorf("Step while running: got %v, want ErrRunning", err)
	}
	if _, err := r.Restore(ctx, cp); !errors.Is(err, ErrRunning) {
		t.Errorf("Restore while running: got %v, want ErrRunning", err)
	}
	// Checkpoints are allowed while running.
	if _, err := r.Checkpoint(ctx); err != nil {
		t.Errorf("Checkpoint while running: %v", err)
	}
	st, err := r.Pause(ctx)
	if err != nil || st.Running || st.Tick != 0 {
		t.Fatalf("Pause: running=%v tick %d err %v", st.Running, st.Tick, err)
	}
}

func TestFailedTickLeavesStateAndPauses(t *testing.T) {
	boom := errors.New("boom")
	failAt := sim.Tick(3)
	w := sim.NewWorld("fail", sim.WorldConfig{Width: 4, Height: 4, RegionWidth: 4, RegionHeight: 4},
		sim.WithIntentGenerator(func(_ sim.WorldConfig, s sim.WorldState) (sim.Intents, error) {
			if s.Tick+1 >= failAt {
				return sim.Intents{}, boom
			}
			return sim.Intents{}, nil
		}))
	r := newRunner(t, w)
	ctx := context.Background()

	st, err := r.Step(ctx, 10)
	if !errors.Is(err, boom) {
		t.Fatalf("Step: got %v, want boom", err)
	}
	if st.Tick != failAt-1 || st.LastError == "" {
		t.Fatalf("after failed step: tick %d last error %q, want tick %d and an error", st.Tick, st.LastError, failAt-1)
	}

	if _, err := r.Start(ctx, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	st, err = r.Wait(ctx, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if st.Running || st.Tick != failAt-1 || st.LastError == "" {
		t.Fatalf("after failed run: running=%v tick %d last error %q", st.Running, st.Tick, st.LastError)
	}
	if _, err := r.Checkpoint(ctx); !errors.Is(err, sim.ErrCustomGenerator) {
		t.Errorf("Checkpoint of custom generator: got %v, want ErrCustomGenerator", err)
	}
}

func TestStepValidatesAndStopsOnCancel(t *testing.T) {
	r := newRunner(t, testWorld(t))
	for _, n := range []int{0, -1, MaxStepTicks + 1} {
		if _, err := r.Step(context.Background(), n); !errors.Is(err, ErrInvalidTicks) {
			t.Errorf("Step(%d): got %v, want ErrInvalidTicks", n, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Step(ctx, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled Step: got %v, want context.Canceled", err)
	}
	st, err := r.Status(context.Background())
	if err != nil || st.Tick != 0 {
		t.Fatalf("after cancelled step: tick %d err %v", st.Tick, err)
	}
}

func TestCloseStopsRunner(t *testing.T) {
	r := New(testWorld(t))
	ctx := context.Background()
	if _, err := r.Start(ctx, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r.Close()
	if _, err := r.Status(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Status after Close: got %v, want ErrClosed", err)
	}
}

// TestConcurrentCallersWhileRunning is for the race detector: many goroutines
// issue commands while the world runs.
func TestConcurrentCallersWhileRunning(t *testing.T) {
	r := newRunner(t, testWorld(t))
	ctx := context.Background()
	if _, err := r.Start(ctx, StartOptions{Until: 300}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				switch g % 3 {
				case 0:
					if state, st, err := r.State(ctx); err != nil || state.Hash() != st.Hash {
						t.Errorf("State: err %v", err)
					}
				case 1:
					if _, err := r.Checkpoint(ctx); err != nil {
						t.Errorf("Checkpoint: %v", err)
					}
				default:
					if _, err := r.Status(ctx); err != nil {
						t.Errorf("Status: %v", err)
					}
				}
			}
		}()
	}
	wg.Wait()
	if _, err := r.Wait(ctx, time.Millisecond); err != nil {
		t.Fatal(err)
	}
}
