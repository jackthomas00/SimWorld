package sim

import (
	"fmt"
	"testing"
)

// benchSizes are world edge lengths, populated at DefaultExperiment's
// densities, so each size has four times the entities of the one before.
var benchSizes = []int32{80, 160, 320, 640}

// benchWarmup is how many ticks a benchmark world runs before it is measured,
// so the populations have left their uniform starting layout.
const benchWarmup = 100

// warmStates caches each size's warmed state, because the testing package
// runs a benchmark function several times while it picks b.N.
var warmStates = map[int32]WorldState{}

// warmBenchWorld returns a size x size default world after benchWarmup ticks,
// and a copy of that state to reset it to.
func warmBenchWorld(b *testing.B, size int32) (*World, WorldState) {
	b.Helper()

	e := DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * int(size) * int(size) / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants)
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height = size, size
	config.RegionWidth, config.RegionHeight = size, size
	config.Seed = 1

	w, err := NewPopulatedWorld("bench", config, e.Initial, WithRules(e.Rules), WithBehavior(e.Behavior))
	if err != nil {
		b.Fatal(err)
	}
	if warm, ok := warmStates[size]; ok {
		w.state = warm.clone()
		return w, warm.clone()
	}
	for range benchWarmup {
		if err := w.Step(); err != nil {
			b.Fatal(err)
		}
	}
	warmStates[size] = w.state.clone()
	return w, w.state.clone()
}

func reportPopulation(b *testing.B, state WorldState) {
	b.ReportMetric(float64(len(state.CreatureIDs)), "creatures")
	b.ReportMetric(float64(len(state.PlantIDs)), "plants")
}

// BenchmarkStep measures one full tick from the same warmed state each time.
func BenchmarkStep(b *testing.B) {
	for _, size := range benchSizes {
		b.Run(fmt.Sprintf("size=%d", size), func(b *testing.B) {
			w, warm := warmBenchWorld(b, size)
			for b.Loop() {
				b.StopTimer()
				w.state = warm.clone()
				b.StartTimer()
				if err := w.Step(); err != nil {
					b.Fatal(err)
				}
			}
			reportPopulation(b, warm)
		})
	}
}

// BenchmarkStepPhases measures the parts of a tick separately, to show which
// are worth parallelizing. The resolvers run on a fresh working copy each time.
func BenchmarkStepPhases(b *testing.B) {
	for _, size := range benchSizes {
		w, warm := warmBenchWorld(b, size)
		config, rules := w.config, w.rules

		intents, err := w.generate(config, warm.clone())
		if err != nil {
			b.Fatal(err)
		}
		afterEnvironment := func(b *testing.B) WorldState {
			s := warm.clone()
			if err := applyAging(&s, rules.Aging); err != nil {
				b.Fatal(err)
			}
			if err := applyEnvironment(config, &s, rules.Environment); err != nil {
				b.Fatal(err)
			}
			if err := applyImmigration(config, &s, rules.Immigration); err != nil {
				b.Fatal(err)
			}
			if err := applyMetabolism(&s, rules.Metabolism); err != nil {
				b.Fatal(err)
			}
			return s
		}
		// next is a committed post-tick state, for validation and hashing.
		if err := w.Step(); err != nil {
			b.Fatal(err)
		}
		next := w.state

		phases := []struct {
			name string
			run  func(b *testing.B)
		}{
			{"clone", func(b *testing.B) {
				for b.Loop() {
					_ = warm.clone()
				}
			}},
			{"environment", func(b *testing.B) {
				for b.Loop() {
					b.StopTimer()
					s := warm.clone()
					b.StartTimer()
					if err := applyAging(&s, rules.Aging); err != nil {
						b.Fatal(err)
					}
					if err := applyEnvironment(config, &s, rules.Environment); err != nil {
						b.Fatal(err)
					}
					if err := applyImmigration(config, &s, rules.Immigration); err != nil {
						b.Fatal(err)
					}
					if err := applyMetabolism(&s, rules.Metabolism); err != nil {
						b.Fatal(err)
					}
				}
			}},
			{"intents", func(b *testing.B) {
				for b.Loop() {
					if _, err := w.generate(config, warm); err != nil {
						b.Fatal(err)
					}
				}
			}},
			{"resolve", func(b *testing.B) {
				for b.Loop() {
					b.StopTimer()
					s := afterEnvironment(b)
					b.StartTimer()
					if _, err := resolveMovement(config, &s, intents.Move, rules.Movement); err != nil {
						b.Fatal(err)
					}
					if _, err := resolveFeeding(config, &s, intents.Feed, rules.Feeding); err != nil {
						b.Fatal(err)
					}
					if _, err := resolveReproduction(config, &s, intents.Reproduce, rules.Reproduction); err != nil {
						b.Fatal(err)
					}
					removeDead(&s)
				}
			}},
			{"validate", func(b *testing.B) {
				for b.Loop() {
					if err := validateState(config, next); err != nil {
						b.Fatal(err)
					}
				}
			}},
			{"hash", func(b *testing.B) {
				for b.Loop() {
					_ = next.Hash()
				}
			}},
		}
		for _, phase := range phases {
			b.Run(fmt.Sprintf("size=%d/%s", size, phase.name), phase.run)
		}
	}
}

// BenchmarkStepParallel measures a full tick, and intent generation alone,
// for several worker counts and tile sizes. workers=1 is the sequential
// baseline.
func BenchmarkStepParallel(b *testing.B) {
	settings := []Parallelism{
		{Workers: 1}, {Workers: 2}, {Workers: 4}, {Workers: 8}, {Workers: 16},
		{Workers: 16, TileSize: 8}, {Workers: 16, TileSize: 16}, {Workers: 16, TileSize: 64},
	}
	for _, size := range benchSizes[1:] {
		for _, p := range settings {
			name := fmt.Sprintf("size=%d/workers=%d/tile=%d", size, p.Workers, p.tileSize())
			w, warm := warmBenchWorld(b, size)
			generate, err := NewParallelBehaviorGenerator(DefaultBehaviorRules(), p)
			if err != nil {
				b.Fatal(err)
			}
			w.generate, w.parallelism = generate, p
			b.Run(name+"/step", func(b *testing.B) {
				for b.Loop() {
					b.StopTimer()
					w.state = warm.clone()
					b.StartTimer()
					if err := w.Step(); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run(name+"/intents", func(b *testing.B) {
				for b.Loop() {
					if _, err := generate(w.config, warm); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
