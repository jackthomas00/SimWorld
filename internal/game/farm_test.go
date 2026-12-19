package game

import (
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// farmWorld is the game world with no animals, every cell fertile or every
// cell barren, and bare ground inside a closed box of walls: width x height
// cells with the top left one at (farmAt, farmAt). It is small, because a big
// meadow fills up with plants that are slow to step and mean nothing here.
func farmWorld(t *testing.T, seed uint64, meadow bool, growth int64, width, height int32) (*sim.World, []sim.Position) {
	s := DefaultWorldSettings()
	s.Herbivores, s.Predators, s.HerbivoreFloor, s.PredatorFloor, s.Plants, s.Trees = 0, 0, 0, 0, 0, 0
	s.PlantGrowth, s.Water = growth, sim.WaterRules{}
	s.Fertility.Threshold = sim.FertilityMax
	if meadow {
		s.Fertility.Threshold = 0
	}
	w, err := NewWorld(seed, farmSize, s)
	if err != nil {
		t.Fatal(err)
	}
	var inside []sim.Position
	for y := int32(farmAt - 1); y <= farmAt+height; y++ {
		for x := int32(farmAt - 1); x <= farmAt+width; x++ {
			p := sim.Position{X: x, Y: y}
			if x == farmAt-1 || y == farmAt-1 || x == farmAt+width || y == farmAt+height {
				w.AddStructure(sim.Structure{Kind: sim.StructureWall, Position: p, Wood: s.Work.WallWood})
			} else {
				inside = append(inside, p)
			}
		}
	}
	return w, inside
}

const (
	farmDays = 6 // how many days and nights the measurements last
	farmSize = 9 // the worlds' width and height
	farmAt   = 2
)

// slaughter takes herbivores out of w until at most keep are left, the oldest
// first, and returns the world without them and how many they were.
func slaughter(w *sim.World, keep int) (*sim.World, int, error) {
	cp, err := w.Checkpoint()
	if err != nil {
		return nil, 0, err
	}
	taken := max(0, len(cp.State.CreatureIDs)-keep)
	for _, id := range cp.State.CreatureIDs[:taken] {
		delete(cp.State.Creatures, id)
	}
	cp.State.CreatureIDs = cp.State.CreatureIDs[taken:]
	w, err = sim.Restore(cp)
	return w, taken, err
}

// TestFarms is a tuning tool, not a test: with FARM=1 it prints how long
// penned herbivores live off what is planted for them, and how long someone
// sealed in with a farm does. Nothing else is in these worlds: that walls keep
// predators out is tested in internal/sim.
//
//	FARM=1 go test ./internal/game -run TestFarms -v
func TestFarms(t *testing.T) {
	if os.Getenv("FARM") == "" {
		t.Skip("set FARM=1")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(800)) // tiny worlds, many ticks: collecting took most of the time
	const seeds = 12
	day := int(DefaultWorldSettings().Night.Cycle)
	// Rows run at the same time, so they are printed in no fixed order. slots
	// leaves a few cores free.
	slots := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)-2))
	each := func(f func(seed uint64)) {
		var wg sync.WaitGroup
		for seed := uint64(1); seed <= seeds; seed++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				f(seed)
			}()
		}
		wg.Wait()
	}
	var rows sync.WaitGroup
	row := func(f func() string) {
		rows.Add(1)
		go func() { defer rows.Done(); fmt.Print(f()) }()
	}

	soil := map[bool]string{false: "barren", true: "meadow"}
	type pen struct {
		meadow             bool
		herd, start, daily int
		growth             int64 // what a plant gains in a tick
		eaten              bool  // the keeper takes what is over the herd each morning
	}
	var pens []pen
	growth := DefaultWorldSettings().PlantGrowth
	for _, herd := range []int{2, 5} {
		for _, start := range []int{15, 23 - herd} {
			pens = append(pens,
				pen{false, herd, start, 0, growth, true}, pen{false, herd, start, 10, growth, false},
				pen{false, herd, start, 10, growth, true}, pen{false, herd, start, 10, growth / 2, true})
		}
		pens = append(pens, pen{true, herd, 5, 0, growth, false}, pen{true, herd, 5, 0, growth, true})
	}
	for _, pen := range pens {
		row(func() string {
			var mu sync.Mutex
			var alive [farmDays]int
			var animals, meals int
			each(func(seed uint64) {
				w, inside := farmWorld(t, seed, pen.meadow, pen.growth, 5, 5)
				rng := rand.New(rand.NewPCG(seed, 7))
				// put places n things on free cells of the pen.
				put := func(n int, place func(sim.Position)) {
					held := map[sim.Position]bool{}
					for _, c := range w.CreatureList() {
						held[c.Position] = true
					}
					for _, p := range w.PlantList() {
						held[p.Position] = true
					}
					for _, i := range rng.Perm(len(inside)) {
						if p := inside[i]; n > 0 && !held[p] {
							place(p)
							n--
						}
					}
				}
				plant := func(energy int64) func(sim.Position) {
					return func(p sim.Position) { w.AddPlant(sim.Plant{Position: p, Energy: energy, Health: 1}) }
				}
				put(pen.start, plant(20*EnergyScale)) // grown
				put(pen.herd, func(p sim.Position) {
					w.AddCreature(sim.Creature{Kind: sim.KindHerbivore, Position: p, Energy: 20 * EnergyScale, Health: 1})
				})
				var left [farmDays]int
				taken := 0
				for d := range farmDays {
					for tick := range day {
						if d > 0 && tick == 0 {
							put(pen.daily, plant(DefaultWorldSettings().Work.SeedlingEnergy))
						}
						if err := w.Step(); err != nil {
							t.Error(err)
							return
						}
					}
					left[d] = len(w.CreatureList())
					if pen.eaten {
						var n int
						var err error
						if w, n, err = slaughter(w, pen.herd); err != nil {
							t.Error(err)
							return
						}
						taken += n
					}
				}
				mu.Lock()
				defer mu.Unlock()
				for d, n := range left {
					if n > 0 {
						alive[d]++
					}
				}
				animals, meals = animals+left[farmDays-1], meals+taken
			})
			return fmt.Sprintf("5x5 %s pen, herd %d, %2d plants, %2d seedlings a day, growth %d, surplus eaten %-5v: alive after each day %2d of %d; %4.1f animals at the end, %4.1f eaten a day\n",
				soil[pen.meadow], pen.herd, pen.start, pen.daily, pen.growth, pen.eaten, alive, seeds, float64(animals)/seeds, float64(meals)/seeds/farmDays)
		})
	}

	for _, meadow := range []bool{false, true} {
		for _, cells := range []int32{2, 3} {
			for _, carried := range []int64{0, 1, 10} {
				for _, growth := range []int64{growth, growth / 2} {
					if meadow && growth != DefaultWorldSettings().PlantGrowth {
						continue
					}
					row(func() string {
						var mu sync.Mutex
						var lived, survived int
						var energy int64
						each(func(seed uint64) {
							w, inside := farmWorld(t, seed, meadow, growth, cells, 1)
							cp, err := w.Checkpoint()
							if err != nil {
								t.Error(err)
								return
							}
							rules := newPlayRules(cp.Rules, *cp.Behavior)
							me := w.AddCreature(sim.Creature{
								Kind: sim.KindPerson, Controller: 1, Position: inside[0], Seeds: carried,
								Energy: cp.Rules.People.Energy, Health: cp.Rules.People.Health,
							})
							ses := &session{player: 1, creature: me}
							ticks := 0
							var last int64
							for ; ticks < farmDays*day; ticks++ {
								state := w.State()
								c, ok := state.Creatures[me]
								if !ok {
									break
								}
								last = c.Energy
								g := ground{view: newTickView(rules, w.Config(), state, sim.StateHash{}), state: state, rules: rules}
								ses.hold.now = holdRequest{Use: c.Energy < rules.Full*3/4, Press: &pressRequest{Kind: pressPlant, X: inside[1].X, Y: inside[1].Y}}
								ses.move, ses.feed, ses.gather, ses.build, ses.plant = nil, nil, nil, nil, nil
								g.act(ses)
								var in sim.TickInputs
								if ses.feed != nil {
									in.Feed = []sim.PlayerFeed{{Player: 1, Intent: sim.FeedIntent{ActorID: me, TargetID: ses.feed.Target, Amount: ses.feed.Amount}}}
								}
								if ses.plant != nil {
									in.Plant = []sim.PlayerPlant{{Player: 1, Intent: sim.PlantIntent{ActorID: me, To: *ses.plant}}}
								}
								if _, err := w.StepWith(in); err != nil {
									t.Error(err)
									return
								}
							}
							mu.Lock()
							defer mu.Unlock()
							lived += ticks
							if ticks == farmDays*day {
								survived++
								energy += last
							}
						})
						return fmt.Sprintf("sealed in %d cells on %s ground with %2d seeds, growth %d: %2d of %d live through %d days, at %3.0f%% full; average %5.0f ticks\n",
							cells, soil[meadow], carried, growth, survived, seeds, farmDays,
							100*float64(energy)/float64(max(1, survived))/float64(DefaultWorldSettings().PersonFull), float64(lived)/seeds)
					})
				}
			}
		}
	}
	rows.Wait()
}
