package sim

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// testWater is the game's water: about a tenth of the world.
var testWater = WaterRules{Scale: 16, Lakes: 180, Rivers: 40, Reach: 450}

// drawnWater returns config with water exactly where rows have a '~', by
// putting a map of its own among the remembered ones.
func drawnWater(t *testing.T, config WorldConfig, rows ...string) WorldConfig {
	t.Helper()
	config.Water, config.Seed = WaterRules{Scale: 1}, 1<<63
	m := &waterMap{width: config.Width, height: config.Height, wet: make([]bool, int(config.Width*config.Height))}
	for y, row := range rows {
		for x, c := range row {
			m.wet[y*int(config.Width)+x] = c == '~'
		}
	}
	waterFor(config)
	waterMaps.mu.Lock()
	defer waterMaps.mu.Unlock()
	key := waterKey{config.Width, config.Height, config.Seed, config.Water}
	drawn := waterMaps.byKey[key]
	old := *drawn
	*drawn = *m
	t.Cleanup(func() { *drawn = old })
	return config
}

func drawing(m *waterMap) []string {
	var rows []string
	for y := range m.height {
		row := ""
		for x := range m.width {
			if m.at(pos(x, y)) {
				row += "~"
			} else {
				row += "."
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// pieces counts the parts of the land that cannot be reached from each other.
func pieces(m *waterMap) int {
	seen, n := make([]bool, len(m.wet)), 0
	for i := range m.wet {
		if m.wet[i] || seen[i] {
			continue
		}
		n++
		seen[i] = true
		for queue := []int{i}; len(queue) > 0; queue = queue[1:] {
			m.sides(queue[0], func(j int) {
				if !m.wet[j] && !seen[j] {
					seen[j] = true
					queue = append(queue, j)
				}
			})
		}
	}
	return n
}

func TestWaterLeavesOnePieceOfLand(t *testing.T) {
	total, cells := 0, 0
	for seed := uint64(1); seed <= 60; seed++ {
		for _, rules := range []WaterRules{testWater, {Scale: 12, Lakes: 250, Rivers: 60, Reach: FertilityMax}} {
			config := WorldConfig{Width: 64, Height: 48, Seed: seed, Water: rules}
			m := newWaterMap(config)
			if n := pieces(m); n != 1 {
				t.Fatalf("seed %d %+v: land is in %d pieces", seed, rules, n)
			}
			if again := newWaterMap(config); !reflect.DeepEqual(m, again) {
				t.Fatalf("seed %d: two maps differ", seed)
			}
			if rules != testWater {
				continue
			}
			for _, wet := range m.wet {
				cells++
				if wet {
					total++
				}
			}
		}
	}
	if share := float64(total) / float64(cells); share < 0.04 || share > 0.15 {
		t.Errorf("water covers %.1f%% of the world, want 4%% to 15%%", 100*share)
	}
}

func TestConnectFloodsPocketsAndCutsTheShortestFord(t *testing.T) {
	rows := []string{
		"........~~~~.......",
		"........~~~~.......",
		"........~~.........",
		"........~~~~.......",
		"~~......~~~~.......",
		".~......~~~~.......",
	}
	m := &waterMap{width: 19, height: 6}
	for _, row := range rows {
		for _, c := range row {
			m.wet = append(m.wet, c == '~')
		}
	}
	m.connect()
	rows[2] = "..................."
	rows[5] = "~~......~~~~......."
	if got := drawing(m); !reflect.DeepEqual(got, rows) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(rows, "\n"))
	}
}

func TestWaterBlocksActions(t *testing.T) {
	config := drawnWater(t, movementConfig(),
		".....",
		"..~..",
		".~...",
		".....",
		".....")
	person := personAt(pos(1, 1), 1)
	person.ID, person.Wood, person.Seeds = 1, 10, 3
	state := func() WorldState {
		return WorldState{CreatureIDs: []EntityID{1}, Creatures: map[EntityID]Creature{1: person}, NextEntity: 2}
	}
	for to, want := range map[Position]MoveRejection{
		pos(2, 1): MoveRejectedWater,
		pos(1, 2): MoveRejectedWater,
		pos(2, 2): MoveRejectedCorner, // between two cells of water
		pos(0, 2): MoveAccepted,       // past one
	} {
		s := state()
		if got := validateMoveIntent(config, &s, newStructureCells(config, &s), &moveCandidate{intent: MoveIntent{ActorID: 1, To: to}}, nil); got != want {
			t.Errorf("move to %v: %v, want %v", to, got, want)
		}
	}
	rules := DefaultRules().Work
	for to, want := range map[Position]WorkRejection{
		pos(2, 1): WorkRejectedWater,
		pos(2, 2): WorkRejectedCorner,
		pos(0, 2): WorkAccepted,
	} {
		for _, work := range []workIntents{
			{build: []BuildIntent{{ActorID: 1, To: to}}},
			{plant: []PlantIntent{{ActorID: 1, To: to}}},
		} {
			s := state()
			result, err := resolveWork(config, &s, work, rules)
			if err != nil {
				t.Fatal(err)
			}
			got := WorkAccepted
			for _, o := range result.Outcomes {
				got = o.Result
			}
			if got != want {
				t.Errorf("%+v: %v, want %v", work, got, want)
			}
		}
	}
}

func TestAnimalsIgnoreFoodAcrossWater(t *testing.T) {
	config := drawnWater(t, movementConfig(),
		"..~..",
		"..~..",
		"..~..",
		"..~..",
		".....")
	intents := func(water WorldConfig, creatures ...Creature) Intents {
		w := NewWorld("water", water)
		for _, c := range creatures {
			w.AddCreature(c)
		}
		w.AddPlant(Plant{Position: pos(3, 1), Energy: 5, Health: 1})
		return newBehavior(water, w.State(), DefaultBehaviorRules()).generate()
	}
	dry := movementConfig()
	hungry := herbivoreAt(pos(1, 1))
	hungry.Energy = 10
	if got := intents(dry, hungry); len(got.Move) != 1 || got.Move[0].To.X != 2 {
		t.Fatalf("on dry land %+v, want a step toward the plant", got)
	}
	w := NewWorld("water", config)
	w.AddCreature(herbivoreAt(pos(1, 1)))
	w.AddPlant(Plant{Position: pos(3, 1), Energy: 5, Health: 1})
	b := newBehavior(config, w.State(), DefaultBehaviorRules())
	if _, _, found := b.nearest(pos(1, 1), 3, b.sensedFrom(pos(1, 1), b.plantsAtCell)); found {
		t.Error("a herbivore goes for a plant across the river")
	}
	if _, _, found := b.nearest(pos(3, 4), 3, b.sensedFrom(pos(3, 4), b.plantsAtCell)); !found {
		t.Error("a herbivore on the plant's side does not go for it")
	}
	// Water hides nothing: prey still sees a predator on the far bank.
	if !b.sees(pos(1, 1), pos(3, 1)) {
		t.Error("water hides the far bank")
	}
	predator := Creature{Kind: KindPredator, Position: pos(3, 1), Energy: 10, Health: 1}
	got := intents(config, herbivoreAt(pos(1, 1)), predator)
	if len(got.Move) == 0 || got.Move[0].ActorID != 1 || got.Move[0].To.X != 0 {
		t.Errorf("%+v, want the herbivore to step away from the predator", got)
	}
}

// A world with everything in it keeps off the water: every commit checks, so
// running is enough. It also continues the same from a checkpoint.
func TestWetWorldRunsAndResumes(t *testing.T) {
	ticks := 400
	if testing.Short() {
		ticks = 80
	}
	e := DefaultExperiment()
	for seed := uint64(1); seed <= 3; seed++ {
		config := e.Config
		config.Width, config.Height, config.RegionWidth, config.RegionHeight = 40, 40, 40, 40
		config.Seed, config.Water, config.InitialPlants = seed, testWater, 300
		rules := e.Rules
		rules.Environment.Fertility = FertilityRules{Scale: 10, Threshold: 400}
		rules.Trees = TreeRules{Floor: 40, PerTick: 2, Wood: 5}
		rules.Environment.Fertility.Rock = testRock
		rules.Outcrops = OutcropRules{Floor: 20, PerTick: 2, Stone: 5}
		rules.Immigration.Herbivore = Immigration{Floor: 60, PerTick: 4, Energy: 20}
		rules.Immigration.Predator = Immigration{Floor: 15, PerTick: 4, Energy: 20}
		w, err := NewPopulatedWorld("wet", config, e.Initial, WithRules(rules), WithBehavior(e.Behavior))
		if err != nil {
			t.Fatal(err)
		}
		if m := waterFor(config); !strings.Contains(strings.Join(drawing(m), ""), "~") {
			t.Fatalf("seed %d has no water", seed)
		}
		var joins []Join
		for p := PlayerID(1); p <= 30; p++ {
			joins = append(joins, Join{Player: p})
		}
		if _, err := w.StepWith(TickInputs{Joins: joins}); err != nil {
			t.Fatal(err)
		}
		var resumed *World
		for tick := range ticks {
			if err := w.Step(); err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if tick == ticks/2 {
				cp, err := w.Checkpoint()
				if err != nil {
					t.Fatal(err)
				}
				if resumed, err = Restore(cp); err != nil {
					t.Fatal(err)
				}
			} else if resumed != nil {
				if err := resumed.Step(); err != nil {
					t.Fatal(err)
				}
			}
		}
		if resumed.StateHash() != w.StateHash() {
			t.Errorf("seed %d: the resumed world differs", seed)
		}
	}
}

func TestNothingIsValidInWater(t *testing.T) {
	config := drawnWater(t, movementConfig(), "~....")
	for name, add := range map[string]func(*World){
		"creature":  func(w *World) { w.AddCreature(herbivoreAt(pos(0, 0))) },
		"plant":     func(w *World) { w.AddPlant(Plant{Position: pos(0, 0), Energy: 5, Health: 1}) },
		"structure": func(w *World) { w.AddStructure(Structure{Kind: StructureDoor, Position: pos(0, 0), Wood: 3}) },
	} {
		w := NewWorld("water", config)
		add(w)
		if err := validateState(config, w.State()); err == nil || !strings.Contains(err.Error(), "in the water") {
			t.Errorf("%s in the water: error %v", name, err)
		}
		region := Region{Bounds: Rect{MaxX: 5, MaxY: 5}}
		in, err := NewRegionInput(config, w.State(), region, 5)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := GenerateRegion(config, DefaultBehaviorRules(), in); err == nil || !strings.Contains(err.Error(), "in the water") {
			t.Errorf("region with a %s in the water: error %v", name, err)
		}
	}
}

func TestInvalidWaterFailsTheTick(t *testing.T) {
	for _, rules := range []WaterRules{{Scale: -1}, {Scale: 5, Lakes: -1}, {Scale: 5, Rivers: FertilityMax + 1}, {Scale: 5, Reach: -1}} {
		config := movementConfig()
		config.Water = rules
		w := NewWorld("water", config)
		if err := w.Step(); err == nil {
			t.Errorf("%+v: the tick ran", rules)
		}
		if _, err := Water(config); err == nil {
			t.Errorf("%+v: got a map", rules)
		}
	}
	config := movementConfig()
	config.Width, config.Height, config.Water = 1<<20, 1<<20, testWater
	if _, err := Water(config); err == nil {
		t.Error("a map of 2^40 cells was built")
	}
}

// The maps of neighboring seeds, and of different kinds, have nothing to do
// with each other. They were once the same map, moved over by a lattice point.
func TestNoiseMapsDiffer(t *testing.T) {
	draw := func(seed uint64, kind DecisionKind) []int64 {
		return newValueNoise(WorldConfig{Width: 64, Height: 64, Seed: seed}, 4, kind).lattice
	}
	maps := map[string][]int64{}
	for seed := range uint64(4) {
		for _, kind := range []DecisionKind{DecisionKindFertility, DecisionKindLakes, DecisionKindRivers, DecisionKindRock} {
			maps[fmt.Sprintf("seed %d, kind %d", seed, kind)] = draw(seed, kind)
		}
	}
	for a, m := range maps {
		for b, n := range maps {
			if a == b {
				continue
			}
			for shift := range 12 {
				same := 0
				for i := shift; i < len(m); i++ {
					if m[i] == n[i-shift] {
						same++
					}
				}
				// By chance, one point in 1024 agrees.
				if same > 5 {
					t.Errorf("%s is %s moved over by %d: %d of %d points agree", a, b, shift, same, len(m)-shift)
				}
			}
		}
	}
}
