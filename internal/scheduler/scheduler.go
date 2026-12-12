// Package scheduler runs a sim.World on a single goroutine that owns it.
//
// Every operation (step, start, pause, inspect, checkpoint, restore) is a
// command sent to that goroutine and executed between ticks, so commands and
// tick advancement are totally ordered and no caller ever touches the world
// directly. Reads therefore always observe a committed state, and a run
// produces the same states whatever mix of commands drove it.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

var (
	// ErrRunning is returned by commands that need a paused world.
	ErrRunning = errors.New("world is running")
	// ErrClosed is returned once the runner has been closed.
	ErrClosed = errors.New("runner is closed")
	// ErrInvalidTicks is returned for a step count outside 1..MaxStepTicks.
	ErrInvalidTicks = fmt.Errorf("ticks must be between 1 and %d", MaxStepTicks)
	// ErrUntilReached is returned by Start when the stop tick is not ahead
	// of the committed tick.
	ErrUntilReached = errors.New("until tick is not after the committed tick")
)

// MaxStepTicks bounds a single Step call. A step holds the scheduler for its
// whole duration, so longer runs should use Start, which can be paused.
const MaxStepTicks = 100_000

// Status describes the committed world and the runner's mode.
type Status struct {
	ID     string
	Config sim.WorldConfig
	Tick   sim.Tick
	Hash   sim.StateHash
	Census sim.Census
	// Running is true between Start and the next Pause, stop tick or error.
	Running bool
	// Interval is the minimum time between ticks while running; zero runs as
	// fast as possible.
	Interval time.Duration
	// Until is the tick at which a run pauses itself, or zero for none.
	Until sim.Tick
	// LastError is the most recent tick failure, cleared by the next
	// successful tick. A failed tick leaves the committed state unchanged.
	LastError string
}

// StartOptions configures a run.
type StartOptions struct {
	Interval time.Duration
	// Until, when non-zero, pauses the run once the committed tick reaches
	// it. It must be after the committed tick.
	Until sim.Tick
}

// Runner owns one world.
type Runner struct {
	cmds chan command
	quit chan struct{}
	done chan struct{}
}

type command func(*loop)

// loop is the state owned by the scheduler goroutine. Only that goroutine
// reads or writes it.
type loop struct {
	world    *sim.World
	running  bool
	interval time.Duration
	until    sim.Tick
	lastErr  error
}

// New starts a runner that owns w. The caller must not use w afterwards.
func New(w *sim.World) *Runner {
	r := &Runner{
		cmds: make(chan command),
		quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	go r.run(&loop{world: w})
	return r
}

// Close stops the runner at a tick boundary and waits for its goroutine to
// exit. It is safe to call more than once.
func (r *Runner) Close() {
	select {
	case <-r.quit:
	default:
		close(r.quit)
	}
	<-r.done
}

func (r *Runner) run(l *loop) {
	defer close(r.done)

	var ticker *time.Ticker
	var tickC <-chan time.Time
	stopTicker := func() {
		if ticker != nil {
			ticker.Stop()
			ticker, tickC = nil, nil
		}
	}
	defer stopTicker()

	for {
		// Keep the ticker in step with the mode the last command left.
		switch {
		case !l.running || l.interval == 0:
			stopTicker()
		case ticker == nil:
			ticker = time.NewTicker(l.interval)
			tickC = ticker.C
		}

		if !l.running {
			select {
			case cmd := <-r.cmds:
				cmd(l)
			case <-r.quit:
				return
			}
			continue
		}

		if l.interval == 0 {
			// Commands still get in between every tick.
			select {
			case cmd := <-r.cmds:
				cmd(l)
			case <-r.quit:
				return
			default:
				l.runTick()
			}
			continue
		}

		select {
		case cmd := <-r.cmds:
			cmd(l)
		case <-r.quit:
			return
		case <-tickC:
			l.runTick()
		}
	}
}

// runTick advances a running world by one tick and pauses it on failure or
// at the stop tick.
func (l *loop) runTick() {
	if err := l.step(); err != nil {
		l.running = false
		return
	}
	if l.until != 0 && l.world.Tick() >= l.until {
		l.running = false
	}
}

func (l *loop) step() error {
	if err := l.world.Step(); err != nil {
		l.lastErr = fmt.Errorf("tick %d: %w", l.world.Tick()+1, err)
		return l.lastErr
	}
	l.lastErr = nil
	return nil
}

func (l *loop) status() Status {
	state := l.world.State()
	s := Status{
		ID:       l.world.ID(),
		Config:   l.world.Config(),
		Tick:     state.Tick,
		Hash:     state.Hash(),
		Census:   sim.CensusOf(state),
		Running:  l.running,
		Interval: l.interval,
		Until:    l.until,
	}
	if l.lastErr != nil {
		s.LastError = l.lastErr.Error()
	}
	return s
}

// exec runs cmd on the scheduler goroutine and waits for it to finish. Once
// accepted, a command always runs to completion; long commands watch ctx
// themselves.
func (r *Runner) exec(ctx context.Context, cmd command) error {
	finished := make(chan struct{})
	wrapped := func(l *loop) {
		defer close(finished)
		cmd(l)
	}
	select {
	case r.cmds <- wrapped:
	case <-r.quit:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	<-finished
	return nil
}

// Status reports the committed world.
func (r *Runner) Status(ctx context.Context) (Status, error) {
	var s Status
	err := r.exec(ctx, func(l *loop) { s = l.status() })
	return s, err
}

// State returns a copy of the committed state together with its status.
func (r *Runner) State(ctx context.Context) (sim.WorldState, Status, error) {
	var (
		state sim.WorldState
		s     Status
	)
	err := r.exec(ctx, func(l *loop) {
		state = l.world.State()
		s = l.status()
	})
	return state, s, err
}

// Step advances a paused world by ticks ticks and returns once they have
// committed. It stops early if a tick fails or ctx is cancelled; the status
// then shows how far it got, and the error says why it stopped.
func (r *Runner) Step(ctx context.Context, ticks int) (Status, error) {
	if ticks < 1 || ticks > MaxStepTicks {
		return Status{}, ErrInvalidTicks
	}
	var (
		s       Status
		stepErr error
	)
	err := r.exec(ctx, func(l *loop) {
		defer func() { s = l.status() }()
		if l.running {
			stepErr = ErrRunning
			return
		}
		for range ticks {
			if err := ctx.Err(); err != nil {
				stepErr = err
				return
			}
			if err := l.step(); err != nil {
				stepErr = err
				return
			}
		}
	})
	if err != nil {
		return Status{}, err
	}
	return s, stepErr
}

// Start runs the world until Pause, the stop tick or a failed tick.
func (r *Runner) Start(ctx context.Context, opts StartOptions) (Status, error) {
	if opts.Interval < 0 {
		return Status{}, fmt.Errorf("interval must be non-negative: %v", opts.Interval)
	}
	var (
		s        Status
		startErr error
	)
	err := r.exec(ctx, func(l *loop) {
		defer func() { s = l.status() }()
		switch {
		case l.running:
			startErr = ErrRunning
		case opts.Until != 0 && opts.Until <= l.world.Tick():
			startErr = fmt.Errorf("%w: until %d, tick %d", ErrUntilReached, opts.Until, l.world.Tick())
		default:
			l.running, l.interval, l.until = true, opts.Interval, opts.Until
		}
	})
	if err != nil {
		return Status{}, err
	}
	return s, startErr
}

// Pause stops a run at the next tick boundary. Pausing a paused world does
// nothing.
func (r *Runner) Pause(ctx context.Context) (Status, error) {
	var s Status
	err := r.exec(ctx, func(l *loop) {
		l.running, l.interval, l.until = false, 0, 0
		s = l.status()
	})
	return s, err
}

// Wait blocks until the world is paused, polling at the given period. It is
// meant for runs with a stop tick.
func (r *Runner) Wait(ctx context.Context, poll time.Duration) (Status, error) {
	for {
		s, err := r.Status(ctx)
		if err != nil || !s.Running {
			return s, err
		}
		select {
		case <-ctx.Done():
			return s, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// Checkpoint captures the committed world. It works while running too: the
// command runs between ticks.
func (r *Runner) Checkpoint(ctx context.Context) (sim.Checkpoint, error) {
	var (
		cp    sim.Checkpoint
		cpErr error
	)
	if err := r.exec(ctx, func(l *loop) { cp, cpErr = l.world.Checkpoint() }); err != nil {
		return sim.Checkpoint{}, err
	}
	return cp, cpErr
}

// Restore replaces a paused world with one rebuilt from cp, keeping the
// runner's world ID.
func (r *Runner) Restore(ctx context.Context, cp sim.Checkpoint) (Status, error) {
	var (
		s          Status
		restoreErr error
	)
	err := r.exec(ctx, func(l *loop) {
		defer func() { s = l.status() }()
		if l.running {
			restoreErr = ErrRunning
			return
		}
		cp.ID = l.world.ID()
		// Parallelism is an execution setting that checkpoints leave out, so
		// the restored world keeps the one it replaces.
		w, err := sim.Restore(cp, sim.WithParallelism(l.world.Parallelism()))
		if err != nil {
			restoreErr = err
			return
		}
		l.world, l.lastErr = w, nil
	})
	if err != nil {
		return Status{}, err
	}
	return s, restoreErr
}
