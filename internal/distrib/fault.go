package distrib

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"sync"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Fault is what a FaultExecutor does with one task.
type Fault int

const (
	// NoFault computes and answers normally.
	NoFault Fault = iota
	// Drop never answers: the request or its response is lost. The attempt
	// ends at its deadline.
	Drop
	// Delay computes, waits until the coordinator gives up on the attempt,
	// and then answers anyway, late.
	Delay
	// Duplicate delivers the answer twice: once through Deliver, then as
	// the reply.
	Duplicate
	// ConflictingDuplicate delivers a different, well-formed answer through
	// Deliver, then the real one as the reply.
	ConflictingDuplicate
	// StaleEpoch answers with the previous epoch in the work ID, as a worker
	// confused about its assignment would.
	StaleEpoch
	// Fail returns an error at once, as a refused connection does.
	Fail
	// Crash fails this task and every later one: the worker is gone.
	Crash
)

var faultNames = [...]string{"none", "drop", "delay", "duplicate", "conflicting duplicate", "stale epoch", "fail", "crash"}

func (f Fault) String() string {
	if f >= 0 && int(f) < len(faultNames) {
		return faultNames[f]
	}
	return "unknown fault"
}

// ErrInjected is the error a FaultExecutor returns for Fail and Crash.
var ErrInjected = errors.New("distrib: injected failure")

// FaultExecutor wraps an executor and applies a scripted fault to each
// task. The script is a function of the work ID, so a schedule replays
// identically for the same sequence of assignments.
type FaultExecutor struct {
	Inner  Executor
	Script func(WorkID) Fault
	// Deliver receives duplicates. Set it to the coordinator's Deliver.
	Deliver func(Result)

	mu      sync.Mutex
	crashed bool
	applied map[Fault]int
}

// Compute implements Executor.
func (e *FaultExecutor) Compute(ctx context.Context, task Task) (Result, error) {
	fault := NoFault
	if e.Script != nil {
		fault = e.Script(task.ID)
	}
	e.mu.Lock()
	if e.crashed {
		fault = Crash
	} else if fault == Crash {
		e.crashed = true
	}
	if e.applied == nil {
		e.applied = map[Fault]int{}
	}
	e.applied[fault]++
	e.mu.Unlock()

	switch fault {
	case Fail, Crash:
		return Result{}, ErrInjected
	case Drop:
		<-ctx.Done()
		return Result{}, ctx.Err()
	}

	r, err := e.Inner.Compute(ctx, task)
	if err != nil {
		return r, err
	}
	switch fault {
	case Delay:
		<-ctx.Done()
	case Duplicate:
		e.deliver(r)
	case ConflictingDuplicate:
		e.deliver(conflicting(r))
	case StaleEpoch:
		r.ID.Epoch--
	}
	return r, nil
}

func (e *FaultExecutor) deliver(r Result) {
	if e.Deliver != nil {
		e.Deliver(r)
	}
}

// Applied returns how many times each fault was applied.
func (e *FaultExecutor) Applied() map[Fault]int {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[Fault]int, len(e.applied))
	for f, n := range e.applied {
		out[f] = n
	}
	return out
}

// conflicting returns a result for the same work with different intents:
// the first intent is dropped and the result rehashed, so it passes Check. A
// result with no intents cannot be varied that way without inventing a
// creature, so its result hash is flipped instead, which makes it malformed.
// Either way the tick must fail.
func conflicting(r Result) Result {
	out := r
	out.Intents = sim.Intents{
		Move:      slices.Clone(r.Intents.Move),
		Feed:      slices.Clone(r.Intents.Feed),
		Reproduce: slices.Clone(r.Intents.Reproduce),
	}
	switch {
	case len(out.Intents.Move) > 0:
		out.Intents.Move = out.Intents.Move[1:]
	case len(out.Intents.Feed) > 0:
		out.Intents.Feed = out.Intents.Feed[1:]
	case len(out.Intents.Reproduce) > 0:
		out.Intents.Reproduce = out.Intents.Reproduce[1:]
	default:
		out.ResultHash[0] ^= 1
		return out
	}
	out.ResultHash = sim.HashIntents(out.Intents)
	return out
}

// RandomSchedule returns a script that applies each fault with the given
// chance per attempt, in thousandths (the total must not exceed 1000),
// decided by a hash of (seed, tick, region, epoch). The same seed gives the
// same faults for the same assignments.
func RandomSchedule(seed uint64, perMille map[Fault]int) func(WorkID) Fault {
	type band struct {
		fault Fault
		upTo  uint64
	}
	var bands []band
	var total uint64
	for f := NoFault; f <= Crash; f++ {
		if n := perMille[f]; n > 0 {
			total += uint64(n)
			bands = append(bands, band{f, total})
		}
	}
	return func(id WorkID) Fault {
		var buf [32]byte
		binary.BigEndian.PutUint64(buf[0:], seed)
		binary.BigEndian.PutUint64(buf[8:], uint64(id.Tick))
		binary.BigEndian.PutUint64(buf[16:], uint64(id.Region))
		binary.BigEndian.PutUint64(buf[24:], id.Epoch)
		roll := splitmix(buf[:]) % 1000
		for _, b := range bands {
			if roll < b.upTo {
				return b.fault
			}
		}
		return NoFault
	}
}

// splitmix folds bytes into a well-mixed 64-bit value.
func splitmix(b []byte) uint64 {
	var h uint64
	for i := 0; i+8 <= len(b); i += 8 {
		h ^= binary.BigEndian.Uint64(b[i:])
		h += 0x9e3779b97f4a7c15
		h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
		h = (h ^ (h >> 27)) * 0x94d049bb133111eb
		h ^= h >> 31
	}
	return h
}
