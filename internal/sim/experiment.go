package sim

import (
	"fmt"
	"slices"
)

// InitialEnergy sets the starting energy of each kind placed by
// NewPopulatedWorld. Every value used must be positive.
type InitialEnergy struct {
	Plant     int64
	Herbivore int64
	Predator  int64
}

// NewPopulatedWorld creates a world holding config.InitialHerbivores,
// config.InitialPredators and config.InitialPlants entities at random cells.
// Creatures occupy distinct cells, as do plants; a plant may share a cell
// with a creature. IDs go to herbivores, then predators, then plants.
//
// Placement is a deterministic function of config. Creature cells come from a
// Fisher-Yates shuffle of every cell, drawn from the stream (seed, tick 0,
// actor 0, DecisionKindInitialPlacement, ordinal 0); plant cells come from a
// second shuffle using ordinal 1. Each shuffle draws exactly cells-1 values.
//
// Starting ages are staggered so the founders do not all reach their lifespan
// on the same tick. Each entity, in ID order, draws one value from ordinal 2;
// its age is that value modulo its kind's lifespan from the world's
// AgingRules, or zero when the kind has no lifespan.
func NewPopulatedWorld(id string, config WorldConfig, energy InitialEnergy, opts ...WorldOption) (*World, error) {
	w := NewWorld(id, config, opts...)
	if err := validateState(config, w.State()); err != nil {
		return nil, err
	}

	cells := int64(config.Width) * int64(config.Height)
	creatures := int64(config.InitialHerbivores) + int64(config.InitialPredators)
	switch {
	case config.InitialHerbivores < 0 || config.InitialPredators < 0 || config.InitialPlants < 0:
		return nil, fmt.Errorf("initial populations must be non-negative: %d plants, %d herbivores, %d predators",
			config.InitialPlants, config.InitialHerbivores, config.InitialPredators)
	case creatures > cells:
		return nil, fmt.Errorf("%d creatures do not fit in %d cells", creatures, cells)
	case int64(config.InitialPlants) > cells:
		return nil, fmt.Errorf("%d plants do not fit in %d cells", config.InitialPlants, cells)
	}
	for _, e := range []struct {
		kind   string
		count  int
		energy int64
	}{
		{"plant", config.InitialPlants, energy.Plant},
		{"herbivore", config.InitialHerbivores, energy.Herbivore},
		{"predator", config.InitialPredators, energy.Predator},
	} {
		if e.count > 0 && e.energy <= 0 {
			return nil, fmt.Errorf("initial %s energy must be positive: %d", e.kind, e.energy)
		}
	}

	lifespans := w.rules.Aging
	ages := NewDecisionRandom(config.Seed, 0, 0, DecisionKindInitialPlacement, 2)
	startAge := func(lifespan uint32) uint32 {
		draw := ages.Uint32()
		if lifespan == 0 {
			return 0
		}
		return draw % lifespan
	}

	standing, err := placeInitialStructures(w, config)
	if err != nil {
		return nil, err
	}
	water := waterFor(config)
	clear := func(cells []Position) []Position {
		if len(standing) == 0 && water == nil {
			return cells
		}
		return slices.DeleteFunc(cells, func(p Position) bool { return standing[p] || water.at(p) })
	}

	creatureCells := clear(shuffledCells(config, 0))
	if creatures > int64(len(creatureCells)) {
		return nil, fmt.Errorf("%d creatures do not fit in %d cells without trees, rock or water", creatures, len(creatureCells))
	}
	for i := range config.InitialHerbivores {
		w.AddCreature(Creature{
			Kind: KindHerbivore, Position: creatureCells[i],
			Energy: energy.Herbivore, Health: 1, Age: startAge(lifespans.Herbivore),
		})
	}
	for i := range config.InitialPredators {
		w.AddCreature(Creature{
			Kind: KindPredator, Position: creatureCells[config.InitialHerbivores+i],
			Energy: energy.Predator, Health: 1, Age: startAge(lifespans.Predator),
		})
	}
	plantCells := clear(shuffledCells(config, 1))
	if fert := w.rules.Environment.Fertility; fert.Enabled() || fert.Rock.Enabled() {
		fertility, err := newFertilityMap(config, fert)
		if err != nil {
			return nil, err
		}
		plantCells = slices.DeleteFunc(plantCells, func(p Position) bool { return !fertility.fertile(p) })
		if config.InitialPlants > len(plantCells) {
			return nil, fmt.Errorf("%d plants do not fit in %d fertile cells", config.InitialPlants, len(plantCells))
		}
	}
	if config.InitialPlants > len(plantCells) {
		return nil, fmt.Errorf("%d plants do not fit in %d cells without trees, rock or water", config.InitialPlants, len(plantCells))
	}
	for i := range config.InitialPlants {
		w.AddPlant(Plant{
			Position: plantCells[i],
			Energy:   energy.Plant, Health: 1, Age: startAge(lifespans.Plant),
		})
	}
	return w, nil
}

// placeInitialStructures starts the world with TreeRules.Floor trees and then
// OutcropRules.Floor outcrops, each on cells in an order drawn from the initial
// placement stream, with ordinal 3 for trees and 4 for outcrops, and returns
// the cells they fill. No ground suits both, so neither takes a cell from the
// other.
func placeInitialStructures(w *World, config WorldConfig) (map[Position]bool, error) {
	standing := map[Position]bool{}
	for _, g := range []struct {
		growth  structureGrowth
		ordinal uint64
	}{{w.rules.Trees.growth(), 3}, {w.rules.Outcrops.growth(), 4}} {
		if err := g.growth.validate(); err != nil {
			return nil, err
		}
		if g.growth.floor == 0 {
			continue
		}
		fertility, err := newFertilityMap(config, w.rules.Environment.Fertility)
		if err != nil {
			return nil, err
		}
		cells := slices.DeleteFunc(shuffledCells(config, g.ordinal), func(p Position) bool { return !g.growth.ground(fertility, p) })
		if int(g.growth.floor) > len(cells) {
			return nil, fmt.Errorf("%d %ss do not fit in %d suitable cells", g.growth.floor, g.growth.grown.Kind, len(cells))
		}
		for _, p := range cells[:g.growth.floor] {
			st := g.growth.grown
			st.Position = p
			w.AddStructure(st)
			standing[p] = true
		}
	}
	return standing, nil
}

func shuffledCells(config WorldConfig, ordinal uint64) []Position {
	cells := make([]Position, 0, int(config.Width)*int(config.Height))
	for y := range config.Height {
		for x := range config.Width {
			cells = append(cells, Position{X: x, Y: y})
		}
	}
	rng := NewDecisionRandom(config.Seed, 0, 0, DecisionKindInitialPlacement, ordinal)
	for i := len(cells) - 1; i > 0; i-- {
		j := int(rng.Uint32() % uint32(i+1))
		cells[i], cells[j] = cells[j], cells[i]
	}
	return cells
}

// Census summarizes one committed state.
type Census struct {
	Tick            Tick
	Plants          int
	Herbivores      int
	Predators       int
	PlantEnergy     int64
	HerbivoreEnergy int64
	PredatorEnergy  int64
}

func CensusOf(state WorldState) Census {
	c := Census{Tick: state.Tick}
	for _, id := range state.PlantIDs {
		if p := state.Plants[id]; p.IsAlive() {
			c.Plants++
			c.PlantEnergy += p.Energy
		}
	}
	for _, id := range state.CreatureIDs {
		creature := state.Creatures[id]
		if !creature.IsAlive() {
			continue
		}
		switch creature.Kind {
		case KindHerbivore:
			c.Herbivores++
			c.HerbivoreEnergy += creature.Energy
		case KindPredator:
			c.Predators++
			c.PredatorEnergy += creature.Energy
		}
	}
	return c
}

// Experiment describes a population run, repeated across seeds.
type Experiment struct {
	// Config supplies the dimensions and initial populations. Its Seed is
	// replaced by each trial's seed.
	Config   WorldConfig
	Rules    Rules
	Behavior BehaviorRules
	Initial  InitialEnergy
	Ticks    int
	// SampleEvery records a census every this many ticks. Zero records only
	// the first and final states.
	SampleEvery int
	// Parallelism spreads each world's intent generation over goroutines. It
	// does not change results.
	Parallelism Parallelism
}

// Sample is a census taken during a trial, with the hash of the state it
// summarizes. Two runs that agree on every sample hash passed through the same
// states at those ticks.
type Sample struct {
	Census
	Hash StateHash
}

func sampleOf(state WorldState) Sample {
	return Sample{Census: CensusOf(state), Hash: state.Hash()}
}

// Trial is the outcome of one seeded run.
type Trial struct {
	Seed    uint64
	Samples []Sample
	Final   Sample
	// Extinction ticks are the first tick a population that started above
	// zero reached zero, or zero if it never did. "Started" means the state
	// the trial began from, which for a resumed world is the checkpoint.
	PlantsExtinctAt     Tick
	HerbivoresExtinctAt Tick
	PredatorsExtinctAt  Tick
}

// Coexisted reports whether every population that started above zero
// survived the whole run.
func (t Trial) Coexisted() bool {
	return t.PlantsExtinctAt == 0 && t.HerbivoresExtinctAt == 0 && t.PredatorsExtinctAt == 0
}

// DefaultExperiment is the setup DefaultRules and DefaultBehaviorRules were
// tuned against: an 80x80 world run for 2000 ticks.
func DefaultExperiment() Experiment {
	return Experiment{
		Config: WorldConfig{
			Width: 80, Height: 80, RegionWidth: 80, RegionHeight: 80,
			InitialPlants: 1200, InitialHerbivores: 320, InitialPredators: 48,
		},
		Rules:    DefaultRules(),
		Behavior: DefaultBehaviorRules(),
		Initial:  InitialEnergy{Plant: 10, Herbivore: 15, Predator: 60},
		Ticks:    2000,
	}
}

// NewWorld builds the experiment's starting world for seed.
func (e Experiment) NewWorld(seed uint64) (*World, error) {
	if err := e.Behavior.Validate(); err != nil {
		return nil, err
	}
	config := e.Config
	config.Seed = seed
	return NewPopulatedWorld("experiment", config, e.Initial,
		WithRules(e.Rules), WithBehavior(e.Behavior), WithParallelism(e.Parallelism))
}

// Run builds the world for seed and runs it for e.Ticks ticks.
func (e Experiment) Run(seed uint64) (Trial, error) {
	w, err := e.NewWorld(seed)
	if err != nil {
		return Trial{}, err
	}
	return RunWorld(w, e.Ticks, e.SampleEvery)
}

// RunWorld steps w ticks times and records a trial; w is left at the final
// state, so it can be checkpointed afterwards. The first sample is w's
// starting state and the last is the final state. In between, a sample is
// taken at every tick that is a multiple of sampleEvery (zero disables them).
// Sampling uses absolute ticks, so a world resumed from a checkpoint is
// sampled at the same ticks as an uninterrupted run.
func RunWorld(w *World, ticks, sampleEvery int) (Trial, error) {
	return RunWorldEach(w, ticks, sampleEvery, nil)
}

// RunWorldEach is RunWorld that calls after, when it is not nil, after each
// committed tick, for example to write checkpoints. An error from after
// stops the run.
func RunWorldEach(w *World, ticks, sampleEvery int, after func(*World) error) (Trial, error) {
	start := w.State()
	seed := w.Config().Seed
	trial := Trial{Seed: seed}
	sample := sampleOf(start)
	first := sample.Census
	trial.Samples = append(trial.Samples, sample)
	for i := 1; i <= ticks; i++ {
		if err := w.Step(); err != nil {
			return trial, fmt.Errorf("seed %d tick %d: %w", seed, start.Tick+Tick(i), err)
		}
		if after != nil {
			if err := after(w); err != nil {
				return trial, fmt.Errorf("seed %d tick %d: %w", seed, start.Tick+Tick(i), err)
			}
		}
		state := w.State()
		census := CensusOf(state)
		markExtinct(&trial.PlantsExtinctAt, first.Plants, census.Plants, census.Tick)
		markExtinct(&trial.HerbivoresExtinctAt, first.Herbivores, census.Herbivores, census.Tick)
		markExtinct(&trial.PredatorsExtinctAt, first.Predators, census.Predators, census.Tick)
		if i == ticks || (sampleEvery > 0 && census.Tick%Tick(sampleEvery) == 0) {
			sample = Sample{Census: census, Hash: state.Hash()}
			trial.Samples = append(trial.Samples, sample)
		}
	}
	trial.Final = sample
	return trial, nil
}

func (e Experiment) RunSeeds(seeds ...uint64) ([]Trial, error) {
	trials := make([]Trial, 0, len(seeds))
	for _, seed := range seeds {
		trial, err := e.Run(seed)
		if err != nil {
			return trials, err
		}
		trials = append(trials, trial)
	}
	return trials, nil
}

func markExtinct(at *Tick, start, now int, tick Tick) {
	if *at == 0 && start > 0 && now == 0 {
		*at = tick
	}
}
