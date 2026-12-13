package distrib

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

const testDeadline = 50 * time.Millisecond

// faultWorld runs a world whose region 0 starts on a FaultExecutor and
// whose other executor is honest, next to a sequential world.
type faultWorld struct {
	t          *testing.T
	world      *sim.World
	sequential *sim.World
	co         *Coordinator
	fault      *FaultExecutor
}

func newFaultWorld(t *testing.T, script func(WorkID) Fault, executors int, opts Options) *faultWorld {
	t.Helper()
	const size, seed = 30, 2
	fw := &faultWorld{t: t, sequential: newWorld(t, size, seed)}
	fw.fault = &FaultExecutor{Inner: LocalExecutor{}, Script: script}
	all := []Executor{fw.fault}
	for range executors - 1 {
		all = append(all, LocalExecutor{})
	}
	opts.WorldID, opts.Executors = "distrib", all
	if opts.RegionWidth == 0 {
		opts.RegionWidth, opts.RegionHeight = 15, 15
	}
	if opts.Deadline == 0 {
		opts.Deadline = testDeadline
	}
	co, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	fw.co = co
	fw.fault.Deliver = co.Deliver
	fw.world = newWorld(t, size, seed, sim.WithBehaviorExecutor(co.Generate))
	return fw
}

// step advances both worlds one tick and checks they still agree.
func (fw *faultWorld) step() {
	fw.t.Helper()
	if err := fw.sequential.Step(); err != nil {
		fw.t.Fatal(err)
	}
	if err := fw.world.Step(); err != nil {
		fw.t.Fatalf("tick %d: %v", fw.sequential.State().Tick, err)
	}
	if fw.world.StateHash() != fw.sequential.StateHash() {
		fw.t.Fatalf("hash diverged at tick %d", fw.sequential.State().Tick)
	}
}

// once fires fault on the first attempt for region 0 at the given tick.
func once(tick sim.Tick, fault Fault) func(WorkID) Fault {
	var mu sync.Mutex
	fired := false
	return func(id WorkID) Fault {
		mu.Lock()
		defer mu.Unlock()
		if !fired && id.Tick == tick && id.Region == 0 {
			fired = true
			return fault
		}
		return NoFault
	}
}

// eventually waits for cond, which late answers make asynchronous.
func eventually(t *testing.T, what string, cond func() bool, co ...*Coordinator) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if cond() {
			return
		}
	}
	for _, c := range co {
		t.Logf("stats %+v", c.Stats())
	}
	t.Fatalf("never: %s", what)
}

// Faults that the coordinator recovers from: the run matches the sequential
// one at every tick, and the counters show what happened.
func TestRecoverableFaults(t *testing.T) {
	tests := []struct {
		fault Fault
		want  func(Stats) bool
	}{
		{Drop, func(s Stats) bool { return s.Timeouts == 1 && s.Retries == 1 && s.Stale == 0 }},
		{Delay, func(s Stats) bool { return s.Timeouts == 1 && s.Retries == 1 && s.Stale == 1 }},
		{Duplicate, func(s Stats) bool { return s.Duplicates == 1 && s.Retries == 0 }},
		{StaleEpoch, func(s Stats) bool { return s.Stale == 1 && s.Retries == 1 }},
		{Fail, func(s Stats) bool { return s.Errors == 1 && s.Retries == 1 }},
	}
	for _, tt := range tests {
		t.Run(tt.fault.String(), func(t *testing.T) {
			fw := newFaultWorld(t, once(3, tt.fault), 2, Options{})
			for range 10 {
				fw.step()
			}
			if fw.fault.Applied()[tt.fault] != 1 {
				t.Fatalf("fault applied %d times", fw.fault.Applied()[tt.fault])
			}
			eventually(t, "the expected stats", func() bool { return tt.want(fw.co.Stats()) }, fw.co)
			if st := fw.co.Stats(); st.FailedTicks != 0 || st.Conflicts != 0 || st.Malformed != 0 {
				t.Fatalf("stats %+v", st)
			}
		})
	}
}

// A late answer that arrives after its tick is over is stale too, and does
// not affect the next tick.
func TestLateAnswerAfterTheTick(t *testing.T) {
	release := make(chan struct{})
	slow := executorFunc(func(ctx context.Context, task Task) (Result, error) {
		r, err := LocalExecutor{}.Compute(ctx, task)
		if task.ID.Tick == 2 && task.ID.Region == 0 && task.ID.Epoch == 3 {
			<-release // answer only once the coordinator has moved on
		}
		return r, err
	})
	fw := newFaultWorld(t, nil, 2, Options{})
	fw.co.opts.Executors[0] = slow
	for range 4 {
		fw.step()
	}
	close(release)
	eventually(t, "a stale late answer", func() bool { return fw.co.Stats().Stale == 1 })
	fw.co.Deliver(Result{Version: ProtocolVersion, ID: WorkID{WorldID: "distrib", Tick: 1}})
	if fw.co.Stats().Stale != 2 {
		t.Fatalf("a result for a past tick was not stale: %+v", fw.co.Stats())
	}
	fw.step()
}

// A duplicate that disagrees with the accepted result fails the tick, which
// leaves the full committed state as it was. The tick then succeeds when
// stepped again.
func TestConflictingDuplicateFailsTheTick(t *testing.T) {
	fw := newFaultWorld(t, once(3, ConflictingDuplicate), 2, Options{})
	for range 3 {
		fw.step()
	}
	before := fw.world.State()
	err := fw.world.Step()
	if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrRejected) {
		t.Fatalf("err = %v, want a conflict", err)
	}
	if !reflect.DeepEqual(fw.world.State(), before) {
		t.Fatal("a failed tick changed the committed state")
	}
	if st := fw.co.Stats(); st.FailedTicks != 1 || st.Conflicts+st.Malformed != 1 {
		t.Fatalf("stats %+v", st)
	}
	for range 5 {
		fw.step()
	}
}

func TestRetriesExhaustedFailsTheTick(t *testing.T) {
	always := func(WorkID) Fault { return Fail }
	fw := newFaultWorld(t, always, 1, Options{MaxAttempts: 4, RegionWidth: 30, RegionHeight: 30})
	before := fw.world.State()
	err := fw.world.Step()
	if !errors.Is(err, ErrRetriesExhausted) {
		t.Fatalf("err = %v, want ErrRetriesExhausted", err)
	}
	if !reflect.DeepEqual(fw.world.State(), before) {
		t.Fatal("a failed tick changed the committed state")
	}
	if st := fw.co.Stats(); st.Errors != 4 || st.Attempts != 4 {
		t.Fatalf("stats %+v, want four failed attempts", st)
	}
}

// A crashed worker fails every task it is given. Its regions move to the
// other workers within each tick, and the run is unchanged.
func TestCrashedWorker(t *testing.T) {
	fw := newFaultWorld(t, once(5, Crash), 3, Options{RegionWidth: 10, RegionHeight: 10})
	for range 40 {
		fw.step()
	}
	applied := fw.fault.Applied()[Crash]
	// Regions 0, 3 and 6 start on the crashed worker every tick from 5 on
	// (at tick 5 itself, 3 and 6 may be sent before 0 crashes it).
	if applied < 3*34+1 {
		t.Fatalf("crashed worker was asked only %d times", applied)
	}
	if st := fw.co.Stats(); st.Errors != uint64(applied) || st.FailedTicks != 0 {
		t.Fatalf("stats %+v", st)
	}
}

// A Live report keeps down executors out of the first attempts.
func TestLiveReportSkipsDownExecutors(t *testing.T) {
	always := func(WorkID) Fault { return Crash }
	fw := newFaultWorld(t, always, 3, Options{RegionWidth: 10, RegionHeight: 10, Live: func() []bool { return []bool{false, true, true} }})
	for range 10 {
		fw.step()
	}
	if n := fw.fault.Applied()[Crash]; n != 0 {
		t.Fatalf("the down executor was asked %d times", n)
	}
}

// Random fault schedules over hundreds of ticks. A tick may fail (a
// conflicting duplicate, or retries running out); it must then leave the
// full committed state unchanged, and stepping again must eventually
// succeed. Every committed tick matches the sequential run.
func TestRandomFaultSchedules(t *testing.T) {
	ticks, seeds := 300, []uint64{1, 2, 3}
	if testing.Short() {
		ticks, seeds = 60, seeds[:1]
	}
	rates := map[Fault]int{Drop: 10, Delay: 10, Duplicate: 30, ConflictingDuplicate: 5, StaleEpoch: 20, Fail: 30}
	for _, seed := range seeds {
		const size, worldSeed = 30, 3
		sequential := newWorld(t, size, worldSeed)
		var faults []*FaultExecutor
		var executors []Executor
		for i := range 4 {
			f := &FaultExecutor{Inner: LocalExecutor{}, Script: RandomSchedule(seed*10+uint64(i), rates)}
			faults, executors = append(faults, f), append(executors, f)
		}
		co, err := New(Options{WorldID: "distrib", RegionWidth: 8, RegionHeight: 8, Executors: executors, Deadline: 20 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range faults {
			f.Deliver = co.Deliver
		}
		w := newWorld(t, size, worldSeed, sim.WithBehaviorExecutor(co.Generate))

		failed := 0
		for tick := 1; tick <= ticks; tick++ {
			if err := sequential.Step(); err != nil {
				t.Fatal(err)
			}
			for try := 0; ; try++ {
				if try == 50 {
					t.Fatalf("seed %d tick %d: no success in 50 tries", seed, tick)
				}
				before := w.State()
				err := w.Step()
				if err == nil {
					break
				}
				if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrRejected) && !errors.Is(err, ErrRetriesExhausted) {
					t.Fatalf("seed %d tick %d: unexpected error %v", seed, tick, err)
				}
				if !reflect.DeepEqual(w.State(), before) {
					t.Fatalf("seed %d tick %d: a failed tick changed the committed state", seed, tick)
				}
				failed++
			}
			if w.StateHash() != sequential.StateHash() {
				t.Fatalf("seed %d: hash diverged at tick %d", seed, tick)
			}
		}
		st := co.Stats()
		t.Logf("seed %d: %d failed ticks, stats %+v", seed, failed, st)
		if st.Timeouts == 0 || st.Duplicates == 0 || st.Stale == 0 || st.Errors == 0 {
			t.Fatalf("seed %d: the schedule missed a fault kind: %+v", seed, st)
		}
	}
}

// With one region, the conflicting result arrives through Deliver before
// the honest reply, and is the last region's first result: the coordinator
// must still wait for the attempt's own reply, find the conflict and fail
// the tick, not commit the conflicting intents.
func TestConflictWithTheLastRegionIsCaught(t *testing.T) {
	for _, fault := range []Fault{ConflictingDuplicate, Duplicate} {
		t.Run(fault.String(), func(t *testing.T) {
			fw := newFaultWorld(t, once(2, fault), 1, Options{RegionWidth: 30, RegionHeight: 30, Deadline: 5 * time.Second})
			// Hold the reply back, so the delivered result is handled first,
			// alone: correct code waits for the reply whatever the timing.
			faulty := fw.fault
			fw.co.opts.Executors[0] = executorFunc(func(ctx context.Context, task Task) (Result, error) {
				r, err := faulty.Compute(ctx, task)
				if task.ID.Tick == 2 {
					time.Sleep(20 * time.Millisecond)
				}
				return r, err
			})
			fw.step()
			fw.step()
			before := fw.world.State()
			err := fw.world.Step()
			st := fw.co.Stats()
			if fault == Duplicate {
				if err != nil || st.Duplicates != 1 {
					t.Fatalf("err %v, stats %+v", err, st)
				}
				return
			}
			if !errors.Is(err, ErrConflict) || st.Conflicts != 1 {
				t.Fatalf("err %v, stats %+v; want a conflict", err, st)
			}
			if !reflect.DeepEqual(fw.world.State(), before) {
				t.Fatal("a failed tick changed the committed state")
			}
		})
	}
}

// An executor that failed earlier in the tick is skipped by later retries.
// Region 1's executor fails first; region 0's executor fails after that,
// and region 0's retry must skip executor 1 and go to executor 2.
func TestRetriesSkipExecutorsThatFailedThisTick(t *testing.T) {
	var co *Coordinator
	fail1 := executorFunc(func(ctx context.Context, task Task) (Result, error) { return Result{}, ErrInjected })
	fail0 := executorFunc(func(ctx context.Context, task Task) (Result, error) {
		for co.Stats().Errors == 0 {
			time.Sleep(time.Millisecond)
		}
		return Result{}, ErrInjected
	})
	var err error
	co, err = New(Options{WorldID: "distrib", RegionWidth: 15, RegionHeight: 30, Deadline: 5 * time.Second,
		Executors: []Executor{fail0, fail1, LocalExecutor{}}})
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, 30, 2, sim.WithBehaviorExecutor(co.Generate))
	if err := w.Step(); err != nil {
		t.Fatal(err)
	}
	if st := co.Stats(); st.Attempts != 4 || st.Errors != 2 {
		t.Fatalf("stats %+v, want 4 attempts and 2 errors", st)
	}
}
