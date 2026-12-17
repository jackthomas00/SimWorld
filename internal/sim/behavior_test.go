package sim

import (
	"reflect"
	"slices"
	"testing"
)

func behaviorConfig() WorldConfig {
	return WorldConfig{Width: 12, Height: 12, RegionWidth: 6, RegionHeight: 6, Seed: 0xbeef}
}

func generateForTest(t *testing.T, config WorldConfig, state WorldState, rules BehaviorRules) Intents {
	t.Helper()
	generate, err := NewBehaviorGenerator(rules)
	if err != nil {
		t.Fatalf("NewBehaviorGenerator: %v", err)
	}
	intents, err := generate(config, state)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return intents
}

func movesOf(intents Intents, id EntityID) []MoveIntent {
	var out []MoveIntent
	for _, m := range intents.Move {
		if m.ActorID == id {
			out = append(out, m)
		}
	}
	return out
}

func feedsOf(intents Intents, id EntityID) []FeedIntent {
	var out []FeedIntent
	for _, f := range intents.Feed {
		if f.ActorID == id {
			out = append(out, f)
		}
	}
	return out
}

func birthsOf(intents Intents, id EntityID) []ReproductionIntent {
	var out []ReproductionIntent
	for _, r := range intents.Reproduce {
		if r.ParentID == id {
			out = append(out, r)
		}
	}
	return out
}

func TestBehaviorHerbivoreEatsNearestPlantInReach(t *testing.T) {
	state := feedingState(
		[]Creature{herbivore(1, pos(5, 5), 10)},
		[]Plant{plant(20, pos(6, 6), 9), plant(30, pos(5, 5), 2), plant(10, pos(4, 5), 9)},
	)

	intents := generateForTest(t, behaviorConfig(), state, DefaultBehaviorRules())

	// The plant underneath (distance 0) beats lower-ID plants at distance 1,
	// and the bite is capped by the plant's energy.
	want := []FeedIntent{{ActorID: 1, TargetID: 30, Amount: 2}}
	if got := feedsOf(intents, 1); !reflect.DeepEqual(got, want) {
		t.Fatalf("feeds = %+v, want %+v", got, want)
	}
	if got := movesOf(intents, 1); len(got) != 0 {
		t.Fatalf("herbivore eating in place also moved: %+v", got)
	}
}

func TestBehaviorNearestTieBreaksByLowestID(t *testing.T) {
	state := feedingState(
		[]Creature{herbivore(1, pos(5, 5), 10)},
		[]Plant{plant(20, pos(6, 5), 9), plant(10, pos(4, 4), 9)},
	)

	intents := generateForTest(t, behaviorConfig(), state, DefaultBehaviorRules())

	if got := feedsOf(intents, 1); len(got) != 1 || got[0].TargetID != 10 {
		t.Fatalf("feeds = %+v, want target 10", got)
	}
}

func TestBehaviorHerbivoreApproachesAndEatsSameTick(t *testing.T) {
	w := NewWorld("test", behaviorConfig(), WithIntentGenerator(mustBehavior(t, DefaultBehaviorRules())))
	w.AddCreature(herbivore(1, pos(2, 2), 10))
	w.AddPlant(plant(2, pos(4, 2), 9))

	if err := w.Step(); err != nil {
		t.Fatalf("Step: %v", err)
	}

	// Plant at distance 2: step to x=3 (cost 1), then bite 3.
	got := mustCreature(t, w, 1)
	if got.Position.X != 3 || got.Energy != 12 {
		t.Fatalf("herbivore = %+v, want x=3 with energy 12", got)
	}
}

func TestBehaviorHerbivoreFleesPredatorInFleeRadius(t *testing.T) {
	state := feedingState(
		[]Creature{herbivore(1, pos(5, 5), 10), predator(2, pos(3, 5), 10)},
		[]Plant{plant(3, pos(5, 5), 9)},
	)

	intents := generateForTest(t, behaviorConfig(), state, DefaultBehaviorRules())

	// The predator is two away, inside the default FleeRadius, so the
	// herbivore abandons the plant under it and moves out of pounce range.
	moves := movesOf(intents, 1)
	if len(moves) != 1 {
		t.Fatalf("herbivore moves = %+v, want one flee move", moves)
	}
	if d := chebyshevDistance(moves[0].To, pos(3, 5)); d != 3 {
		t.Fatalf("fled to %+v at distance %d from predator, want 3", moves[0].To, d)
	}
	if got := feedsOf(intents, 1); len(got) != 0 {
		t.Fatalf("fleeing herbivore also fed: %+v", got)
	}
}

func TestBehaviorCorneredHerbivoreStays(t *testing.T) {
	// Every neighbor of the corner is taken, so no move improves safety.
	state := feedingState(
		[]Creature{
			herbivore(1, pos(0, 0), 10),
			predator(2, pos(1, 0), 10),
			predator(3, pos(0, 1), 10),
			predator(4, pos(1, 1), 10),
		},
		nil,
	)

	intents := generateForTest(t, behaviorConfig(), state, DefaultBehaviorRules())

	if got := movesOf(intents, 1); len(got) != 0 {
		t.Fatalf("cornered herbivore moved: %+v", got)
	}
}

func TestBehaviorPredatorEatsAdjacentHerbivore(t *testing.T) {
	state := feedingState(
		[]Creature{predator(1, pos(5, 5), 10), herbivore(9, pos(6, 6), 4), herbivore(7, pos(6, 4), 4)},
		nil,
	)

	intents := generateForTest(t, behaviorConfig(), state, DefaultBehaviorRules())

	want := []FeedIntent{{ActorID: 1, TargetID: 7}}
	if got := feedsOf(intents, 1); !reflect.DeepEqual(got, want) {
		t.Fatalf("feeds = %+v, want %+v", got, want)
	}
	if got := movesOf(intents, 1); len(got) != 0 {
		t.Fatalf("predator eating in place also moved: %+v", got)
	}
}

func TestBehaviorPredatorPouncesOnHerbivoreTwoAway(t *testing.T) {
	// With FleeRadius 1 the herbivore keeps eating and never sees the pounce.
	rules := DefaultBehaviorRules()
	rules.FleeRadius = 1
	w := NewWorld("test", behaviorConfig(), WithIntentGenerator(mustBehavior(t, rules)))
	w.AddCreature(predator(1, pos(2, 2), 10))
	w.AddCreature(herbivore(2, pos(4, 2), 6))
	w.AddPlant(plant(3, pos(4, 2), 9))

	if err := w.Step(); err != nil {
		t.Fatalf("Step: %v", err)
	}

	if _, alive := w.Creature(2); alive {
		t.Fatalf("herbivore survived the pounce")
	}
	// Feeding runs in actor ID order, so predator 1 eats herbivore 2 before
	// the herbivore's own bite: 10 - 1 metabolism - 1 move + 6 = 14.
	if got := mustCreature(t, w, 1); got.Energy != 14 {
		t.Fatalf("predator energy = %d, want 14", got.Energy)
	}
}

func TestBehaviorReproducesWithoutMoving(t *testing.T) {
	rules := DefaultBehaviorRules()
	state := feedingState(
		[]Creature{herbivore(1, pos(5, 5), rules.HerbivoreReproduceAt)},
		[]Plant{plant(2, pos(9, 9), 9)},
	)

	intents := generateForTest(t, behaviorConfig(), state, rules)

	births := birthsOf(intents, 1)
	if len(births) != 1 || chebyshevDistance(births[0].To, pos(5, 5)) != 1 {
		t.Fatalf("births = %+v, want one into a neighbor", births)
	}
	if got := movesOf(intents, 1); len(got) != 0 {
		t.Fatalf("reproducing herbivore moved: %+v", got)
	}
}

func TestBehaviorReproducesAndEatsInReach(t *testing.T) {
	rules := DefaultBehaviorRules()
	rules.PredatorSatedAt = 0 // a sated predator would not hunt
	state := feedingState(
		[]Creature{predator(1, pos(5, 5), rules.PredatorReproduceAt), herbivore(2, pos(5, 6), 4)},
		nil,
	)

	intents := generateForTest(t, behaviorConfig(), state, rules)

	if len(birthsOf(intents, 1)) != 1 || len(feedsOf(intents, 1)) != 1 || len(movesOf(intents, 1)) != 0 {
		t.Fatalf("intents = %+v, want one birth, one feed, no move", intents)
	}
}

func TestBehaviorIgnoresFoodBeyondSenseRadius(t *testing.T) {
	rules := DefaultBehaviorRules()
	state := feedingState(
		[]Creature{herbivore(1, pos(0, 0), 10)},
		[]Plant{plant(2, pos(rules.SenseRadius+1, 0), 9)},
	)

	intents := generateForTest(t, behaviorConfig(), state, rules)

	if got := feedsOf(intents, 1); len(got) != 0 {
		t.Fatalf("fed on unseen plant: %+v", got)
	}
}

func TestBehaviorDoesNotMutateSnapshot(t *testing.T) {
	state := seededWorld(t).State()
	before := state.clone()

	generateForTest(t, stepConfig(), state, DefaultBehaviorRules())

	if !reflect.DeepEqual(state, before) {
		t.Fatalf("generator mutated its snapshot")
	}
}

// TestBehaviorIntentsAreWellFormed checks properties that must hold for every
// seed: one move per actor, moves and births target free in-bounds neighbors,
// and every feed targets real food in the actor's diet.
func TestBehaviorIntentsAreWellFormed(t *testing.T) {
	for seed := uint64(0); seed < 200; seed++ {
		config := behaviorConfig()
		config.Seed = seed
		w := populatedWorld(t, config)
		state := w.State()

		intents := generateForTest(t, config, state, DefaultBehaviorRules())
		occupied := make(map[Position]bool)
		for _, c := range state.Creatures {
			occupied[c.Position] = true
		}

		seen := make(map[EntityID]bool)
		for _, m := range intents.Move {
			from := state.Creatures[m.ActorID].Position
			if seen[m.ActorID] || !m.To.InBounds(config.Width, config.Height) ||
				chebyshevDistance(from, m.To) != 1 || occupied[m.To] {
				t.Fatalf("seed %d: bad move %+v from %+v", seed, m, from)
			}
			seen[m.ActorID] = true
		}
		for _, r := range intents.Reproduce {
			from := state.Creatures[r.ParentID].Position
			if !r.To.InBounds(config.Width, config.Height) || chebyshevDistance(from, r.To) != 1 || occupied[r.To] {
				t.Fatalf("seed %d: bad birth %+v from %+v", seed, r, from)
			}
		}
		for _, f := range intents.Feed {
			actor := state.Creatures[f.ActorID]
			if _, isPlant := state.Plants[f.TargetID]; isPlant {
				if actor.Kind != KindHerbivore || f.Amount <= 0 {
					t.Fatalf("seed %d: bad plant feed %+v by %+v", seed, f, actor)
				}
				continue
			}
			if actor.Kind != KindPredator || state.Creatures[f.TargetID].Kind != KindHerbivore {
				t.Fatalf("seed %d: bad prey feed %+v", seed, f)
			}
		}
	}
}

func TestBehaviorDeterministicPerSeed(t *testing.T) {
	config := behaviorConfig()
	state := populatedWorld(t, config).State()

	a := generateForTest(t, config, state, DefaultBehaviorRules())
	b := generateForTest(t, config, state, DefaultBehaviorRules())
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("same seed produced different intents")
	}

	config.Seed++
	if c := generateForTest(t, config, state, DefaultBehaviorRules()); reflect.DeepEqual(a, c) {
		t.Fatalf("different seeds produced identical intents; randomness unused")
	}
}

func TestBehaviorLongRunStaysValid(t *testing.T) {
	config := behaviorConfig()
	w := populatedWorld(t, config)

	var births, kills bool
	for tick := 0; tick < 300; tick++ {
		before := w.State()
		if err := w.Step(); err != nil {
			t.Fatalf("tick %d: %v", tick+1, err)
		}
		after := w.State()
		if after.NextEntity > before.NextEntity {
			births = true
		}
		for _, id := range before.CreatureIDs {
			if before.Creatures[id].Kind != KindHerbivore {
				continue
			}
			if _, alive := after.Creatures[id]; !alive {
				kills = true
			}
		}
	}
	if !births || !kills {
		t.Fatalf("300 ticks without both births (%v) and deaths (%v); behavior is not exercising the phases", births, kills)
	}
}

func TestNewBehaviorGeneratorRejectsInvalidRules(t *testing.T) {
	for _, mutate := range []func(*BehaviorRules){
		func(r *BehaviorRules) { r.SenseRadius = 0 },
		func(r *BehaviorRules) { r.SenseRadius = MaxSenseRadius + 1 },
		func(r *BehaviorRules) { r.FleeRadius = 0 },
		func(r *BehaviorRules) { r.FleeRadius = r.SenseRadius + 1 },
		func(r *BehaviorRules) { r.HerbivoreBite = 0 },
		func(r *BehaviorRules) { r.HerbivoreReproduceAt = 0 },
		func(r *BehaviorRules) { r.PredatorReproduceAt = -1 },
		func(r *BehaviorRules) { r.PredatorSatedAt = -1 },
		func(r *BehaviorRules) { r.HerbivoreSpacing = -1 },
		func(r *BehaviorRules) { r.HerbivoreSpacing = 9 },
		func(r *BehaviorRules) { r.HerbivoreSatedAt = -1 },
		func(r *BehaviorRules) { r.HerbivoreAlarmRadius = -1 },
		func(r *BehaviorRules) { r.HerbivoreAlarmRadius = MaxSenseRadius + 1 },
		func(r *BehaviorRules) { r.Night = NightRules{Cycle: 1, Length: 1, PredatorSense: 5} },
		func(r *BehaviorRules) { r.Night = NightRules{Cycle: 10, PredatorSense: 5} },
		func(r *BehaviorRules) { r.Night = NightRules{Cycle: 10, Length: 10, PredatorSense: 5} },
		func(r *BehaviorRules) { r.Night = NightRules{Length: 5, PredatorSense: 5} },
		func(r *BehaviorRules) { r.Night = NightRules{Cycle: 10, Length: 5, PredatorSense: r.SenseRadius - 1} },
		func(r *BehaviorRules) { r.Night = NightRules{Cycle: 10, Length: 5, PredatorSense: MaxSenseRadius + 1} },
	} {
		rules := DefaultBehaviorRules()
		mutate(&rules)
		if _, err := NewBehaviorGenerator(rules); err == nil {
			t.Fatalf("expected error for %+v", rules)
		}
	}
}

func mustBehavior(t *testing.T, rules BehaviorRules) IntentGenerator {
	t.Helper()
	generate, err := NewBehaviorGenerator(rules)
	if err != nil {
		t.Fatalf("NewBehaviorGenerator: %v", err)
	}
	return generate
}

// populatedWorld scatters plants, herbivores and predators on a fixed pattern.
func populatedWorld(t *testing.T, config WorldConfig) *World {
	t.Helper()
	w := NewWorld("test", config, WithIntentGenerator(mustBehavior(t, DefaultBehaviorRules())))
	for i := int32(0); i < config.Width; i++ {
		for j := int32(0); j < config.Height; j++ {
			switch (i*7 + j*3) % 11 {
			case 0:
				w.AddPlant(plant(0, pos(i, j), 15))
			case 1:
				w.AddCreature(herbivore(0, pos(i, j), 12))
			case 2:
				if (i+j)%3 == 0 {
					w.AddCreature(predator(0, pos(i, j), 20))
				}
			}
		}
	}
	return w
}

func TestBehaviorSatedPredatorRestsInsteadOfHunting(t *testing.T) {
	rules := DefaultBehaviorRules()
	rules.PredatorSatedAt = 25
	rules.PredatorReproduceAt = 100
	state := feedingState([]Creature{predator(1, pos(5, 5), 25), herbivore(2, pos(5, 6), 4), herbivore(3, pos(7, 5), 4)}, nil)

	intents := generateForTest(t, behaviorConfig(), state, rules)

	if len(feedsOf(intents, 1)) != 0 || len(movesOf(intents, 1)) != 0 || len(birthsOf(intents, 1)) != 0 {
		t.Fatalf("sated predator acted: %+v", intents)
	}
}

func TestBehaviorSatedPredatorStillReproduces(t *testing.T) {
	rules := DefaultBehaviorRules()
	rules.PredatorSatedAt = 25
	state := feedingState([]Creature{predator(1, pos(5, 5), rules.PredatorReproduceAt), herbivore(2, pos(5, 6), 4)}, nil)

	intents := generateForTest(t, behaviorConfig(), state, rules)

	if len(birthsOf(intents, 1)) != 1 || len(feedsOf(intents, 1)) != 0 {
		t.Fatalf("intents = %+v, want one birth and no feed", intents)
	}
}

func TestBehaviorHungryPredatorHuntsWhenSatiationEnabled(t *testing.T) {
	rules := DefaultBehaviorRules()
	rules.PredatorSatedAt = 25
	state := feedingState([]Creature{predator(1, pos(5, 5), 24), herbivore(2, pos(5, 6), 4)}, nil)

	intents := generateForTest(t, behaviorConfig(), state, rules)

	if got := feedsOf(intents, 1); len(got) != 1 || got[0].TargetID != 2 {
		t.Fatalf("feeds = %+v, want hunt of herbivore 2", got)
	}
}

// withoutActors returns intents minus every intent of the given actors.
func withoutActors(in Intents, actors map[EntityID]bool) Intents {
	var out Intents
	for _, m := range in.Move {
		if !actors[m.ActorID] {
			out.Move = append(out.Move, m)
		}
	}
	for _, f := range in.Feed {
		if !actors[f.ActorID] {
			out.Feed = append(out.Feed, f)
		}
	}
	for _, r := range in.Reproduce {
		if !actors[r.ParentID] {
			out.Reproduce = append(out.Reproduce, r)
		}
	}
	return out
}

func equalIntents(a, b Intents) bool {
	return slices.Equal(a.Move, b.Move) && slices.Equal(a.Feed, b.Feed) && slices.Equal(a.Reproduce, b.Reproduce)
}

// A controlled creature gets no intents from any generator, and every other
// creature's intents are exactly what they were: skipping a creature draws
// nothing, and streams are keyed by actor.
func TestGeneratorsSkipControlledCreatures(t *testing.T) {
	// Predators start sated and rest; by tick 60 some of them hunt.
	w := hashedWorld(t, 48, 42)
	for range 60 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	config, state, rules := w.Config(), w.State(), DefaultBehaviorRules()
	base := generateForTest(t, config, state, rules)

	// Control the first herbivore and the first predator that act this tick.
	controlled := map[EntityID]bool{}
	var player PlayerID
	var actors []EntityID
	for _, m := range base.Move {
		actors = append(actors, m.ActorID)
	}
	for _, f := range base.Feed {
		actors = append(actors, f.ActorID)
	}
	for _, r := range base.Reproduce {
		actors = append(actors, r.ParentID)
	}
	for _, kind := range []EntityKind{KindHerbivore, KindPredator} {
		for _, id := range actors {
			if state.Creatures[id].Kind == kind {
				player++
				c := state.Creatures[id]
				c.Controller = player
				state.Creatures[id] = c
				controlled[id] = true
				break
			}
		}
	}
	if len(controlled) != 2 {
		t.Fatalf("expected an acting herbivore and predator at tick %d, controlled %d", state.Tick, len(controlled))
	}
	want := withoutActors(base, controlled)
	if equalIntents(want, base) {
		t.Fatal("controlled creatures had no intents to remove")
	}

	sequential := generateForTest(t, config, state, rules)
	parallelGen, err := NewParallelBehaviorGenerator(rules, Parallelism{Workers: 4, TileSize: 5})
	if err != nil {
		t.Fatal(err)
	}
	parallel, err := parallelGen(config, state)
	if err != nil {
		t.Fatal(err)
	}
	regions, err := GridRegions(config.Width, config.Height, 7, 5)
	if err != nil {
		t.Fatal(err)
	}
	region := regionIntents(t, config, rules, state, regions, HaloWidth(rules), true)

	for name, got := range map[string]Intents{"sequential": sequential, "parallel": parallel, "region": region} {
		if !equalIntents(got, want) {
			t.Errorf("%s generator: intents differ from the uncontrolled run minus the controlled actors", name)
		}
	}
}

func spacingRules(spacing int32) BehaviorRules {
	rules := DefaultBehaviorRules()
	rules.HerbivoreSpacing = spacing
	return rules
}

// Herbivore 1 at (5, 5) has three neighbors on its left and a plant under it.
func crowdedState(energy int64) WorldState {
	return feedingState(
		[]Creature{herbivore(1, pos(5, 5), energy), herbivore(2, pos(4, 4), 5), herbivore(3, pos(4, 5), 5), herbivore(4, pos(4, 6), 5)},
		[]Plant{plant(10, pos(5, 5), 9)},
	)
}

func TestBehaviorCrowdedHerbivoreStepsAwayAndEats(t *testing.T) {
	// Even one ready to give birth moves instead.
	state := crowdedState(DefaultBehaviorRules().HerbivoreReproduceAt)
	intents := generateForTest(t, behaviorConfig(), state, spacingRules(3))

	moves := movesOf(intents, 1)
	if len(moves) != 1 || moves[0].To.X != 6 {
		t.Fatalf("moves = %+v, want one to x=6, where nobody is near", moves)
	}
	if got := feedsOf(intents, 1); len(got) != 1 || got[0].TargetID != 10 {
		t.Fatalf("feeds = %+v, want plant 10, still in reach after the move", got)
	}
	if got := birthsOf(intents, 1); len(got) != 0 {
		t.Fatalf("births = %+v, want none from a crowded herbivore", got)
	}
}

func TestBehaviorSpacingOffOrUncrowdedGrazesInPlace(t *testing.T) {
	for _, spacing := range []int32{0, 4} {
		intents := generateForTest(t, behaviorConfig(), crowdedState(10), spacingRules(spacing))
		if len(movesOf(intents, 1)) != 0 || len(feedsOf(intents, 1)) != 1 {
			t.Fatalf("spacing %d with 3 neighbors: %+v, want herbivore 1 to eat without moving", spacing, intents)
		}
	}
}

func TestBehaviorCrowdedHerbivorePrefersFoodAmongEqualCells(t *testing.T) {
	// The cells at x=6 are all empty around; only those with y <= 5 reach the
	// plant at (7, 4).
	state := feedingState(
		[]Creature{herbivore(1, pos(5, 5), 10), herbivore(2, pos(4, 4), 5), herbivore(3, pos(4, 5), 5), herbivore(4, pos(4, 6), 5)},
		[]Plant{plant(10, pos(7, 4), 9)},
	)
	config := behaviorConfig()
	for tick := Tick(0); tick < 40; tick++ {
		state.Tick = tick
		moves := movesOf(generateForTest(t, config, state, spacingRules(3)), 1)
		if len(moves) != 1 || moves[0].To.X != 6 || moves[0].To.Y > 5 {
			t.Fatalf("tick %d: moves = %+v, want (6, 4) or (6, 5)", tick, moves)
		}
	}
}

func TestBehaviorCrowdedHerbivoreStaysWhenNowhereIsBetter(t *testing.T) {
	// In a full world there is no free neighbor; it eats where it is.
	var creatures []Creature
	for i := range int32(9) {
		creatures = append(creatures, herbivore(EntityID(i+1), pos(i%3, i/3), 10))
	}
	state := feedingState(creatures, []Plant{plant(20, pos(1, 1), 9)})
	config := WorldConfig{Width: 3, Height: 3, RegionWidth: 3, RegionHeight: 3, Seed: 1}
	intents := generateForTest(t, config, state, spacingRules(1))
	if len(intents.Move) != 0 || len(feedsOf(intents, 5)) != 1 {
		t.Fatalf("intents = %+v, want no moves and herbivore 5 eating", intents)
	}
}

func TestBehaviorCrowdedHerbivoreStillFlees(t *testing.T) {
	state := crowdedState(10)
	p := predator(9, pos(7, 5), 10)
	state.Creatures[9] = p
	state.CreatureIDs = append(state.CreatureIDs, 9)
	with := generateForTest(t, behaviorConfig(), state, spacingRules(3))
	without := generateForTest(t, behaviorConfig(), state, spacingRules(0))
	if !reflect.DeepEqual(movesOf(with, 1), movesOf(without, 1)) || len(feedsOf(with, 1)) != 0 {
		t.Fatalf("with spacing %+v, without %+v: a threatened herbivore must only flee", with, without)
	}
}

// herdRules are the default rules with satiation, spacing and alarm on.
func herdRules() BehaviorRules {
	rules := DefaultBehaviorRules()
	rules.HerbivoreSatedAt, rules.HerbivoreSpacing, rules.HerbivoreAlarmRadius = 20, 1, 3
	return rules
}

func TestBehaviorFullHerbivoreDoesNotEat(t *testing.T) {
	rules := DefaultBehaviorRules()
	rules.HerbivoreSatedAt = 20
	for energy, eats := range map[int64]int{19: 1, 20: 0} {
		state := feedingState([]Creature{herbivore(1, pos(5, 5), energy)}, []Plant{plant(10, pos(5, 5), 9)})
		intents := generateForTest(t, behaviorConfig(), state, rules)
		if len(intents.Feed) != eats || len(intents.Move) != 0 {
			t.Errorf("energy %d: %+v, want %d feeds and no moves", energy, intents, eats)
		}
	}
	// Nor when spacing moves it next to a plant.
	rules.HerbivoreSpacing = 3
	intents := generateForTest(t, behaviorConfig(), crowdedState(20), rules)
	if len(movesOf(intents, 1)) != 1 || len(feedsOf(intents, 1)) != 0 {
		t.Errorf("full and crowded: %+v, want herbivore 1 to move without eating", intents)
	}
}

func TestBehaviorAlarmSpreadsOneHerbivoreFar(t *testing.T) {
	// The predator at x=9 is 3 from herbivore 2 at x=6, which flees, 6 from
	// herbivore 1 at x=3, which only hears 2, and 8 from herbivore 3 at x=1,
	// which sees nobody in danger.
	state := feedingState([]Creature{
		herbivore(1, pos(3, 5), 10), herbivore(2, pos(6, 5), 10), herbivore(3, pos(1, 9), 10), predator(4, pos(9, 5), 10),
	}, []Plant{plant(10, pos(3, 5), 9), plant(11, pos(1, 9), 9)})
	rules := herdRules()
	intents := generateForTest(t, behaviorConfig(), state, rules)
	if moves := movesOf(intents, 1); len(moves) != 1 || moves[0].To.X != 2 || len(feedsOf(intents, 1)) != 0 {
		t.Errorf("herbivore 1: %+v, want it to run to x=2 without eating", intents)
	}
	if len(movesOf(intents, 3)) != 0 || len(feedsOf(intents, 3)) != 1 {
		t.Errorf("herbivore 3: %+v, want it to go on eating", intents)
	}

	rules.HerbivoreAlarmRadius = 0
	intents = generateForTest(t, behaviorConfig(), state, rules)
	if len(movesOf(intents, 1)) != 0 || len(feedsOf(intents, 1)) != 1 {
		t.Errorf("alarm off: %+v, want herbivore 1 to go on eating", intents)
	}
}

// Herbivores run from a person within PersonFleeRadius and from nobody
// farther; predators hunt people; neither raises or hears an alarm about one.
func TestBehaviorTowardPeople(t *testing.T) {
	config := stepConfig()
	person := func(p Position) Creature {
		c := personAt(p, 1)
		c.ID = 9
		return c
	}
	rules := DefaultBehaviorRules()
	rules.HerbivoreAlarmRadius = 3
	plants := []Plant{{ID: 20, Position: pos(5, 5), Energy: 10, Health: 1}}

	for d, flees := range map[int32]bool{1: true, 2: true, 3: false} {
		state := feedingState([]Creature{herbivore(1, pos(5, 5), 10), person(pos(5-d, 5))}, plants)
		in := generateForTest(t, config, state, rules)
		if flees && (len(in.Move) != 1 || in.Move[0].To.X != 6 || len(in.Feed) != 0) {
			t.Errorf("person %d away: %+v, want a step away", d, in)
		}
		if !flees && (len(in.Move) != 0 || len(in.Feed) != 1) {
			t.Errorf("person %d away: %+v, want it to graze on", d, in)
		}
	}
	off := rules
	off.PersonFleeRadius = 0
	state := feedingState([]Creature{herbivore(1, pos(5, 5), 10), person(pos(4, 5))}, plants)
	if in := generateForTest(t, config, state, off); len(in.Feed) != 1 {
		t.Errorf("with the radius at 0: %+v, want it to graze", in)
	}

	// A herbivore between a person and a predator runs from both.
	state = feedingState([]Creature{herbivore(1, pos(5, 5), 10), person(pos(4, 5)), predator(3, pos(7, 5), 50)}, nil)
	if in := generateForTest(t, config, state, rules); len(in.Move) != 0 {
		t.Errorf("caught between two threats: %+v, want it to stay: no neighbor is farther from both", in)
	}

	// A neighbor's fright of a person does not spread.
	state = feedingState([]Creature{herbivore(1, pos(5, 5), 10), person(pos(3, 5)), herbivore(2, pos(6, 5), 10)},
		append(plants, Plant{ID: 21, Position: pos(6, 5), Energy: 10, Health: 1}))
	in := generateForTest(t, config, state, rules)
	if len(in.Feed) != 1 || in.Feed[0].ActorID != 2 {
		t.Errorf("next to a frightened herbivore: %+v, want creature 2 to graze", in)
	}

	// Predators go for the nearest prey, people included.
	state = feedingState([]Creature{predator(3, pos(5, 5), 10), person(pos(5, 6)), herbivore(1, pos(5, 3), 10)}, nil)
	in = generateForTest(t, config, state, rules)
	if i := slices.IndexFunc(in.Feed, func(f FeedIntent) bool { return f.ActorID == 3 }); i < 0 || in.Feed[i].TargetID != 9 {
		t.Errorf("predator beside a person: %+v, want it to eat them", in)
	}
}
