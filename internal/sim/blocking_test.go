package sim

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

// The tests here cover what structures block. "Corner" cells touch
// diagonally at two structures:
//
//	a W
//	W b
func cornerWalls(a, b Position) []Structure {
	return []Structure{
		{Kind: StructureWall, Position: pos(a.X, b.Y), Wood: 2},
		{Kind: StructureWall, Position: pos(b.X, a.Y), Wood: 2},
	}
}

func worldWith(structures []Structure, creatures []Creature, opts ...WorldOption) *World {
	w := NewWorld("blocking", stepConfig(), opts...)
	for _, c := range creatures {
		w.AddCreature(c)
	}
	for _, st := range structures {
		w.AddStructure(st)
	}
	return w
}

func TestCornerBlocked(t *testing.T) {
	walls := map[Position]bool{pos(2, 1): true, pos(1, 2): true, pos(3, 2): true}
	filled := func(p Position) bool { return walls[p] }
	for _, tt := range []struct {
		a, b Position
		want bool
	}{
		{pos(1, 1), pos(2, 2), true},
		{pos(2, 2), pos(1, 1), true},
		{pos(2, 2), pos(3, 1), true},
		{pos(2, 2), pos(3, 3), false}, // one wall beside it
		{pos(2, 2), pos(2, 3), false}, // straight
		{pos(2, 2), pos(2, 2), false}, // same cell
		{pos(1, 1), pos(3, 3), false}, // not neighbors
	} {
		if got := cornerBlocked(tt.a, tt.b, filled); got != tt.want {
			t.Errorf("cornerBlocked(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestStructuresBlockMoves(t *testing.T) {
	walls := append(cornerWalls(pos(2, 2), pos(3, 3)), Structure{Kind: StructureTree, Position: pos(1, 1), Wood: 5})
	for _, tt := range []struct {
		to   Position
		want MoveRejection
	}{
		{pos(1, 1), MoveRejectedStructure}, // a tree
		{pos(3, 2), MoveRejectedStructure}, // a wall
		{pos(3, 3), MoveRejectedCorner},
		{pos(3, 1), MoveAccepted}, // a diagonal past one wall
		{pos(1, 2), MoveAccepted},
	} {
		w := worldWith(walls, []Creature{herbivoreAt(pos(2, 2))})
		state := w.State()
		result, err := resolveMovement(w.Config(), &state, []MoveIntent{{ActorID: 1, To: tt.to}}, MovementRules{})
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Outcomes[0].Result; got != tt.want {
			t.Errorf("move to %v: %v, want %v", tt.to, got, tt.want)
		}
	}
}

func TestClosedCornerBlocksFeeding(t *testing.T) {
	a, b := pos(2, 2), pos(3, 3)
	for walls := range 3 {
		w := worldWith(cornerWalls(a, b)[:walls], []Creature{
			{Kind: KindPredator, Position: a, Energy: 10, Health: 1},
			{Kind: KindHerbivore, Position: b, Energy: 10, Health: 1},
		})
		w.AddPlant(Plant{ID: 50, Position: a, Energy: 10, Health: 1})
		want := FeedAccepted
		if walls == 2 {
			want = FeedRejectedCorner
		}
		for _, intent := range []FeedIntent{{ActorID: 1, TargetID: 2}, {ActorID: 2, TargetID: 50, Amount: 1}} {
			state := w.State()
			result, err := resolveFeeding(movementConfig(), &state, []FeedIntent{intent}, FeedingRules{})
			if err != nil {
				t.Fatal(err)
			}
			if got := result.Outcomes[0].Result; got != want {
				t.Errorf("%d walls, creature %d eats %d: %v, want %v", walls, intent.ActorID, intent.TargetID, got, want)
			}
		}
	}
}

func TestStructuresBlockBirths(t *testing.T) {
	walls := cornerWalls(pos(2, 2), pos(3, 3))
	for to, want := range map[Position]ReproductionRejection{
		pos(3, 2): ReproductionRejectedOccupied,
		pos(3, 3): ReproductionRejectedCorner,
		pos(1, 1): ReproductionAccepted,
	} {
		state := worldWith(walls, []Creature{herbivoreAt(pos(2, 2))}).State()
		result, err := resolveReproduction(stepConfig(), &state, []ReproductionIntent{{ParentID: 1, To: to}}, defaultReproductionRules)
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Outcomes[0].Result; got != want {
			t.Errorf("birth at %v: %v, want %v", to, got, want)
		}
	}
	// Structures are not creatures: they do not make a parent crowded.
	crowd := defaultReproductionRules
	crowd.Herbivore.CrowdLimit = 1
	state := worldWith(walls, []Creature{herbivoreAt(pos(2, 2))}).State()
	result, err := resolveReproduction(stepConfig(), &state, []ReproductionIntent{{ParentID: 1, To: pos(1, 1)}}, crowd)
	if err != nil || result.Outcomes[0].Result != ReproductionAccepted {
		t.Fatalf("birth beside walls: %v, %v", result.Outcomes, err)
	}
}

// Plants and immigrants never land on structures, even when little is free.
func TestPlacementAvoidsStructures(t *testing.T) {
	config := WorldConfig{Width: 20, Height: 20, RegionWidth: 20, RegionHeight: 20, Seed: 3}
	rules := DefaultRules()
	rules.Environment.SproutAttempts = 100
	rules.Immigration.Herbivore = Immigration{Floor: 500, PerTick: 100, Energy: 10}
	w := NewWorld("placement", config, WithRules(rules))
	// One free cell, and a strip just too big to be a room.
	open := pos(1, 1)
	for y := range int32(20) {
		for x := range int32(20) {
			if p := pos(x, y); p != open && y < 14 {
				w.AddStructure(Structure{Kind: StructureTree, Position: p, Wood: 1})
			}
		}
	}
	// Mature, so it seeds every tick if a neighbor is free.
	w.AddPlant(Plant{Position: open, Energy: 1000, Health: 1})
	for range 10 {
		if err := w.Step(); err != nil { // the commit check refuses any overlap
			t.Fatal(err)
		}
	}
	s := w.State()
	plants := 0
	for _, p := range s.Plants {
		if p.Position.Y < 14 {
			plants++
		}
	}
	if plants != 1 || len(s.Creatures) < 50 {
		t.Fatalf("%d plants among the trees and %d creatures, want 1 and about 100", plants, len(s.Creatures))
	}
	for _, c := range s.Creatures {
		if c.Position.Y < 14 {
			t.Fatalf("creature %d appeared among the trees at %v", c.ID, c.Position)
		}
	}
}

// Four walls make a shelter: whatever is inside stays there, and nothing
// outside reaches it, over many ticks of hungry predators.
func TestFourWallsMakeAShelter(t *testing.T) {
	home := pos(5, 5)
	walls := []Structure{
		{Kind: StructureWall, Position: pos(4, 5), Wood: 2}, {Kind: StructureWall, Position: pos(6, 5), Wood: 2},
		{Kind: StructureWall, Position: pos(5, 4), Wood: 2}, {Kind: StructureWall, Position: pos(5, 6), Wood: 2},
	}
	creatures := []Creature{
		{Kind: KindHerbivore, Position: home, Energy: 5, Health: 1},
		{Kind: KindPredator, Position: pos(4, 4), Energy: 1 << 20, Health: 1},
		{Kind: KindPredator, Position: pos(6, 6), Energy: 1 << 20, Health: 1},
		{Kind: KindPredator, Position: pos(8, 5), Energy: 1 << 20, Health: 1},
	}
	behavior := DefaultBehaviorRules()
	behavior.PredatorSatedAt = 0 // never stop hunting
	behavior.PredatorReproduceAt = 1 << 30
	rules := DefaultRules()
	rules.Environment, rules.Aging = EnvironmentRules{}, AgingRules{}

	w := worldWith(walls, creatures, WithRules(rules), WithBehavior(behavior))
	for range 300 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		if c, ok := w.Creature(1); !ok || c.Position != home {
			t.Fatalf("tick %d: sheltered herbivore is %+v (alive %v)", w.Tick(), c, ok)
		}
	}

	// With one wall missing it does not last, so the test above means
	// something.
	w = worldWith(walls[1:], creatures, WithRules(rules), WithBehavior(behavior))
	for range 300 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := w.Creature(1); ok {
		t.Fatal("the herbivore survived without one wall")
	}
}

// A creature does not go for food behind a closed corner: it eats what it can
// reach, or moves on.
func TestGeneratorIgnoresFoodBehindACorner(t *testing.T) {
	generate, err := NewBehaviorGenerator(DefaultBehaviorRules())
	if err != nil {
		t.Fatal(err)
	}
	w := worldWith(cornerWalls(pos(2, 2), pos(3, 3)), []Creature{{Kind: KindHerbivore, Position: pos(2, 2), Energy: 10, Health: 1}})
	w.AddPlant(Plant{ID: 20, Position: pos(3, 3), Energy: 10, Health: 1})
	w.AddPlant(Plant{ID: 21, Position: pos(0, 2), Energy: 10, Health: 1})
	got, err := generate(w.Config(), w.State())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Feed) != 1 || got.Feed[0].TargetID != 21 || len(got.Move) != 1 || got.Move[0].To.X != 1 {
		t.Fatalf("intents %+v, want a step toward plant 21 and a bite of it", got)
	}
}

// woodedWorld is a default ecosystem with structures scattered over it: about
// density per 1000 cells, a third each trees, walls and doors, so corners of every kind occur.
func woodedWorld(t testing.TB, size int32, seed uint64, density int, rules BehaviorRules, opts ...WorldOption) *World {
	t.Helper()
	return wetWoodedWorld(t, size, seed, density, WaterRules{}, rules, opts...)
}

// wetWoodedWorld is a woodedWorld with water.
func wetWoodedWorld(t testing.TB, size int32, seed uint64, density int, water WaterRules, rules BehaviorRules, opts ...WorldOption) *World {
	t.Helper()
	e := DefaultExperiment()
	cells := int(size) * int(size)
	config := e.Config
	config.InitialPlants, config.InitialHerbivores, config.InitialPredators = cells*180/1000, cells*50/1000, cells*8/1000
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = size, size, size, size
	config.Seed, config.Water = seed, water
	w, err := NewPopulatedWorld("wooded", config, e.Initial, append([]WorldOption{WithRules(e.Rules), WithBehavior(rules)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	held := map[Position]bool{}
	if m := waterFor(config); m != nil {
		for i, wet := range m.wet {
			held[pos(int32(i)%size, int32(i)/size)] = wet
		}
	}
	for _, c := range w.CreatureList() {
		held[c.Position] = true
	}
	for _, p := range w.PlantList() {
		held[p.Position] = true
	}
	rng := rand.New(rand.NewPCG(seed, 1))
	for n := cells * density / 1000; n > 0; {
		p := pos(rng.Int32N(size), rng.Int32N(size))
		if held[p] {
			continue
		}
		held[p] = true
		st := Structure{Kind: StructureKind(1 + n%6), Position: p, Wood: 3}
		if st.Kind == StructureOutcrop {
			st.Wood, st.Stone = 0, 3
		}
		w.AddStructure(st)
		n--
	}
	return w
}

// The sequential, parallel and region generators agree in a world full of
// structures and people, under rules that read every distance the halo covers, and the
// generator never asks for something a structure blocks.
func TestGeneratorsAgreeAmongStructuresAndPeople(t *testing.T) {
	seeds, ticks := []uint64{1, 2, 3}, 60
	if testing.Short() {
		seeds, ticks = seeds[:1], 15
	}
	for _, rules := range []BehaviorRules{DefaultBehaviorRules(), herdRules(), nightRules()} {
		sequential, err := NewBehaviorGenerator(rules)
		if err != nil {
			t.Fatal(err)
		}
		for _, seed := range seeds {
			// Odd seeds have water, and fewer structures.
			water, density := WaterRules{}, 200
			if seed%2 == 1 {
				water, density = testWater, 80
			}
			w := wetWoodedWorld(t, 32, seed, density, water, rules)
			rng := rand.New(rand.NewPCG(seed, 2))
			for range ticks {
				snapshot := w.State()
				want, err := sequential(w.Config(), snapshot)
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range parallelSettings {
					generate, err := NewParallelBehaviorGenerator(rules, p)
					if err != nil {
						t.Fatal(err)
					}
					if got, err := generate(w.Config(), snapshot); err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("seed %d tick %d %+v: intents differ (err %v)", seed, snapshot.Tick, p, err)
					}
				}
				for _, size := range [][2]int32{{1, 1}, {7, 5}, {32, 32}} {
					regions, err := GridRegions(32, 32, size[0], size[1])
					if err != nil {
						t.Fatal(err)
					}
					inputs, err := NewRegionInputs(w.Config(), snapshot, regions, HaloWidth(rules))
					if err != nil {
						t.Fatal(err)
					}
					var parts []Intents
					for _, in := range inputs {
						part, err := GenerateRegion(w.Config(), rules, in)
						if err != nil {
							t.Fatal(err)
						}
						parts = append(parts, part)
					}
					if got := MergeIntents(parts); !reflect.DeepEqual(got, want) {
						t.Fatalf("seed %d tick %d regions %v: intents differ", seed, snapshot.Tick, size)
					}
				}

				structures := newStructureCells(w.Config(), &snapshot)
				for _, m := range want.Move {
					from := snapshot.Creatures[m.ActorID].Position
					if structures.filled(m.To) || structures.cornerBlocked(snapshot.Creatures[m.ActorID].Kind, from, m.To) {
						t.Fatalf("seed %d tick %d: creature %d at %v asks to move into or past a structure at %v", seed, snapshot.Tick, m.ActorID, from, m.To)
					}
				}
				for _, r := range want.Reproduce {
					from := snapshot.Creatures[r.ParentID].Position
					if structures.filled(r.To) || structures.cornerBlocked(snapshot.Creatures[r.ParentID].Kind, from, r.To) {
						t.Fatalf("seed %d tick %d: birth from %v blocked at %v", seed, snapshot.Tick, from, r.To)
					}
				}
				// Twelve people walk about at random, and come back when they die.
				var in TickInputs
				walking := controllers(snapshot)
				for player := PlayerID(1); player <= 12; player++ {
					id, ok := walking[player]
					if !ok {
						in.Joins = append(in.Joins, Join{Player: player})
						continue
					}
					at, o := snapshot.Creatures[id].Position, neighborOffsets[rng.IntN(len(neighborOffsets))]
					in.Move = append(in.Move, PlayerMove{Player: player, Intent: MoveIntent{ActorID: id, To: pos(at.X+o[0], at.Y+o[1])}})
				}
				if _, err := w.StepWith(in); err != nil {
					t.Fatal(err)
				}
			}
			if len(w.State().Creatures) == 0 {
				t.Fatalf("seed %d: everything died, so the test compared little", seed)
			}
		}
	}
}

func TestGenerateRegionRejectsBadStructures(t *testing.T) {
	w := woodedWorld(t, 16, 1, 100, DefaultBehaviorRules())
	regions, _ := GridRegions(16, 16, 16, 16)
	for name, tt := range map[string]struct {
		edit func(*RegionInput)
		want string
	}{
		"duplicate ID":     {func(in *RegionInput) { in.Structures[1].ID = in.Structures[0].ID }, "fresh non-zero ID"},
		"creature's ID":    {func(in *RegionInput) { in.Structures[0].ID = in.Creatures[0].ID }, "fresh non-zero ID"},
		"no wood":          {func(in *RegionInput) { in.Structures[0].Wood = 0 }, "hold its material"},
		"outside":          {func(in *RegionInput) { in.Structures[0].Position.X = 16 }, "inside the window"},
		"creature's place": {func(in *RegionInput) { in.Structures[0].Position = in.Creatures[0].Position }, "is inside structure"},
	} {
		t.Run(name, func(t *testing.T) {
			in, err := NewRegionInput(w.Config(), w.State(), regions[0], 3)
			if err != nil {
				t.Fatal(err)
			}
			tt.edit(&in)
			if _, err := GenerateRegion(w.Config(), DefaultBehaviorRules(), in); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("GenerateRegion error = %v, want %q", err, tt.want)
			}
		})
	}
}

func treeRules() Rules {
	rules := DefaultRules()
	rules.Trees = TreeRules{Floor: 12, PerTick: 2, Wood: 10}
	rules.Environment.Fertility = FertilityRules{Scale: 5, Threshold: 500}
	return rules
}

func TestTreesStartAtTheFloorOnBarrenGround(t *testing.T) {
	config := WorldConfig{Width: 24, Height: 24, RegionWidth: 24, RegionHeight: 24, InitialPlants: 60, InitialHerbivores: 20, InitialPredators: 2, Seed: 4}
	rules := treeRules()
	w, err := NewPopulatedWorld("trees", config, DefaultExperiment().Initial, WithRules(rules), WithBehavior(DefaultBehaviorRules()))
	if err != nil {
		t.Fatal(err)
	}
	onlyOnBarrenGround := func() {
		t.Helper()
		fertility, err := newFertilityMap(config, rules.Environment.Fertility)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range w.StructureList() {
			if st.Kind != StructureTree || st.Wood != 10 || fertility.fertile(st.Position) {
				t.Fatalf("structure %+v is not a full tree on barren ground", st)
			}
		}
	}
	if n := len(w.StructureList()); n != 12 {
		t.Fatalf("world starts with %d trees, want 12", n)
	}
	onlyOnBarrenGround()
	before := w.State().Structures
	for range 50 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(w.State().Structures, before) {
		t.Fatal("trees changed although none was missing")
	}

	// Cut down to three: they grow back, at most two a tick, and stop at the
	// floor. Walls do not count as trees.
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range cp.State.StructureIDs[3:] {
		delete(cp.State.Structures, id)
	}
	cp.State.StructureIDs = cp.State.StructureIDs[:3]
	if w, err = Restore(cp); err != nil {
		t.Fatal(err)
	}
	last := 3
	for range 60 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		n := len(w.StructureList())
		if n < last || n > last+2 {
			t.Fatalf("tick %d: %d trees after %d", w.Tick(), n, last)
		}
		last = n
	}
	if last != 12 {
		t.Fatalf("%d trees after 60 ticks, want 12", last)
	}
	onlyOnBarrenGround()
}

func TestTreeRulesAreValidated(t *testing.T) {
	for _, bad := range []TreeRules{{Floor: -1}, {Floor: 1, Wood: 1}, {Floor: 1, PerTick: MaxTreesPerTick + 1, Wood: 1}, {Floor: 1, PerTick: 1}} {
		rules := DefaultRules()
		rules.Trees = bad
		w := NewWorld("bad", stepConfig(), WithRules(rules))
		if err := assertStepFails(t, w, "environment"); !strings.Contains(err.Error(), "tree") {
			t.Fatalf("%+v: %v", bad, err)
		}
		if _, err := NewPopulatedWorld("bad", stepConfig(), InitialEnergy{}, WithRules(rules)); err == nil {
			t.Fatalf("NewPopulatedWorld accepted %+v", bad)
		}
	}
	rules := DefaultRules()
	rules.Trees = TreeRules{Floor: 101, PerTick: 1, Wood: 1}
	if _, err := NewPopulatedWorld("full", stepConfig(), InitialEnergy{}, WithRules(rules)); err == nil || !strings.Contains(err.Error(), "do not fit") {
		t.Fatalf("101 trees on 100 cells: %v", err)
	}
}

func TestTreeGrowthAllocationFailureRollsBack(t *testing.T) {
	rules := Rules{Trees: TreeRules{Floor: 50, PerTick: 50, Wood: 1}, Reproduction: defaultReproductionRules}
	w := NewWorld("full", stepConfig(), WithRules(rules))
	w.AddStructure(Structure{ID: ^EntityID(0) - 2, Kind: StructureWall, Position: pos(1, 1), Wood: 1})
	assertStepFails(t, w, "environment")
}
