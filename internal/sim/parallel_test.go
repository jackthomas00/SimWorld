package sim

import (
	"fmt"
	"reflect"
	"testing"
)

// parallelSettings cover tiles of one cell (every creature alone, so every
// neighbor is across a tile border), sizes that do not divide the world,
// tiles larger than the world, the default size, and more workers than tiles.
var parallelSettings = []Parallelism{
	{Workers: 2, TileSize: 1},
	{Workers: 3, TileSize: 7},
	{Workers: 7, TileSize: 13},
	{Workers: 16, TileSize: 0},
	{Workers: 64, TileSize: 5},
	{Workers: 4, TileSize: 1000},
}

func TestParallelIntentsMatchSequential(t *testing.T) {
	spaced := DefaultBehaviorRules()
	spaced.HerbivoreSpacing = 3
	t.Run("default", func(t *testing.T) { testParallelMatchesSequential(t, DefaultBehaviorRules()) })
	t.Run("spacing", func(t *testing.T) { testParallelMatchesSequential(t, spaced) })
	t.Run("herds", func(t *testing.T) { testParallelMatchesSequential(t, herdRules()) })
}

func testParallelMatchesSequential(t *testing.T, rules BehaviorRules) {
	t.Helper()
	seeds, ticks := []uint64{1, 2, 3, 4}, 150
	if testing.Short() {
		seeds, ticks = seeds[:1], 30
	}
	sequential, err := NewBehaviorGenerator(rules)
	if err != nil {
		t.Fatal(err)
	}
	parallel := make([]IntentGenerator, len(parallelSettings))
	for i, p := range parallelSettings {
		if parallel[i], err = NewParallelBehaviorGenerator(rules, p); err != nil {
			t.Fatalf("%+v: %v", p, err)
		}
	}

	for _, seed := range seeds {
		w := hashedWorld(t, 48, seed)
		w.generate = sequential
		for tick := 0; tick <= ticks; tick++ {
			snapshot := w.State()
			want, err := sequential(w.Config(), snapshot)
			if err != nil {
				t.Fatal(err)
			}
			for i, generate := range parallel {
				got, err := generate(w.Config(), snapshot)
				if err != nil {
					t.Fatalf("seed %d tick %d %+v: %v", seed, tick, parallelSettings[i], err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("seed %d tick %d %+v: intents differ from sequential\ngot  %+v\nwant %+v",
						seed, tick, parallelSettings[i], got, want)
				}
			}
			if err := w.Step(); err != nil {
				t.Fatalf("seed %d tick %d: %v", seed, tick, err)
			}
		}
	}
}

func TestParallelIntentsForEmptyWorld(t *testing.T) {
	config := stepConfig()
	snapshot := NewWorld("empty", config).State()
	want, _ := NoIntents(config, snapshot)
	for _, p := range parallelSettings {
		generate, err := NewParallelBehaviorGenerator(DefaultBehaviorRules(), p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := generate(config, snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v: got %+v from an empty world, want none", p, got)
		}
	}
}

func TestParallelWorldHashesMatchSequentialEveryTick(t *testing.T) {
	if testing.Short() {
		t.Skip("runs 48x48 worlds for 1000 ticks")
	}
	// Seed 5 coexists for the whole run at this size; see
	// TestStateHashMatchesAcrossRunsEveryTick.
	sequential := hashedWorld(t, 48, 5)
	cp, err := sequential.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	var worlds []*World
	for _, p := range []Parallelism{{Workers: 4, TileSize: 1}, {Workers: 16, TileSize: 0}} {
		w, err := Restore(cp, WithParallelism(p))
		if err != nil {
			t.Fatal(err)
		}
		worlds = append(worlds, w)
	}

	for tick := 1; tick <= 1000; tick++ {
		if err := sequential.Step(); err != nil {
			t.Fatalf("sequential tick %d: %v", tick, err)
		}
		want := sequential.StateHash()
		for _, w := range worlds {
			if err := w.Step(); err != nil {
				t.Fatalf("%+v tick %d: %v", w.Parallelism(), tick, err)
			}
			if got := w.StateHash(); got != want {
				t.Fatalf("%+v: hash diverged at tick %d: %s != %s", w.Parallelism(), tick, got, want)
			}
		}
	}
	if c := CensusOf(sequential.State()); c.Herbivores == 0 || c.Predators == 0 {
		t.Fatalf("a creature kind went extinct (%+v); pick a seed that coexists", c)
	}
}

// A checkpoint does not record parallelism, so a run can switch settings at a
// checkpoint without changing its outcome.
func TestParallelismCanChangeAcrossCheckpoint(t *testing.T) {
	const before, after = 40, 40
	uninterrupted := hashedWorld(t, 48, 5)
	for range before + after {
		if err := uninterrupted.Step(); err != nil {
			t.Fatal(err)
		}
	}

	p := Parallelism{Workers: 8, TileSize: 6}
	first := hashedWorld(t, 48, 5)
	cp, err := first.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	if first, err = Restore(cp, WithParallelism(p)); err != nil {
		t.Fatal(err)
	}
	for range before {
		if err := first.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if cp, err = first.Checkpoint(); err != nil {
		t.Fatal(err)
	}

	for _, resumeWith := range []Parallelism{{}, p, {Workers: 3, TileSize: 17}} {
		w, err := Restore(cp, WithParallelism(resumeWith))
		if err != nil {
			t.Fatal(err)
		}
		if w.Parallelism() != resumeWith {
			t.Fatalf("restored parallelism = %+v, want %+v", w.Parallelism(), resumeWith)
		}
		for range after {
			if err := w.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := w.StateHash(), uninterrupted.StateHash(); got != want {
			t.Fatalf("resumed with %+v: hash %s, want %s", resumeWith, got, want)
		}
	}
}

func TestWithParallelismOrderDoesNotMatter(t *testing.T) {
	p := Parallelism{Workers: 4, TileSize: 3}
	config := stepConfig()
	for name, opts := range map[string][]WorldOption{
		"before": {WithParallelism(p), WithBehavior(DefaultBehaviorRules())},
		"after":  {WithBehavior(DefaultBehaviorRules()), WithParallelism(p)},
	} {
		w := NewWorld(name, config, opts...)
		if w.Parallelism() != p {
			t.Fatalf("%s: parallelism = %+v, want %+v", name, w.Parallelism(), p)
		}
		if _, err := w.Checkpoint(); err != nil {
			t.Fatalf("%s: a parallel behavior world must stay checkpointable: %v", name, err)
		}
	}
}

func TestInvalidParallelismFailsStep(t *testing.T) {
	for _, p := range []Parallelism{{Workers: -1}, {Workers: 2, TileSize: -4}} {
		t.Run(fmt.Sprintf("%+v", p), func(t *testing.T) {
			if _, err := NewParallelBehaviorGenerator(DefaultBehaviorRules(), p); err == nil {
				t.Fatal("NewParallelBehaviorGenerator accepted invalid parallelism")
			}
			w := NewWorld("test", stepConfig(), WithBehavior(DefaultBehaviorRules()), WithParallelism(p))
			assertStepFails(t, w, "intent generation")
		})
	}
}
