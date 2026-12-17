package game

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// paceStats are what a world looks like to someone standing in it.
type paceStats struct {
	ticks                  int
	alive, deaths          [5]float64 // by kind, summed over ticks
	ages                   [5]float64 // at death, in ticks
	low, peak              [5]int
	below, longest         [5]int // ticks below the floor, now and at worst
	taken, boxed, boxedMax float64
	samples                int
}

// runPace plays a world without players for ticks, after warmup more.
func runPace(t *testing.T, seed uint64, s WorldSettings, warmup, ticks int) paceStats {
	w, err := NewWorld(seed, 64, s)
	if err != nil {
		t.Error(err)
		return paceStats{}
	}
	var r paceStats
	floors := [5]int{sim.KindHerbivore: s.HerbivoreFloor * 4096 / 1000, sim.KindPredator: s.PredatorFloor * 4096 / 1000}
	kinds := []sim.EntityKind{sim.KindHerbivore, sim.KindPredator}
	for _, k := range kinds {
		r.low[k] = 1 << 30
	}
	prev := w.State()
	for i := range warmup + ticks {
		if err := w.Step(); err != nil {
			t.Error(err)
			return r
		}
		cur := w.State()
		if i >= warmup {
			var n [5]int
			for _, c := range cur.Creatures {
				n[c.Kind]++
			}
			for id, c := range prev.Creatures {
				if _, ok := cur.Creatures[id]; !ok {
					r.deaths[c.Kind]++
					r.ages[c.Kind] += float64(c.Age)
				}
			}
			for _, k := range kinds {
				r.alive[k] += float64(n[k])
				r.low[k], r.peak[k] = min(r.low[k], n[k]), max(r.peak[k], n[k])
				if n[k] < floors[k] {
					r.below[k]++
					r.longest[k] = max(r.longest[k], r.below[k])
				} else {
					r.below[k] = 0
				}
			}
			r.ticks++
			if i%100 == 0 {
				m := measure(w, s)
				r.taken += m.taken
				r.boxed += m.boxed
				r.boxedMax = max(r.boxedMax, m.boxed)
				r.samples++
			}
		}
		prev = cur
	}
	return r
}

// TestPaceSweep is a tuning tool, not a test: with PACE=1 it runs each
// candidate on seeds 1-12 and prints how many creatures live, for how long,
// and how many die in a minute within one player's window.
//
//	PACE=1 go test ./internal/game -run TestPaceSweep -v -timeout 60m
func TestPaceSweep(t *testing.T) {
	if os.Getenv("PACE") == "" {
		t.Skip("set PACE=1")
	}
	const warmup, ticks, seeds = 1500, 9000, 12
	type candidate struct {
		name string
		s    WorldSettings
	}
	// Add variants here, for example:
	//   v := DefaultWorldSettings(); v.PredatorFloor = 8; candidates = append(candidates, candidate{"8 predators", v})
	candidates := []candidate{{"default", DefaultWorldSettings()}}
	for _, c := range candidates {
		results := make([]paceStats, seeds)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = runPace(t, uint64(i+1), c.s, warmup, ticks)
			}()
		}
		wg.Wait()
		var a paceStats
		a.low = [5]int{1 << 30, 1 << 30, 1 << 30, 1 << 30, 1 << 30}
		for _, r := range results {
			a.ticks += r.ticks
			a.samples += r.samples
			a.taken += r.taken
			a.boxed += r.boxed
			a.boxedMax = max(a.boxedMax, r.boxedMax)
			for k := range a.alive {
				a.alive[k] += r.alive[k]
				a.deaths[k] += r.deaths[k]
				a.ages[k] += r.ages[k]
				a.low[k], a.peak[k] = min(a.low[k], r.low[k]), max(a.peak[k], r.peak[k])
				a.longest[k] = max(a.longest[k], r.longest[k])
			}
		}
		fmt.Printf("%-26s", c.name)
		for _, k := range []sim.EntityKind{sim.KindHerbivore, sim.KindPredator} {
			n := float64(a.ticks)
			window := float64((2*DefaultViewRadius+1)*(2*DefaultViewRadius+1)) / 4096
			fmt.Printf(" | %-9v %4.0f (%3d-%4d) life %4.0f s, %5.2f deaths/min/view, below %3d",
				k, a.alive[k]/n, a.low[k], a.peak[k], a.ages[k]/max(a.deaths[k], 1)/5, a.deaths[k]/n*300*window, a.longest[k])
		}
		fmt.Printf(" | taken %.0f%%, boxed %.2f%% (%.1f%%)\n", 100*a.taken/float64(a.samples), 100*a.boxed/float64(a.samples), 100*a.boxedMax)
	}
}
