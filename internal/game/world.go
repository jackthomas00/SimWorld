package game

import (
	"fmt"

	"github.com/jackthomas00/simworld/internal/sim"
)

// EnergyScale is how many units the game uses for one unit of energy in the
// engine's default rules. Energy is whole numbers and a step already cost the
// least possible, 1, so everything else is scaled up instead: that makes room
// for costs that are small next to a meal.
const EnergyScale = 10

// WorldSettings describe the game's world. They start from
// sim.DefaultExperiment and change only what the game needs: populations per
// cell, a fertility map so plants grow in meadows, and crowd limits on
// births so herds level off below a full map, and a finer energy scale with
// its own costs of living. The engine's defaults are not touched.
type WorldSettings struct {
	// Per 1000 cells at the start. Plants go on fertile cells only.
	Plants, Herbivores, Predators int
	Fertility                     sim.FertilityRules
	HerbivoreCrowdLimit           int32
	PredatorCrowdLimit            int32
	// Population floors per 1000 cells: below them, creatures wander in, at
	// most Arrivals of the kind per tick, with the kind's starting energy.
	// Zero disables a floor.
	HerbivoreFloor, PredatorFloor       int
	HerbivoreArrivals, PredatorArrivals int32
	// Upkeep is what each kind pays every tick just to live, and StepCost
	// what either pays on top for each cell it walks, in game units (see
	// EnergyScale).
	HerbivoreUpkeep, PredatorUpkeep, StepCost int64
	// HerbivoreBirthCost is what a herbivore pays for each birth, in game
	// units.
	HerbivoreBirthCost int64
	// HerbivoreSpacing is the number of neighbors at which an AI herbivore
	// moves apart instead of grazing in place. Zero disables it.
	HerbivoreSpacing int32
}

// DefaultWorldSettings are the settings cmd/simworld-game serves.
func DefaultWorldSettings() WorldSettings {
	return WorldSettings{
		// About half the cells are fertile, and initial plants fill about a
		// fifth of them.
		Plants: 100, Herbivores: 50, Predators: 7,
		Fertility: sim.FertilityRules{Scale: 10, Threshold: 500},
		// Herbivores move apart at three neighbors and give birth only with
		// none. The two go together: spacing alone let herds breed past the
		// birth limit and doubled the population. Without floors a predator
		// limit made predators die out; with them it only trims their booms
		// (see docs/game.md).
		HerbivoreSpacing: 3, HerbivoreCrowdLimit: 1, PredatorCrowdLimit: 3,
		// Floors keep both kinds in the world for good, whatever happens to
		// them; the populations swing freely above.
		HerbivoreFloor: 10, PredatorFloor: 2,
		// After a predator boom, herbivores arriving one at a time were eaten
		// as fast as they came.
		HerbivoreArrivals: 4, PredatorArrivals: 1,
		// A well-fed herbivore (400) lasts 400 ticks sitting still or 200
		// walking without a meal: 80 and 40 seconds at 5 ticks a second.
		HerbivoreUpkeep: 1, PredatorUpkeep: 10, StepCost: 1,
		// Three times the engine's price: cheaper walking feeds herbivores
		// better, and at the old price they bred into bigger, denser booms.
		HerbivoreBirthCost: 300,
	}
}

// DefaultWorld is the game world with DefaultWorldSettings on a size x size
// grid. It is the world cmd/simworld-game serves and cmd/simworld-bots tests
// against.
func DefaultWorld(seed uint64, size int32) (*sim.World, error) {
	return NewWorld(seed, size, DefaultWorldSettings())
}

// NewWorld builds a size x size game world from settings.
func NewWorld(seed uint64, size int32, s WorldSettings) (*sim.World, error) {
	e := sim.DefaultExperiment()
	config := e.Config
	cells := int(size) * int(size)
	config.InitialPlants = s.Plants * cells / 1000
	config.InitialHerbivores = s.Herbivores * cells / 1000
	config.InitialPredators = s.Predators * cells / 1000
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = size, size, size, size
	config.Seed = seed
	rules, behavior, initial := e.Rules, e.Behavior, e.Initial
	scaleEnergy(&rules, &behavior, &initial)
	rules.Metabolism = sim.MetabolismRules{Herbivore: s.HerbivoreUpkeep, Predator: s.PredatorUpkeep}
	rules.Movement.EnergyCost = s.StepCost
	rules.Aging.SpareControlled = true
	rules.Reproduction.Herbivore.EnergyCost = s.HerbivoreBirthCost
	rules.Environment.Fertility = s.Fertility
	rules.Reproduction.Herbivore.CrowdLimit = s.HerbivoreCrowdLimit
	rules.Reproduction.Predator.CrowdLimit = s.PredatorCrowdLimit
	if n := s.HerbivoreFloor * cells / 1000; n > 0 {
		rules.Immigration.Herbivore = sim.Immigration{Floor: int32(n), PerTick: s.HerbivoreArrivals, Energy: initial.Herbivore}
	}
	if n := s.PredatorFloor * cells / 1000; n > 0 {
		rules.Immigration.Predator = sim.Immigration{Floor: int32(n), PerTick: s.PredatorArrivals, Energy: initial.Predator}
	}
	behavior.HerbivoreSpacing = s.HerbivoreSpacing
	return sim.NewPopulatedWorld(fmt.Sprintf("game-seed-%d", seed), config, initial, sim.WithRules(rules), sim.WithBehavior(behavior))
}

// scaleEnergy converts every amount of energy in the engine's default rules
// to game units. WorldSettings sets the rest: upkeep, steps and herbivore
// births.
func scaleEnergy(rules *sim.Rules, behavior *sim.BehaviorRules, initial *sim.InitialEnergy) {
	env, births := &rules.Environment, &rules.Reproduction
	for _, v := range []*int64{
		&env.PlantGrowth, &env.SeedThreshold, &env.SeedCost, &env.SeedlingEnergy, &env.SproutEnergy,
		&births.Herbivore.OffspringEnergy,
		&births.Predator.EnergyCost, &births.Predator.OffspringEnergy,
		&behavior.HerbivoreBite, &behavior.HerbivoreReproduceAt,
		&behavior.PredatorReproduceAt, &behavior.PredatorSatedAt,
		&initial.Plant, &initial.Herbivore, &initial.Predator,
	} {
		*v *= EnergyScale
	}
}
