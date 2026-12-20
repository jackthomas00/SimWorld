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
// sealed in with a field of each size does. Nothing else is in these worlds: that walls keep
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
		for _, hearth := range []bool{false, true} {
			for plants := 0; plants <= 7; plants++ {
				row(func() string {
					var mu sync.Mutex
					var lived, survived int
					var energy int64
					each(func(seed uint64) {
						ticks, last := liveOffField(t, seed, DefaultWorldSettings(), meadow, hearth, plants, farmDays*day)
						mu.Lock()
						defer mu.Unlock()
						lived += ticks
						if ticks == farmDays*day {
							survived++
							energy += last
						}
					})
					return fmt.Sprintf("sealed in on %s ground with %d plants, hearth %-5v: %2d of %d live through %d days, at %3.0f%% full; average %5.0f ticks\n",
						soil[meadow], plants, hearth, survived, seeds, farmDays,
						100*float64(energy)/float64(max(1, survived))/float64(DefaultWorldSettings().PersonFull), float64(lived)/seeds)
				})
			}
		}
	}
	rows.Wait()
}

// liveOffField seals a person in on one cell with a field around it, of up to 7
// plants that start as seedlings, and returns how many of the ticks they live
// and the energy they have left. They eat when they are less than three quarters
// full and plant a seed wherever a plant is gone. The other cells around them
// are walls.
func liveOffField(t *testing.T, seed uint64, s WorldSettings, meadow, hearth bool, plants, ticks int) (int, int64) {
	w, inside := farmWorld(t, seed, meadow, s.PlantGrowth, 3, 3)
	cp, err := w.Checkpoint()
	if err != nil {
		t.Error(err)
		return 0, 0
	}
	cp.Rules.Feeding.RawShare, cp.Rules.Feeding.CookedShare, cp.Rules.People.Bite = s.RawShare, s.CookedShare, s.PersonBite
	if w, err = sim.Restore(cp); err != nil {
		t.Error(err)
		return 0, 0
	}
	middle := inside[4]
	var field []sim.Position
	for _, p := range inside {
		switch {
		case p == middle:
		case len(field) < plants:
			field = append(field, p)
			w.AddPlant(sim.Plant{Position: p, Energy: s.Work.SeedlingEnergy, Health: 1})
		case hearth:
			hearth = false
			w.AddStructure(sim.Structure{Kind: sim.StructureHearth, Position: p, Wood: s.Work.HearthWood, Stone: s.Work.HearthStone})
		default:
			w.AddStructure(sim.Structure{Kind: sim.StructureWall, Position: p, Wood: s.Work.WallWood})
		}
	}
	rules := newPlayRules(cp.Rules, *cp.Behavior)
	me := w.AddCreature(sim.Creature{
		Kind: sim.KindPerson, Controller: 1, Position: middle, Energy: cp.Rules.People.Energy, Health: cp.Rules.People.Health,
	})
	ses := &session{player: 1, creature: me}
	var last int64
	for tick := range ticks {
		state := w.State()
		c, ok := state.Creatures[me]
		if !ok {
			return tick, 0
		}
		last = c.Energy
		g := ground{view: newTickView(rules, w.Config(), state, sim.StateHash{}), state: state, rules: rules}
		ses.hold.now = holdRequest{Use: c.Energy < rules.Full*3/4}
		for _, p := range field {
			if !g.has(p, viewPlant) {
				ses.hold.now.Press = &pressRequest{Kind: pressPlant, X: p.X, Y: p.Y}
				break
			}
		}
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
			return tick, 0
		}
	}
	return ticks, last
}

// TestFieldCandidates is a tuning tool, not a test: with FIELD=1 it prints how
// many days someone lives off fields of each size for several settings.
//
//	FIELD=1 go test ./internal/game -run TestFieldCandidates -v
func TestFieldCandidates(t *testing.T) {
	if os.Getenv("FIELD") == "" {
		t.Skip("set FIELD=1")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(800))
	const seeds = 4 // nothing in a sealed barren field is random but the IDs
	s := DefaultWorldSettings()
	day := int(s.Night.Cycle)
	slots := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)-2))
	for _, bite := range []int64{EnergyScale, 3 * EnergyScale} {
		for _, share := range []int64{10, 12, 15, 25, 30} {
			s := s
			s.PersonBite, s.RawShare, s.CookedShare = bite, share, share
			var days [8]float64
			var wg sync.WaitGroup
			var mu sync.Mutex
			for plants := range days {
				for seed := uint64(1); seed <= seeds; seed++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						slots <- struct{}{}
						defer func() { <-slots }()
						ticks, _ := liveOffField(t, seed, s, false, false, plants, farmDays*day)
						mu.Lock()
						defer mu.Unlock()
						days[plants] += float64(ticks) / float64(day) / seeds
					}()
				}
			}
			wg.Wait()
			fmt.Printf("bite %3d, %2d%%: days lived with 0 to 7 plants %.1f\n", bite, share, days)
		}
	}
}

// TestFieldsFeedOnePerson pins what a field is worth (docs/g3-plan.md, step 9):
// sealed in with 5 plants, or with 3 and a hearth, someone lives on and stays
// well fed. With a single plant they starve, hearth or not.
func TestFieldsFeedOnePerson(t *testing.T) {
	seeds := uint64(12)
	if testing.Short() {
		seeds = 1
	}
	s := DefaultWorldSettings()
	all := farmDays * int(s.Night.Cycle)
	for seed := uint64(1); seed <= seeds; seed++ {
		for _, tt := range []struct {
			plants int
			hearth bool
			lives  bool
		}{{5, false, true}, {3, true, true}, {1, false, false}, {1, true, false}} {
			t.Run(fmt.Sprintf("seed %d, %d plants, hearth %v", seed, tt.plants, tt.hearth), func(t *testing.T) {
				t.Parallel()
				ticks, energy := liveOffField(t, seed, s, false, tt.hearth, tt.plants, all)
				if lives := ticks == all; lives != tt.lives || lives && energy < s.PersonFull/2 {
					t.Errorf("lived %d of %d ticks, with %d energy left", ticks, all, energy)
				}
			})
		}
	}
}

// TestVillagePlot is a tuning tool, not a test: with PLOT=1 it prints how well
// people live who stand in the village's plot for 3 days and eat from it, with
// and without planting again what they ate up.
//
//	PLOT=1 go test ./internal/game -run TestVillagePlot -v
func TestVillagePlot(t *testing.T) {
	if os.Getenv("PLOT") == "" {
		t.Skip("set PLOT=1")
	}
	const seeds, days = 6, 3
	s := DefaultWorldSettings()
	slots := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)-2))
	for _, people := range []int{2, 4, 8} {
		for _, plants := range []bool{false, true} {
			var wg sync.WaitGroup
			var mu sync.Mutex
			var alive [days]int
			var full float64
			for seed := uint64(1); seed <= seeds; seed++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					slots <- struct{}{}
					defer func() { <-slots }()
					w, v := villageWorld(t, seed)
					cp, err := w.Checkpoint()
					if err != nil {
						t.Error(err)
						return
					}
					rules := newPlayRules(cp.Rules, *cp.Behavior)
					var all []*session
					for i := range people {
						// Two rows across the plot, the ones by the hearth first.
						p := at(v.zone.X+6+[]int32{-1, 1, -4, 4}[i%4], v.zone.Y+6+2*int32(i/4))
						if i/4 == 0 {
							p.Y++
						}
						all = append(all, &session{player: sim.PlayerID(i + 1), creature: w.AddCreature(sim.Creature{
							Kind: sim.KindPerson, Controller: sim.PlayerID(i + 1), Position: p, Energy: s.PersonEnergy, Health: s.PersonHealth,
						})})
					}
					var left [days]int
					var sum float64
					for tick := range days * int(s.Night.Cycle) {
						state := w.State()
						g := ground{view: newTickView(rules, w.Config(), state, sim.StateHash{}), state: state, rules: rules, villages: villages{v}}
						var in sim.TickInputs
						for _, ses := range all {
							c, ok := state.Creatures[ses.creature]
							if !ok {
								continue
							}
							if (tick+1)%int(s.Night.Cycle) == 0 {
								left[tick/int(s.Night.Cycle)]++
							}
							if tick == days*int(s.Night.Cycle)-1 {
								sum += float64(c.Energy) / float64(s.PersonFull)
							}
							ses.hold.now = holdRequest{Use: c.Energy < s.PersonFull*3/4}
							for _, p := range v.plants {
								if plants && near(p, c.Position, 1) && g.planting(c.Position, c.Seeds, pressRequest{X: p.X, Y: p.Y}) != nil {
									ses.hold.now.Press = &pressRequest{Kind: pressPlant, X: p.X, Y: p.Y}
									break
								}
							}
							ses.move, ses.feed, ses.gather, ses.build, ses.plant = nil, nil, nil, nil, nil
							g.act(ses)
							if ses.feed != nil {
								in.Feed = append(in.Feed, sim.PlayerFeed{Player: ses.player, Intent: sim.FeedIntent{ActorID: c.ID, TargetID: ses.feed.Target, Amount: ses.feed.Amount}})
							}
							if ses.plant != nil {
								in.Plant = append(in.Plant, sim.PlayerPlant{Player: ses.player, Intent: sim.PlantIntent{ActorID: c.ID, To: *ses.plant}})
							}
						}
						if _, err := w.StepWith(in); err != nil {
							t.Error(err)
							return
						}
					}
					mu.Lock()
					defer mu.Unlock()
					for d := range left {
						alive[d] += left[d]
					}
					full += sum
				}()
			}
			wg.Wait()
			fmt.Printf("%d people in the plot, planting %-5v: alive after each day %2d of %d, %3.0f%% full at the end\n",
				people, plants, alive, people*seeds, 100*full/float64(max(1, alive[days-1])))
		}
	}
}
