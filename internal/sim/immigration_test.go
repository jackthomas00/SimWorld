package sim

import (
	"reflect"
	"strings"
	"testing"
)

func immigrationConfig(w, h int32) WorldConfig {
	return WorldConfig{Width: w, Height: h, RegionWidth: w, RegionHeight: h, Seed: 4}
}

func immigrationState(creatures ...Creature) WorldState {
	state := feedingState(creatures, nil)
	next := EntityID(1)
	for _, c := range creatures {
		next = max(next, c.ID+1)
	}
	state.NextEntity = next
	return state
}

func countKind(state WorldState, kind EntityKind) int {
	n := 0
	for _, id := range state.CreatureIDs {
		if c := state.Creatures[id]; c.IsAlive() && c.Kind == kind {
			n++
		}
	}
	return n
}

func TestImmigrationFillsTowardTheFloor(t *testing.T) {
	config := immigrationConfig(40, 40)
	rules := ImmigrationRules{
		Herbivore: Immigration{Floor: 10, PerTick: 3, Energy: 15},
		Predator:  Immigration{Floor: 2, PerTick: 5, Energy: 60},
	}
	state := immigrationState(predator(1, pos(0, 0), 9))
	if err := applyImmigration(config, &state, rules); err != nil {
		t.Fatal(err)
	}
	if err := validateState(config, state); err != nil {
		t.Fatal(err)
	}
	// Herbivores: 10 missing, capped at 3 a tick. Predators: 1 missing.
	if h, p := countKind(state, KindHerbivore), countKind(state, KindPredator); h != 3 || p != 2 {
		t.Fatalf("after one tick: %d herbivores and %d predators, want 3 and 2", h, p)
	}
	// IDs follow selection order: herbivores, then predators.
	wantKinds := []EntityKind{KindPredator, KindHerbivore, KindHerbivore, KindHerbivore, KindPredator}
	for i, id := range state.CreatureIDs {
		c := state.Creatures[id]
		if id != EntityID(i+1) || c.Kind != wantKinds[i] {
			t.Fatalf("creature %d is %+v; want ID %d of kind %v", i, c, i+1, wantKinds[i])
		}
		if i > 0 {
			want := map[EntityKind]int64{KindHerbivore: 15, KindPredator: 60}[c.Kind]
			if c.Energy != want || c.Health != 1 || c.Age != 0 || c.Controller != NoPlayer {
				t.Fatalf("immigrant %+v, want energy %d, health 1, age 0, no controller", c, want)
			}
		}
	}
}

func TestImmigrationStopsAtTheFloor(t *testing.T) {
	config := immigrationConfig(10, 10)
	rules := ImmigrationRules{Herbivore: Immigration{Floor: 2, PerTick: 5, Energy: 15}}
	state := immigrationState(herbivore(1, pos(0, 0), 5), herbivore(2, pos(1, 0), 5))
	before := state.clone()
	if err := applyImmigration(config, &state, rules); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, state) {
		t.Fatal("immigration changed a world at its floor")
	}
}

func TestImmigrationIgnoresTheDead(t *testing.T) {
	// A dead herbivore neither counts toward the floor nor blocks its cell.
	// In a 1x1 world the only cell is the dead one's.
	config := immigrationConfig(1, 1)
	dead := herbivore(1, pos(0, 0), 0)
	dead.Health = 0
	state := immigrationState(dead)
	rules := ImmigrationRules{Herbivore: Immigration{Floor: 1, PerTick: 1, Energy: 15}}
	if err := applyImmigration(config, &state, rules); err != nil {
		t.Fatal(err)
	}
	if got := countKind(state, KindHerbivore); got != 1 {
		t.Fatalf("%d living herbivores, want 1", got)
	}
}

func TestImmigrationSkipsOccupiedCells(t *testing.T) {
	// One free cell in a 2x1 world: however many try, at most one arrives,
	// and never on the occupied cell.
	config := immigrationConfig(2, 1)
	rules := ImmigrationRules{Predator: Immigration{Floor: 50, PerTick: 50, Energy: 60}}
	for seed := uint64(1); seed <= 20; seed++ {
		config.Seed = seed
		state := immigrationState(herbivore(1, pos(0, 0), 5))
		if err := applyImmigration(config, &state, rules); err != nil {
			t.Fatal(err)
		}
		if err := validateState(config, state); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if got := countKind(state, KindPredator); got > 1 {
			t.Fatalf("seed %d: %d predators in one free cell", seed, got)
		}
	}
}

func TestImmigrationIsDeterministic(t *testing.T) {
	config := immigrationConfig(30, 30)
	rules := ImmigrationRules{Herbivore: Immigration{Floor: 20, PerTick: 8, Energy: 15}}
	run := func() WorldState {
		state := immigrationState(herbivore(1, pos(3, 3), 5))
		state.Tick = 17
		if err := applyImmigration(config, &state, rules); err != nil {
			t.Fatal(err)
		}
		return state
	}
	a, b := run(), run()
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two runs placed immigrants differently")
	}
	c := immigrationState(herbivore(1, pos(3, 3), 5))
	c.Tick = 18
	if err := applyImmigration(config, &c, rules); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(a.Creatures, c.Creatures) {
		t.Fatal("two ticks placed immigrants identically")
	}
}

func TestImmigrationAllocationFailureLeavesStateUntouched(t *testing.T) {
	config := immigrationConfig(10, 10)
	state := immigrationState(herbivore(1, pos(0, 0), 5))
	state.Plants[2] = Plant{ID: 2, Position: pos(5, 5), Energy: 5, Health: 1}
	state.PlantIDs = append(state.PlantIDs, 2)
	before := state.clone()
	rules := ImmigrationRules{Herbivore: Immigration{Floor: 5, PerTick: 2, Energy: 15}}
	err := applyImmigration(config, &state, rules)
	if err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("err = %v, want an ID allocation error", err)
	}
	if !reflect.DeepEqual(before, state) {
		t.Fatal("failed immigration changed the state")
	}
}

func TestImmigrationRejectsInvalidRules(t *testing.T) {
	for _, r := range []Immigration{
		{Floor: -1},
		{Floor: 1, PerTick: 0, Energy: 1},
		{Floor: 1, PerTick: MaxImmigrantsPerTick + 1, Energy: 1},
		{Floor: 1, PerTick: 1, Energy: 0},
	} {
		state := immigrationState()
		if err := applyImmigration(immigrationConfig(4, 4), &state, ImmigrationRules{Predator: r}); err == nil {
			t.Errorf("rules %+v accepted", r)
		}
	}
}

// Through Step: a world whose predators have all died gets them back, and
// immigrants take IDs after the tick's seedlings and before its births.
func TestStepBringsBackAnExtinctKind(t *testing.T) {
	w := sparseWorld(t, 24, 3, func(r *Rules) {
		r.Immigration.Predator = Immigration{Floor: 3, PerTick: 1, Energy: 60}
	})
	st := w.State()
	for _, id := range st.CreatureIDs {
		if st.Creatures[id].Kind == KindPredator {
			c := st.Creatures[id]
			c.Kill()
			st.Creatures[id] = c
		}
	}
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	cp.State = st
	w = restoreForTest(t, cp)
	seen := 0
	for tick := 1; tick <= 3; tick++ {
		before := w.State()
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		after := w.State()
		var newPredators, laterIDs []EntityID
		for _, id := range after.CreatureIDs {
			if _, old := before.Creatures[id]; old {
				continue
			}
			if after.Creatures[id].Kind == KindPredator {
				newPredators = append(newPredators, id)
			} else if len(newPredators) > 0 {
				laterIDs = append(laterIDs, id)
			}
		}
		if len(newPredators) > 1 {
			t.Fatalf("tick %d: %d predators arrived, want at most 1", tick, len(newPredators))
		}
		for _, id := range laterIDs {
			if id < newPredators[0] {
				t.Fatalf("tick %d: newborn %d has a lower ID than immigrant %d", tick, id, newPredators[0])
			}
		}
		seen += len(newPredators)
	}
	if seen == 0 {
		t.Fatal("no predators arrived in three ticks")
	}
}
