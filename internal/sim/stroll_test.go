package sim

import (
	"reflect"
	"testing"
)

// roamingRules have escape routes and strolling on.
func roamingRules() BehaviorRules {
	rules := DefaultBehaviorRules()
	rules.HerbivoreEscapeSteps = 7
	rules.Stroll = StrollRules{Bout: 10, Walk: 60, StepEvery: 2, Follow: 7}
	return rules
}

func addStructure(state *WorldState, kind StructureKind, at ...Position) {
	for _, p := range at {
		id := EntityID(1<<40 + len(state.StructureIDs))
		state.Structures[id] = Structure{ID: id, Kind: kind, Position: p, Wood: 2}
		state.StructureIDs = append(state.StructureIDs, id)
	}
}

// chase lets herbivore 1 act for ticks while predator 2 rests, and returns
// every cell the herbivore stood in.
func chase(t *testing.T, state WorldState, rules BehaviorRules, ticks int) []Position {
	t.Helper()
	path := []Position{state.Creatures[1].Position}
	for range ticks {
		c := state.Creatures[1]
		if moves := movesOf(generateForTest(t, behaviorConfig(), state, rules), 1); len(moves) > 0 {
			c.Position = moves[0].To
			state.Creatures[1] = c
		}
		state.Tick++
		path = append(path, c.Position)
	}
	return path
}

func TestCorneredHerbivoreSlipsAway(t *testing.T) {
	for name, tt := range map[string]struct {
		herbivore, predator Position
		walls               []Position
	}{
		"corner, predator 1 away": {pos(0, 0), pos(1, 1), nil},
		"corner, predator 2 away": {pos(0, 0), pos(2, 2), nil},
		"corner, predator 3 away": {pos(0, 0), pos(3, 3), nil},
		"edge of the world":       {pos(0, 5), pos(2, 5), nil},
		"behind a tree line":      {pos(5, 5), pos(7, 5), []Position{pos(4, 3), pos(4, 4), pos(4, 5), pos(4, 6), pos(4, 7)}},
	} {
		t.Run(name, func(t *testing.T) {
			state := feedingState([]Creature{herbivore(1, tt.herbivore, 10), predator(2, tt.predator, 10)}, nil)
			addStructure(&state, StructureTree, tt.walls...)
			rules := roamingRules()
			rules.Stroll = StrollRules{}

			path := chase(t, state, rules, 12)
			closest, farthest := chebyshevDistance(path[0], tt.predator), int64(0)
			start := closest
			for _, p := range path {
				d := chebyshevDistance(p, tt.predator)
				closest, farthest = min(closest, d), max(farthest, d)
			}
			if closest < start {
				t.Errorf("came nearer to the predator: %v", path)
			}
			if farthest <= int64(rules.FleeRadius) {
				t.Errorf("never got out of the predator's sight: %v", path)
			}
		})
	}
}

// With no way out, a herbivore grazes instead of starving, unless it is full.
func TestTrappedHerbivoreGrazes(t *testing.T) {
	rules := roamingRules()
	rules.HerbivoreSatedAt = 20
	for name, tt := range map[string]struct {
		energy int64
		steps  int32
		eats   bool
	}{
		"hungry":   {10, 7, true},
		"full":     {20, 7, false},
		"rule off": {10, 0, false},
	} {
		rules.HerbivoreEscapeSteps = tt.steps
		state := feedingState([]Creature{herbivore(1, pos(0, 0), tt.energy), predator(2, pos(2, 2), 10)}, []Plant{plant(3, pos(0, 0), 9)})
		addStructure(&state, StructureWall, pos(1, 0), pos(1, 1), pos(0, 1))

		intents := generateForTest(t, behaviorConfig(), state, rules)
		if got := len(feedsOf(intents, 1)) == 1; got != tt.eats || len(movesOf(intents, 1)) != 0 {
			t.Errorf("%s: intents = %+v, want eating %v and no move", name, intents, tt.eats)
		}
	}
}

// Herbivores cannot tell how hungry a predator is: its energy changes nothing
// they do.
func TestHerbivoresCannotTellAFedPredator(t *testing.T) {
	rules := roamingRules()
	rules.HerbivoreAlarmRadius = 2
	for _, at := range []Position{pos(0, 0), pos(0, 5), pos(5, 5), pos(7, 7)} {
		var want Intents
		for i, energy := range []int64{1, rules.PredatorSatedAt, 1000} {
			state := feedingState([]Creature{herbivore(1, at, 10), herbivore(3, pos(9, 9), 10), predator(2, pos(3, 3), energy)}, []Plant{plant(4, at, 9)})
			got := withoutActors(generateForTest(t, behaviorConfig(), state, rules), map[EntityID]bool{2: true})
			if i == 0 {
				want = got
			} else if !equalIntents(got, want) {
				t.Errorf("herbivore at %v: predator energy %d changed intents from %+v to %+v", at, energy, want, got)
			}
		}
	}
}

// stroller runs a lone fed predator for ticks and returns where it stood.
func stroller(t *testing.T, state WorldState, rules BehaviorRules, ticks int) []Position {
	t.Helper()
	var path []Position
	for range ticks {
		c := state.Creatures[2]
		path = append(path, c.Position)
		intents := generateForTest(t, behaviorConfig(), state, rules)
		if len(feedsOf(intents, 2)) != 0 {
			t.Fatalf("a fed predator hunted: %+v", intents)
		}
		if moves := movesOf(intents, 2); len(moves) > 0 {
			c.Position = moves[0].To
			state.Creatures[2] = c
		}
		state.Tick++
	}
	return path
}

func TestFedPredatorStrollsAndRests(t *testing.T) {
	rules := roamingRules()
	const ticks = 400
	path := stroller(t, feedingState([]Creature{predator(2, pos(5, 5), 50)}, nil), rules, ticks)
	moved := 0
	for i := 1; i < len(path); i++ {
		if path[i] != path[i-1] {
			moved++
			if i > 1 && path[i-1] != path[i-2] {
				t.Fatalf("tick %d: stepped twice in a row with StepEvery 2", i)
			}
		}
	}
	// 60% of bouts walk, every second tick: 120 steps are expected.
	if moved < 60 || moved > 180 {
		t.Errorf("moved in %d of %d ticks, want about 120", moved, ticks)
	}
}

func TestStrollingPredatorFollowsAHerdAtADistance(t *testing.T) {
	rules := roamingRules()
	rules.Stroll.Walk = 100
	state := feedingState([]Creature{predator(2, pos(1, 5), 50), herbivore(1, pos(8, 5), 10)}, nil)
	path := stroller(t, state, rules, 60)
	want := int64(rules.FleeRadius) + 1
	best := chebyshevDistance(path[0], pos(8, 5))
	for _, p := range path {
		best = min(best, chebyshevDistance(p, pos(8, 5)))
	}
	if best != want {
		t.Errorf("came within %d cells of the herbivore, want %d: %v", best, want, path)
	}
}

func TestStrollingPredatorDoesNotWalkUpToPeople(t *testing.T) {
	rules := roamingRules()
	rules.Stroll.Walk = 100
	for id := EntityID(10); id < 30; id++ { // each has its own headings
		state := feedingState([]Creature{predator(id, pos(1, 5), 50), person(1, pos(6, 5), 30, 3)}, nil)
		for range 60 {
			if moves := movesOf(generateForTest(t, behaviorConfig(), state, rules), id); len(moves) > 0 {
				c := state.Creatures[id]
				c.Position = moves[0].To
				state.Creatures[id] = c
				if d := chebyshevDistance(c.Position, pos(6, 5)); d <= int64(rules.FleeRadius) {
					t.Fatalf("predator %d came within %d cells of a person", id, d)
				}
			}
			state.Tick++
		}
	}
}

func TestFedPredatorLiesStillAtNight(t *testing.T) {
	rules := nightRules()
	rules.Stroll = StrollRules{Bout: 1, Walk: 100, StepEvery: 1}
	state := feedingState([]Creature{predator(1, pos(5, 5), 50)}, nil)
	for tick, want := range map[Tick]int{0: 1, 3: 1, 4: 0, 7: 0, 8: 1} {
		state.Tick = tick
		if got := len(generateForTest(t, behaviorConfig(), state, rules).Move); got != want {
			t.Errorf("tick %d: %d moves, want %d", tick, got, want)
		}
	}
}

func TestRestingPredatorLiesByATree(t *testing.T) {
	rules := roamingRules()
	rules.Stroll.Walk = 1 // rest in nearly every bout
	for _, kind := range []StructureKind{StructureTree, StructureWall} {
		state := feedingState([]Creature{predator(2, pos(5, 5), 50)}, nil)
		addStructure(&state, kind, pos(8, 5))
		path := stroller(t, state, rules, 9)
		if got, want := withinReach(path[len(path)-1], pos(8, 5)), kind == StructureTree; got != want {
			t.Errorf("structure kind %d: lies beside it = %v, want %v: %v", kind, got, want, path)
		}
	}
}

// At night a fed predator still goes for people rather than strolling.
func TestStrollingPredatorsHuntPeopleAtNight(t *testing.T) {
	rules := nightRules()
	rules.Stroll = roamingRules().Stroll
	state := feedingState([]Creature{predator(1, pos(5, 5), 50), person(2, pos(6, 5), 30, 3)}, nil)
	for tick, hunts := range map[Tick]bool{0: false, 4: true} {
		state.Tick = tick
		if got := len(feedsOf(generateForTest(t, behaviorConfig(), state, rules), 1)) == 1; got != hunts {
			t.Errorf("tick %d: hunts = %v, want %v", tick, got, hunts)
		}
	}
}

func TestStrollAtTheLastTickDoesNotOverflow(t *testing.T) {
	rules := roamingRules()
	rules.Stroll = StrollRules{Bout: 1, Walk: 100, StepEvery: 1}
	state := feedingState([]Creature{predator(1<<64-1, pos(5, 5), 50)}, nil)
	state.Tick = 1<<64 - 1
	if got := generateForTest(t, behaviorConfig(), state, rules); len(got.Move) != 1 {
		t.Errorf("intents = %+v, want one step", got)
	}
}

func TestStrollAndEscapeRulesAreValidated(t *testing.T) {
	for _, mutate := range []func(*BehaviorRules){
		func(r *BehaviorRules) { r.HerbivoreEscapeSteps = -1 },
		func(r *BehaviorRules) { r.HerbivoreEscapeSteps = MaxEscapeSteps + 1 },
		func(r *BehaviorRules) { r.Stroll = StrollRules{Walk: 50} },
		func(r *BehaviorRules) { r.Stroll.Bout = -1 },
		func(r *BehaviorRules) { r.Stroll.Walk = 0 },
		func(r *BehaviorRules) { r.Stroll.Walk = 101 },
		func(r *BehaviorRules) { r.Stroll.StepEvery = 0 },
		func(r *BehaviorRules) { r.Stroll.StepEvery = r.Stroll.Bout + 1 },
		func(r *BehaviorRules) { r.Stroll.Follow = r.FleeRadius + 1 },
		func(r *BehaviorRules) { r.Stroll.Follow = MaxSenseRadius + 1 },
	} {
		rules := roamingRules()
		if err := rules.Validate(); err != nil {
			t.Fatal(err)
		}
		mutate(&rules)
		if rules.Validate() == nil {
			t.Errorf("accepted %+v", rules)
		}
	}
}

// Roaming creatures read farther than others, around structures of every
// kind. Regions and the parallel generator must still match the sequential
// intents.
func TestRoamingMatchesInEveryMode(t *testing.T) {
	ticks := 60
	if testing.Short() {
		ticks = 15
	}
	rules := roamingRules()
	sequential := mustBehavior(t, rules)
	parallel, err := NewParallelBehaviorGenerator(rules, Parallelism{Workers: 4, TileSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	w := hashedWorld(t, 48, 5)
	w.generate = sequential
	config := w.Config()
	regions, err := GridRegions(config.Width, config.Height, 7, 5)
	if err != nil {
		t.Fatal(err)
	}
	for tick := range ticks {
		snapshot := w.State()
		occupied := map[Position]bool{}
		for _, c := range snapshot.Creatures {
			occupied[c.Position] = true
		}
		for i := int32(0); i < 48*48; i += 11 {
			if p := pos(i%48, i/48); !occupied[p] {
				addStructure(&snapshot, StructureKind(1+i%3), p)
			}
		}
		want, err := sequential(config, snapshot)
		if err != nil {
			t.Fatal(err)
		}
		got, err := parallel(config, snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("tick %d: parallel intents differ", tick)
		}
		if got := regionIntents(t, config, rules, snapshot, regions, HaloWidth(rules), true); !reflect.DeepEqual(got, want) {
			t.Fatalf("tick %d: region intents differ", tick)
		}
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
}
