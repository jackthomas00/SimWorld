package sim

import (
	"testing"
)

// sparseWorld builds hashedWorld's world with half the plants (so they fit on
// the fertile cells) and rules changed by edit, for tests of opt-in rules.
func sparseWorld(t *testing.T, size int32, seed uint64, edit func(*Rules)) *World {
	t.Helper()
	return worldWithRules(t, size, seed, 2, edit)
}

func worldWithRules(t *testing.T, size int32, seed uint64, plantDivisor int, edit func(*Rules)) *World {
	t.Helper()
	e := DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * int(size) * int(size) / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants) / plantDivisor
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height = size, size
	config.RegionWidth, config.RegionHeight = size, size
	config.Seed = seed
	rules := e.Rules
	edit(&rules)
	w, err := NewPopulatedWorld("sparse", config, e.Initial, WithRules(rules), WithBehavior(e.Behavior))
	if err != nil {
		t.Fatalf("NewPopulatedWorld: %v", err)
	}
	return w
}

var testFertility = FertilityRules{Scale: 6, Threshold: 512}

func TestFertilityMapIsFixedBySeed(t *testing.T) {
	config := WorldConfig{Width: 31, Height: 17, Seed: 7}
	a, err := Fertility(config, testFertility)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Fertility(config, testFertility)
	config.Seed = 8
	c, _ := Fertility(config, testFertility)
	same, differ := true, false
	for i := range a {
		same = same && a[i] == b[i]
		differ = differ || a[i] != c[i]
		if a[i] < 0 || a[i] >= FertilityMax {
			t.Fatalf("cell %d has fertility %d, outside [0, %d)", i, a[i], FertilityMax)
		}
	}
	if !same {
		t.Fatal("the same seed gave two different maps")
	}
	if !differ {
		t.Fatal("two seeds gave the same map")
	}
}

func TestFertilityMatchesLatticeAtLatticePoints(t *testing.T) {
	config := WorldConfig{Width: 20, Height: 20, Seed: 3}
	m, err := newFertilityMap(config, testFertility)
	if err != nil {
		t.Fatal(err)
	}
	for j := int32(0); j*testFertility.Scale < config.Height; j++ {
		for i := int32(0); i*testFertility.Scale < config.Width; i++ {
			got := m.at(Position{X: i * testFertility.Scale, Y: j * testFertility.Scale})
			want := m.noise.lattice[int(j)*int(m.noise.columns)+int(i)]
			if int64(got) != want {
				t.Fatalf("lattice point (%d, %d): fertility %d, want %d", i, j, got, want)
			}
		}
	}
}

func TestFertilityDisabledMeansEveryCellFertile(t *testing.T) {
	values, err := Fertility(WorldConfig{Width: 4, Height: 3}, FertilityRules{})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range values {
		if v != FertilityMax-1 {
			t.Fatalf("cell %d: fertility %d with the map disabled", i, v)
		}
	}
}

func TestFertilityRejectsInvalidRules(t *testing.T) {
	for _, r := range []FertilityRules{{Scale: -1}, {Scale: 4, Threshold: -1}, {Scale: 4, Threshold: FertilityMax + 1}} {
		if _, err := Fertility(WorldConfig{Width: 4, Height: 4}, r); err == nil {
			t.Errorf("rules %+v accepted", r)
		}
		rules := DefaultRules().Environment
		rules.Fertility = r
		if err := applyEnvironment(WorldConfig{Width: 4, Height: 4}, &WorldState{}, rules); err == nil {
			t.Errorf("environment ran with fertility rules %+v", r)
		}
	}
}

// A threshold of zero makes every cell fertile, so it must give exactly the
// run with the map disabled: the map consumes no draws from any other stream.
func TestFertilityThresholdZeroMatchesDisabled(t *testing.T) {
	off := hashedWorld(t, 24, 5)
	on := worldWithRules(t, 24, 5, 1, func(r *Rules) { r.Environment.Fertility = FertilityRules{Scale: 5, Threshold: 0} })
	for tick := 1; tick <= 200; tick++ {
		if err := off.Step(); err != nil {
			t.Fatal(err)
		}
		if err := on.Step(); err != nil {
			t.Fatal(err)
		}
		if off.StateHash() != on.StateHash() {
			t.Fatalf("tick %d: hashes differ", tick)
		}
	}
}

func TestPlantsOnlyGrowOnFertileCells(t *testing.T) {
	w := sparseWorld(t, 32, 9, func(r *Rules) { r.Environment.Fertility = testFertility })
	m, err := newFertilityMap(w.Config(), testFertility)
	if err != nil {
		t.Fatal(err)
	}
	check := func(tick Tick) {
		plants := w.PlantList()
		if len(plants) == 0 {
			t.Fatalf("tick %d: no plants left", tick)
		}
		for _, p := range plants {
			if !m.fertile(p.Position) {
				t.Fatalf("tick %d: plant %d on barren cell %v (fertility %d)", tick, p.ID, p.Position, m.at(p.Position))
			}
		}
	}
	check(0)
	for range 300 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		check(w.Tick())
	}

	barren := 0
	for y := range w.Config().Height {
		for x := range w.Config().Width {
			if !m.fertile(Position{X: x, Y: y}) {
				barren++
			}
		}
	}
	if barren == 0 {
		t.Fatal("no barren cells: the test does not exercise the map")
	}
}

func TestPopulatedWorldRefusesMorePlantsThanFertileCells(t *testing.T) {
	config := WorldConfig{Width: 10, Height: 10, RegionWidth: 10, RegionHeight: 10, Seed: 1, InitialPlants: 100}
	rules := DefaultRules()
	rules.Environment.Fertility = FertilityRules{Scale: 3, Threshold: 900}
	if _, err := NewPopulatedWorld("x", config, InitialEnergy{Plant: 5}, WithRules(rules)); err == nil {
		t.Fatal("100 plants placed in a 10x10 world with barren cells")
	}
}

func TestSparseRulesResumeFromCheckpoint(t *testing.T) {
	edit := func(r *Rules) {
		r.Environment.Fertility = testFertility
		r.Reproduction.Herbivore.CrowdLimit = 3
		r.Reproduction.Predator.CrowdLimit = 2
		r.Immigration = ImmigrationRules{
			Herbivore: Immigration{Floor: 40, PerTick: 2, Energy: 15},
			Predator:  Immigration{Floor: 8, PerTick: 1, Energy: 60},
		}
	}
	reference := sparseWorld(t, 24, 11, edit)
	var want []StateHash
	for range 160 {
		if err := reference.Step(); err != nil {
			t.Fatal(err)
		}
		want = append(want, reference.StateHash())
	}
	w := sparseWorld(t, 24, 11, edit)
	for range 80 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	for tick := 81; tick <= 160; tick++ {
		if err := restored.Step(); err != nil {
			t.Fatal(err)
		}
		if restored.StateHash() != want[tick-1] {
			t.Fatalf("restored world diverged at tick %d", tick)
		}
	}
}
