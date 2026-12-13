package distrib

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Benchmarks for the roadmap's milestone 5 measurements:
//
//	go test ./internal/distrib -run '^$' -bench . -benchtime 10x
//
// Remote workers are httptest servers in the same process, so they talk over
// real localhost TCP and gob but share the CPU with the coordinator.

var distribBenchSizes = []int32{160, 320, 640}

const benchRegion = 80 // region edge for the distributed runs

var (
	warmMu  sync.Mutex
	warmCPs = map[int32]sim.Checkpoint{}
)

// warmCheckpoint is a size x size default world after 100 ticks.
func warmCheckpoint(b *testing.B, size int32) sim.Checkpoint {
	b.Helper()
	warmMu.Lock()
	defer warmMu.Unlock()
	if cp, ok := warmCPs[size]; ok {
		return cp
	}
	w := newWorld(b, size, 1)
	for range 100 {
		if err := w.Step(); err != nil {
			b.Fatal(err)
		}
	}
	cp, err := w.Checkpoint()
	if err != nil {
		b.Fatal(err)
	}
	warmCPs[size] = cp
	return cp
}

// timedExecutor measures the time spent in a behavior executor.
type timedExecutor struct {
	inner sim.BehaviorExecutor
	total time.Duration
}

func (t *timedExecutor) generate(c sim.WorldConfig, r sim.BehaviorRules, s sim.WorldState) (sim.Intents, error) {
	start := time.Now()
	in, err := t.inner(c, r, s)
	t.total += time.Since(start)
	return in, err
}

func startBenchWorkers(b *testing.B, n int) ([]Executor, []*RemoteExecutor, []*httptest.Server) {
	b.Helper()
	var executors []Executor
	var remotes []*RemoteExecutor
	var servers []*httptest.Server
	for range n {
		s := httptest.NewServer(NewWorker(WorkerOptions{}))
		b.Cleanup(s.Close)
		r := NewRemoteExecutor(s.URL, nil)
		executors, remotes, servers = append(executors, r), append(remotes, r), append(servers, s)
	}
	return executors, remotes, servers
}

// benchTicks steps a world restored from cp, b.N times from the same state,
// and reports the time spent generating intents.
func benchTicks(b *testing.B, cp sim.Checkpoint, generate sim.BehaviorExecutor, opts ...sim.WorldOption) {
	b.Helper()
	timed := &timedExecutor{inner: generate}
	if generate != nil {
		opts = append(opts, sim.WithBehaviorExecutor(timed.generate))
	}
	for b.Loop() {
		b.StopTimer()
		w, err := sim.Restore(cp, opts...)
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := w.Step(); err != nil {
			b.Fatal(err)
		}
	}
	if generate != nil {
		b.ReportMetric(float64(timed.total.Milliseconds())/float64(b.N), "intent-ms/op")
	}
	b.ReportMetric(float64(len(cp.State.CreatureIDs)), "creatures")
}

// BenchmarkDistributedStep compares one tick across execution modes.
func BenchmarkDistributedStep(b *testing.B) {
	for _, size := range distribBenchSizes {
		cp := warmCheckpoint(b, size)
		b.Run(fmt.Sprintf("size=%d/sequential", size), func(b *testing.B) {
			seq, err := sim.NewBehaviorGenerator(*cp.Behavior)
			if err != nil {
				b.Fatal(err)
			}
			benchTicks(b, cp, func(c sim.WorldConfig, _ sim.BehaviorRules, s sim.WorldState) (sim.Intents, error) {
				return seq(c, s)
			})
		})
		b.Run(fmt.Sprintf("size=%d/parallel-16", size), func(b *testing.B) {
			par, err := sim.NewParallelBehaviorGenerator(*cp.Behavior, sim.Parallelism{Workers: 16})
			if err != nil {
				b.Fatal(err)
			}
			benchTicks(b, cp, func(c sim.WorldConfig, _ sim.BehaviorRules, s sim.WorldState) (sim.Intents, error) {
				return par(c, s)
			})
		})
		b.Run(fmt.Sprintf("size=%d/local-4", size), func(b *testing.B) {
			executors, _ := locals(4)
			co := coordinator(b, "bench", benchRegion, benchRegion, executors...)
			benchTicks(b, cp, co.Generate)
		})
		b.Run(fmt.Sprintf("size=%d/remote-4", size), func(b *testing.B) {
			executors, remotes, _ := startBenchWorkers(b, 4)
			co := coordinator(b, "bench", benchRegion, benchRegion, executors...)
			benchTicks(b, cp, co.Generate)
			var sent, received uint64
			for _, r := range remotes {
				s, rc := r.Bytes()
				sent, received = sent+s, received+rc
			}
			// Bytes include the b.N runs the testing package makes while it
			// sizes b.N, so report per attempt rather than per op.
			st := co.Stats()
			ticks := float64(st.Ticks)
			b.ReportMetric(float64(sent)/ticks/1e6, "MB-sent/tick")
			b.ReportMetric(float64(received)/ticks/1e3, "kB-received/tick")
		})
	}
}

// BenchmarkHaloOverhead reports, per region size, how many entities the
// coordinator ships per entity in the world: every region carries its halo.
// The work is cutting the region inputs.
func BenchmarkHaloOverhead(b *testing.B) {
	const size = 320
	cp := warmCheckpoint(b, size)
	config, rules := cp.Config, *cp.Behavior
	living := len(cp.State.CreatureIDs) + len(cp.State.PlantIDs)
	for _, region := range []int32{10, 20, 40, 80, 160, 320} {
		b.Run(fmt.Sprintf("region=%d", region), func(b *testing.B) {
			regions, err := sim.GridRegions(size, size, region, region)
			if err != nil {
				b.Fatal(err)
			}
			var shipped int
			for b.Loop() {
				inputs, err := sim.NewRegionInputs(config, cp.State, regions, sim.HaloWidth(rules))
				if err != nil {
					b.Fatal(err)
				}
				shipped = 0
				for _, in := range inputs {
					shipped += len(in.Creatures) + len(in.Plants)
				}
			}
			b.ReportMetric(float64(shipped)/float64(living), "shipped/entity")
			b.ReportMetric(float64(len(regions)), "regions")
		})
	}
}

// BenchmarkLostWorker measures a tick at 320² on four workers when one of
// them is gone and the coordinator does not know yet (no health monitor):
// refused connections are retried at once, and a hung worker costs the
// deadline.
func BenchmarkLostWorker(b *testing.B) {
	const size = 320
	cp := warmCheckpoint(b, size)
	b.Run("healthy", func(b *testing.B) {
		executors, _, _ := startBenchWorkers(b, 4)
		benchTicks(b, cp, coordinator(b, "bench", benchRegion, benchRegion, executors...).Generate)
	})
	b.Run("one-refusing", func(b *testing.B) {
		executors, _, servers := startBenchWorkers(b, 4)
		servers[1].Close()
		co := coordinator(b, "bench", benchRegion, benchRegion, executors...)
		benchTicks(b, cp, co.Generate)
		b.ReportMetric(float64(co.Stats().Retries)/float64(co.Stats().Ticks), "retries/tick")
	})
	b.Run("one-hung-deadline-200ms", func(b *testing.B) {
		executors, _, _ := startBenchWorkers(b, 3)
		hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		b.Cleanup(hang.Close)
		executors = append(executors, NewRemoteExecutor(hang.URL, nil))
		co, err := New(Options{WorldID: "bench", RegionWidth: benchRegion, RegionHeight: benchRegion,
			Executors: executors, Deadline: 200 * time.Millisecond})
		if err != nil {
			b.Fatal(err)
		}
		benchTicks(b, cp, co.Generate)
	})
}
