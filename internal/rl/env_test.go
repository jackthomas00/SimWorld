package rl

import (
	"errors"
	"math/rand"
	"slices"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

func newEnv(t testing.TB, config Config) *Env {
	t.Helper()
	e, err := NewEnv(config)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func reset(t testing.TB, e *Env, seed uint64) []float32 {
	t.Helper()
	obs, err := e.Reset(seed)
	if err != nil {
		t.Fatal(err)
	}
	return obs
}

func step(t testing.TB, e *Env, a Action) StepResult {
	t.Helper()
	r, err := e.Step(a)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

type policy func(obs []float32) Action

func stay([]float32) Action { return ActionStay }

func random(rng *rand.Rand) policy {
	return func([]float32) Action { return Action(rng.Intn(NumActions)) }
}

// greedy eats what it can reach, else walks to the nearest food it sees, else
// walks at random. It uses only the observation, as a learned policy would.
func greedy(rng *rand.Rand, radius int) policy {
	side := 2*radius + 1
	return func(obs []float32) Action {
		best, bx, by := radius+1, 0, 0
		for i, food := range obs[:side*side] {
			x, y := i%side-radius, i/side-radius
			if d := max(x, -x, y, -y); food > 0 && d < best {
				best, bx, by = d, x, y
			}
		}
		switch {
		case best <= 1:
			return ActionEat
		case best > radius:
			return Action(1 + rng.Intn(8))
		}
		dir := [2]int32{int32(min(1, max(-1, bx))), int32(min(1, max(-1, by)))}
		return Action(1 + slices.Index(moveOffsets[:], dir))
	}
}

func survival(t testing.TB, e *Env, seed uint64, choose policy) int {
	t.Helper()
	obs, total := reset(t, e, seed), 0.0
	for {
		r := step(t, e, choose(obs))
		total += r.Reward
		if r.Terminated || r.Truncated {
			return int(total)
		}
		obs = r.Observation
	}
}

// The task is worth learning only if foraging beats doing nothing and acting at
// random by far, and even simple foraging leaves something to improve.
func TestForagingPays(t *testing.T) {
	const episodes = 200
	e := newEnv(t, DefaultConfig())
	rng := rand.New(rand.NewSource(1))
	mean := func(p policy) float64 {
		total := 0
		for seed := range uint64(episodes) {
			total += survival(t, e, seed, p)
		}
		return float64(total) / episodes
	}
	idle, rand, forage := mean(stay), mean(random(rng)), mean(greedy(rng, 3))
	t.Logf("mean ticks survived over %d seeds: idle %.0f, random %.0f, greedy %.0f of %d",
		episodes, idle, rand, forage, e.config.MaxSteps)
	if forage < 3*idle || forage < 3*rand {
		t.Errorf("foraging does not clearly pay")
	}
	if forage > 0.9*float64(e.config.MaxSteps) {
		t.Errorf("greedy foraging nearly always survives, so there is nothing to learn")
	}
}

func TestAgentStartsAlone(t *testing.T) {
	c := DefaultConfig()
	c.StartEnergy = 100 // enough to reproduce under the default behavior
	e := newEnv(t, c)
	reset(t, e, 1)
	if n := len(e.state.Creatures); n != 1 {
		t.Fatalf("%d creatures at the start, want 1", n)
	}
}

func TestEpisodesAreDeterministic(t *testing.T) {
	a, b := newEnv(t, DefaultConfig()), newEnv(t, DefaultConfig())
	reset(t, b, 99) // an earlier episode must leave nothing behind
	step(t, b, 3)

	rng := rand.New(rand.NewSource(7))
	for seed := range uint64(20) {
		if !slices.Equal(reset(t, a, seed), reset(t, b, seed)) {
			t.Fatalf("seed %d: first observations differ", seed)
		}
		for {
			action := Action(rng.Intn(NumActions))
			x, y := step(t, a, action), step(t, b, action)
			if a.StateHash() != b.StateHash() || !slices.Equal(x.Observation, y.Observation) ||
				x.Reward != y.Reward || x.Terminated != y.Terminated || x.Truncated != y.Truncated {
				t.Fatalf("seed %d, step %d: same actions, different results", seed, a.steps)
			}
			if x.Terminated || x.Truncated {
				break
			}
		}
	}
}

func TestSeedsGiveDifferentWorlds(t *testing.T) {
	e := newEnv(t, DefaultConfig())
	seen := map[sim.StateHash]uint64{}
	for seed := range uint64(100) {
		reset(t, e, seed)
		h := e.StateHash()
		if other, ok := seen[h]; ok {
			t.Fatalf("seeds %d and %d start the same", other, seed)
		}
		seen[h] = seed
	}
}

// place puts the running episode's herbivore and plants where a test wants
// them, by building the world by hand.
func place(t *testing.T, config Config, at sim.Position, plants ...sim.Position) *Env {
	t.Helper()
	config.Plants, config.Sprouts = 0, 0
	e := newEnv(t, config)
	reset(t, e, 1)
	w, err := config.newWorld(1)
	if err != nil {
		t.Fatal(err)
	}
	id := w.State().CreatureIDs[0]
	world := sim.NewWorld("rl", w.Config(), sim.WithBehavior(sim.DefaultBehaviorRules()), sim.WithRules(config.rules()))
	world.AddCreature(sim.Creature{ID: id, Kind: sim.KindHerbivore, Position: at, Controller: agent, Energy: config.StartEnergy, Health: 1})
	for _, p := range plants {
		world.AddPlant(sim.Plant{Position: p, Energy: config.PlantEnergy, Health: 1})
	}
	e.world, e.state, e.self = world, world.State(), id
	return e
}

func (e *Env) me() sim.Creature { return e.state.Creatures[e.self] }

func TestActions(t *testing.T) {
	c := DefaultConfig()
	at := sim.Position{X: 5, Y: 5}

	t.Run("move", func(t *testing.T) {
		for i, o := range moveOffsets {
			e := place(t, c, at)
			step(t, e, Action(i+1))
			if want := (sim.Position{X: 5 + o[0], Y: 5 + o[1]}); e.me().Position != want {
				t.Errorf("action %d moved to %v, want %v", i+1, e.me().Position, want)
			}
			if want := c.StartEnergy - c.Upkeep - c.MoveCost; e.me().Energy != want {
				t.Errorf("energy after a move = %d, want %d", e.me().Energy, want)
			}
		}
	})
	t.Run("eat the nearest", func(t *testing.T) {
		e := place(t, c, at, sim.Position{X: 6, Y: 5}, at)
		step(t, e, ActionEat)
		if want := c.StartEnergy - c.Upkeep + c.Bite; e.me().Energy != want {
			t.Errorf("energy after a bite = %d, want %d", e.me().Energy, want)
		}
		if p := e.state.Plants[e.state.PlantIDs[1]]; p.Position != at || p.Energy != c.PlantEnergy-c.Bite {
			t.Errorf("the plant underfoot was not the one eaten: %+v", p)
		}
	})
	t.Run("impossible actions only cost upkeep", func(t *testing.T) {
		corner := sim.Position{}
		for _, a := range []Action{ActionStay, ActionEat, 1} {
			e := place(t, c, corner, sim.Position{X: 2, Y: 0})
			step(t, e, a)
			if e.me().Position != corner || e.me().Energy != c.StartEnergy-c.Upkeep {
				t.Errorf("action %d: at %v with %d energy", a, e.me().Position, e.me().Energy)
			}
		}
	})
}

func TestObservation(t *testing.T) {
	c := DefaultConfig()
	// In the top left corner, with food two right and one down, and food just
	// out of view.
	e := place(t, c, sim.Position{}, sim.Position{X: 2, Y: 1}, sim.Position{X: 4, Y: 0})
	obs := e.observe()
	if len(obs) != 99 || len(obs) != c.ObservationSize() {
		t.Fatalf("observation has %d values, want 99", len(obs))
	}
	for i, v := range obs[:49] {
		want := float32(0)
		if i == 4*7+5 {
			want = 1
		}
		if v != want {
			t.Errorf("food at cell %d = %v, want %v", i, v, want)
		}
	}
	for i, v := range obs[49:98] {
		want := float32(0)
		if i%7 < 3 || i/7 < 3 {
			want = 1
		}
		if v != want {
			t.Errorf("wall at cell %d = %v, want %v", i, v, want)
		}
	}
	if obs[98] != 0.5 {
		t.Errorf("energy = %v, want 0.5", obs[98])
	}
}

func TestView(t *testing.T) {
	c := DefaultConfig()
	e := newEnv(t, c)
	if _, err := e.View(); !errors.Is(err, ErrNotRunning) {
		t.Errorf("view before reset: %v", err)
	}
	e = place(t, c, sim.Position{X: 3, Y: 5}, sim.Position{X: 2, Y: 1})
	before := e.StateHash()
	v, err := e.View()
	if err != nil {
		t.Fatal(err)
	}
	if v.X != 3 || v.Y != 5 || v.Energy != c.StartEnergy || !v.Alive {
		t.Errorf("herbivore = %+v", v)
	}
	for i, food := range v.Food {
		if want := i == 1*16+2; (food == 1) != want || (food == 0) == want {
			t.Errorf("food at cell %d = %v", i, food)
		}
	}
	if e.StateHash() != before {
		t.Error("looking changed the world")
	}
}

func TestEpisodeEnds(t *testing.T) {
	c := DefaultConfig()
	c.Plants, c.Sprouts, c.StartEnergy = 0, 0, 10

	t.Run("death", func(t *testing.T) {
		e := newEnv(t, c)
		reset(t, e, 1)
		for left := e.me().Energy; left > 1; left-- {
			if r := step(t, e, ActionStay); r.Reward != 1 || r.Terminated || r.Truncated {
				t.Fatalf("with %d energy: %+v", left, r)
			}
		}
		if r := step(t, e, ActionStay); r.Reward != 0 || !r.Terminated || r.Truncated {
			t.Fatalf("starving: %+v", r)
		}
		if _, err := e.Step(ActionStay); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("step after death: %v", err)
		}
		reset(t, e, 1)
		step(t, e, ActionStay)
	})
	t.Run("time limit", func(t *testing.T) {
		c := c
		c.MaxSteps = 2
		e := newEnv(t, c)
		reset(t, e, 1)
		step(t, e, ActionStay)
		if r := step(t, e, ActionStay); r.Reward != 1 || r.Terminated || !r.Truncated {
			t.Fatalf("at the limit: %+v", r)
		}
		if _, err := e.Step(ActionStay); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("step after the limit: %v", err)
		}
	})
}

func TestMisuse(t *testing.T) {
	e := newEnv(t, DefaultConfig())
	if _, err := e.Step(ActionStay); !errors.Is(err, ErrNotRunning) {
		t.Errorf("step before reset: %v", err)
	}
	reset(t, e, 1)
	before := e.StateHash()
	for _, a := range []Action{-1, NumActions} {
		if _, err := e.Step(a); !errors.Is(err, ErrInvalidAction) {
			t.Errorf("action %d: %v", a, err)
		}
	}
	if e.StateHash() != before {
		t.Error("an invalid action changed the world")
	}
	c := DefaultConfig()
	c.Upkeep = 0
	if _, err := NewEnv(c); err == nil {
		t.Error("an environment without upkeep was accepted")
	}
}

// BenchmarkStep reports the cost of one training step, resets included.
func BenchmarkStep(b *testing.B) {
	e := newEnv(b, DefaultConfig())
	rng := rand.New(rand.NewSource(1))
	choose, seed := greedy(rng, 3), uint64(0)
	obs := reset(b, e, seed)
	for b.Loop() {
		r := step(b, e, choose(obs))
		if obs = r.Observation; r.Terminated || r.Truncated {
			seed++
			obs = reset(b, e, seed)
		}
	}
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "steps/s")
}
