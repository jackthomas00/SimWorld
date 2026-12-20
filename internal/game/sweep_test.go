package game

import (
	"fmt"
	"os"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// sweepStats describe a world's crowding at one tick. Boxed is the share of
// herbivores with no free neighboring cell. Taken is the share of the cells
// next to herbivores that hold a creature, a tree or a wall: how often a player in a random
// herbivore's place would be blocked stepping in a random direction.
type sweepStats struct {
	coexist                  bool
	herbivores, predators    int
	occupied, boxed, freeAvg float64
	taken                    float64
	plantsPerFertile         float64
}

func measure(w *sim.World, s WorldSettings) sweepStats {
	st := w.State()
	cfg := w.Config()
	occ := map[sim.Position]bool{}
	var r sweepStats
	for _, c := range st.Creatures {
		if c.IsAlive() {
			occ[c.Position] = true
			switch c.Kind {
			case sim.KindHerbivore:
				r.herbivores++
			case sim.KindPredator:
				r.predators++
			}
		}
	}
	r.occupied = float64(len(occ)) / float64(cfg.Width*cfg.Height) // creatures only
	for _, structure := range st.Structures {
		occ[structure.Position] = true
	}
	free, boxed, inBounds := 0, 0, 0
	for _, c := range st.Creatures {
		if !c.IsAlive() || c.Kind != sim.KindHerbivore {
			continue
		}
		n := 0
		for dy := int32(-1); dy <= 1; dy++ {
			for dx := int32(-1); dx <= 1; dx++ {
				p := sim.Position{X: c.Position.X + dx, Y: c.Position.Y + dy}
				if (dx == 0 && dy == 0) || !p.InBounds(cfg.Width, cfg.Height) {
					continue
				}
				inBounds++
				if !occ[p] {
					n++
				}
			}
		}
		free += n
		if n == 0 {
			boxed++
		}
	}
	if r.herbivores > 0 {
		r.freeAvg = float64(free) / float64(r.herbivores)
		r.boxed = float64(boxed) / float64(r.herbivores)
		r.taken = 1 - float64(free)/float64(inBounds)
	}
	fert, _ := sim.Fertility(cfg, s.Fertility)
	rocky, _ := sim.Rock(cfg, s.Fertility.Rock)
	nf := 0
	for i, v := range fert {
		if v >= s.Fertility.Threshold && (rocky == nil || !rocky[i]) {
			nf++
		}
	}
	r.plantsPerFertile = float64(len(st.Plants)) / float64(nf)
	r.coexist = r.herbivores > 0 && r.predators > 0
	return r
}

// TestDefaultWorldIsSparse pins what the game's world settings are for: a
// player can move, even inside a herd. Before herbivores spread out, 43% of
// the cells next to one were taken on average; the bound here is 28% at any
// sample. It was 25% before trees, which the measure counts too: they add 2 to
// 3 points. See docs/game-history.md.
func TestDefaultWorldIsSparse(t *testing.T) {
	if testing.Short() {
		t.Skip("runs four 64x64 worlds for 600 ticks")
	}
	s := DefaultWorldSettings()
	for seed := uint64(1); seed <= 4; seed++ {
		w, err := NewWorld(seed, 64, s)
		if err != nil {
			t.Fatal(err)
		}
		for tick := 1; tick <= 600; tick++ {
			if err := w.Step(); err != nil {
				t.Fatal(err)
			}
			if tick%100 != 0 {
				continue
			}
			m := measure(w, s)
			if m.herbivores == 0 {
				t.Fatalf("seed %d tick %d: herbivores died out", seed, tick)
			}
			if m.boxed > 0.05 || m.occupied > 0.15 || m.taken > 0.28 {
				t.Errorf("seed %d tick %d: %.1f%% of herbivores boxed in, %.1f%% of cells occupied, %.1f%% of neighboring cells taken; want at most 5%%, 15%% and 28%%",
					seed, tick, 100*m.boxed, 100*m.occupied, 100*m.taken)
			}
		}
	}
}

// TestDefaultWorldKeepsBothKinds pins the population floors: whatever the
// ecosystem does, neither kind is ever absent, and a kind below its floor
// climbs back within 50 ticks (over seeds 1-24 and 3000 ticks, the longest was 5).
func TestDefaultWorldKeepsBothKinds(t *testing.T) {
	if testing.Short() {
		t.Skip("runs four 64x64 worlds for 1500 ticks")
	}
	const size, ticks, maxBelow = 64, 1500, 50
	s := DefaultWorldSettings()
	floors := map[sim.EntityKind]int{
		sim.KindHerbivore: s.HerbivoreFloor * size * size / 1000,
		sim.KindPredator:  s.PredatorFloor * size * size / 1000,
	}
	for seed := uint64(1); seed <= 4; seed++ {
		w, err := NewWorld(seed, size, s)
		if err != nil {
			t.Fatal(err)
		}
		below := map[sim.EntityKind]int{}
		for tick := 1; tick <= ticks; tick++ {
			if err := w.Step(); err != nil {
				t.Fatal(err)
			}
			living := map[sim.EntityKind]int{}
			for _, c := range w.State().Creatures {
				if c.IsAlive() {
					living[c.Kind]++
				}
			}
			for kind, floor := range floors {
				if living[kind] == 0 {
					t.Fatalf("seed %d tick %d: no living %v", seed, tick, kind)
				}
				if living[kind] < floor {
					below[kind]++
				} else {
					below[kind] = 0
				}
				if below[kind] > maxBelow {
					t.Fatalf("seed %d tick %d: %v below their floor of %d for %d ticks", seed, tick, kind, floor, below[kind])
				}
			}
		}
	}
}

// TestSweep is a tuning tool, not a test: with SWEEP=1 it runs each
// candidate on seeds 1-6 for 1500 ticks and prints averages every 500 ticks.
//
//	SWEEP=1 go test ./internal/game -run TestSweep -v
func TestSweep(t *testing.T) {
	if os.Getenv("SWEEP") == "" {
		t.Skip("set SWEEP=1")
	}
	const size, ticks = 64, 1500
	seeds := []uint64{1, 2, 3, 4, 5, 6}
	candidates := map[string]WorldSettings{"default": DefaultWorldSettings()}
	// Add variants here, for example:
	//   v := DefaultWorldSettings(); v.PredatorCrowdLimit = 3; candidates["pred3"] = v

	for name, s := range candidates {
		type agg struct{ coexist, h, p, occ, boxed, free, taken, ppf float64 }
		samples := map[int]*agg{}
		for _, seed := range seeds {
			w, err := NewWorld(seed, size, s)
			if err != nil {
				t.Fatal(err)
			}
			for tick := 1; tick <= ticks; tick++ {
				if err := w.Step(); err != nil {
					t.Fatal(err)
				}
				if tick%500 != 0 {
					continue
				}
				m := measure(w, s)
				a := samples[tick]
				if a == nil {
					a = &agg{}
					samples[tick] = a
				}
				if m.coexist {
					a.coexist++
				}
				a.h += float64(m.herbivores)
				a.p += float64(m.predators)
				a.occ += m.occupied
				a.boxed += m.boxed
				a.free += m.freeAvg
				a.taken += m.taken
				a.ppf += m.plantsPerFertile
			}
		}
		n := float64(len(seeds))
		for tick := 500; tick <= ticks; tick += 500 {
			a := samples[tick]
			fmt.Printf("%-12s t=%4d coexist %d/%d  herb %5.0f  pred %4.0f  occupied %4.1f%%  boxed %4.1f%%  free neighbors %.1f  taken %4.1f%%  plants/fertile %.2f\n",
				name, tick, int(a.coexist), len(seeds), a.h/n, a.p/n, 100*a.occ/n, 100*a.boxed/n, a.free/n, 100*a.taken/n, a.ppf/n)
		}
	}
}
