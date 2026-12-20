package game

import (
	"fmt"
	"math"

	"github.com/jackthomas00/simworld/internal/sim"
)

// EnergyScale is how many units the game uses for one unit of energy in the
// engine's default rules. Energy is whole numbers and a step cannot cost less
// than 1, so the scale sets the pace: everything that stores energy grows with
// it and the costs of living do not, so at twice the scale hunger takes twice
// as long. Walking and eating are as fast as ever. At 75 a full meal lasts a
// walking person 5 minutes.
const EnergyScale = 75

// WorldSettings describe the game's world. They start from
// sim.DefaultExperiment and change only what the game needs: populations per
// cell, a fertility map so plants grow in meadows with trees on the barren
// land between them, crowd limits on
// births so herds level off below a full map, and a finer energy scale with
// its own costs of living. The engine's defaults are not touched.
type WorldSettings struct {
	// Per 1000 cells at the start. Plants go on fertile cells only.
	Plants, Herbivores, Predators int
	Fertility                     sim.FertilityRules
	// Water is the lakes and rivers.
	Water               sim.WaterRules
	HerbivoreCrowdLimit int32
	PredatorCrowdLimit  int32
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
	// HerbivoreNewborn is the energy a newborn herbivore starts with, in game
	// units. It must be at most HerbivoreBirthCost.
	HerbivoreNewborn int64
	// PredatorBirthAt is the energy at which a predator gives birth and
	// PredatorBirthCost what it pays, in game units. At 0 predators never give
	// birth, and PredatorFloor is how many there are: a new one wanders in for
	// each that dies. A slow predator rarely starves, so nothing else keeps
	// their number down (see docs/game-history.md).
	PredatorBirthAt, PredatorBirthCost int64
	// HerbivoreLifespan and PredatorLifespan are the ticks after which each
	// dies of old age. People do not age.
	HerbivoreLifespan, PredatorLifespan uint32
	// PlantGrowth is the energy each plant gains per tick, in game units.
	PlantGrowth int64
	// PlantMax is the energy at which a plant is ripe and stops growing.
	PlantMax int64
	// SproutEnergy is what a plant that comes up by itself on a meadow holds,
	// in game units. It is most of what herbivores live on, so it sets how
	// many there are.
	SproutEnergy int64
	// HerbivoreSpacing is the number of neighbors at which an AI herbivore
	// moves apart instead of grazing in place. Zero disables it.
	HerbivoreSpacing int32
	// HerbivoreFull is the energy at which a herbivore stops eating, in game
	// units.
	HerbivoreFull int64
	// Trees per 1000 cells, all on barren ground. One that is used up is
	// replaced somewhere else. TreeWood is the wood each holds.
	Trees    int
	TreeWood int64
	// Outcrops per 1000 cells, all on the rocky ground of Fertility.Rock, and
	// the stone each holds. They are replaced as trees are.
	Outcrops     int
	OutcropStone int64
	// Work is how fast people gather wood and stone, how much they carry and
	// what each thing they build costs, and what seeds bring.
	Work sim.WorkRules
	// AlarmRadius is how near another herbivore must be for its fright of a
	// predator to spread. Zero disables it.
	AlarmRadius int32
	// EscapeSteps is how far ahead a cornered herbivore looks for a way around
	// a predator or person. Zero makes it stand still.
	EscapeSteps int32
	// Stroll is how predators that are not hungry spend their time.
	Stroll sim.StrollRules
	// People are what players play: what one starts with, pays per tick to
	// live, may bite off a plant and is full at, in game units, and how far
	// from predators one appears when there is room. Each pays StepCost too.
	PersonEnergy, PersonUpkeep, PersonBite, PersonFull int64
	SpawnClearance                                     int32
	// Night sets the length of days and nights, and how far predators sense
	// prey at night.
	Night sim.NightRules
	// PersonFleeRadius is how near a person may come before herbivores run.
	// Zero means they never do.
	PersonFleeRadius int32
	// PersonStrike is how far a person can reach a herbivore, 1 or 2 cells.
	PersonStrike int32
	// Villages is how many villages to build, at most 2, where there is room for
	// them. The others are what is in the store of each at the start, the food in
	// game units.
	Villages                         int
	StoreFood, StoreWood, StoreStone int64
	// PersonHealth is how many bites kill a person, and BiteEvery how many
	// ticks a predator takes between two. A wounded person heals one every
	// HealEvery ticks while they have at least HealAt energy.
	PersonHealth, BiteEvery, HealEvery int32
	HealAt                             int64
	// RawShare is the percentage of a plant's energy that feeds a person who
	// eats it, and CookedShare the same next to a hearth.
	RawShare, CookedShare int64
}

// DefaultWorldSettings are the settings cmd/simworld-game serves.
func DefaultWorldSettings() WorldSettings {
	return WorldSettings{
		// About half the cells are fertile, and initial plants fill about a
		// fifth of them.
		Plants: 100, Herbivores: 45, Predators: 5,
		Fertility: sim.FertilityRules{Scale: 10, Threshold: 500,
			// A few patches without food or wood, about 10 cells across.
			Rock: sim.RockRules{Scale: 20, Share: 80}},
		// Lakes, and rivers that run out of them and dry up: about a tenth of
		// the world. Nothing is ever walled off by them.
		Water: sim.WaterRules{Scale: 16, Lakes: 180, Rivers: 40, Reach: 450},
		// Herbivores step apart as soon as they touch and give birth only
		// with no neighbor. Meadows keep them together without a rule for it.
		HerbivoreSpacing: 1, HerbivoreCrowdLimit: 1, PredatorCrowdLimit: 3,
		// Floors keep both kinds in the world for good, whatever happens to
		// them; the populations swing freely above. With this little
		// prey, 5 predators per 1000 cells killed people 60% more often by day.
		HerbivoreFloor: 10, PredatorFloor: 3,
		// After a predator boom, herbivores arriving one at a time were eaten
		// as fast as they came.
		HerbivoreArrivals: 4, PredatorArrivals: 1,
		// A well-fed herbivore lasts 10 minutes sitting still or 5 walking
		// without a meal, at 5 ticks a second. A predator hunts again about 40
		// seconds after a meal.
		HerbivoreUpkeep: 1, PredatorUpkeep: 8, StepCost: 1,
		// Three times the engine's price: cheaper walking feeds herbivores
		// better, and at the old price they bred into bigger, denser booms.
		HerbivoreBirthCost: 30 * EnergyScale,
		HerbivoreNewborn:   10 * EnergyScale,
		// At the engine's 10 one plant fed about five herbivores forever, so
		// only predators held their numbers down.
		PlantGrowth: 2,
		// A seedling is ripe after 15 minutes of nobody touching it, so a field
		// that nobody harvests is worth no more tomorrow.
		PlantMax: 24 * EnergyScale,
		// Two bites. At the engine's five there were about 400 herbivores on
		// 64x64, over twice as many as now, and they left half the plants.
		SproutEnergy: 2 * EnergyScale,
		// 10 and 20 minutes.
		HerbivoreLifespan: 3000, PredatorLifespan: 6000,
		HerbivoreFull: 40 * EnergyScale, AlarmRadius: 2,
		// Enough to slip out of a corner of the map past a predator 3 cells
		// away.
		EscapeSteps: 7,
		// Predators are fed seven eighths of the time. They walk at half the
		// pace of a hunt for 6 seconds at a time, two times in three, and
		// shadow herds from where the herd does not see them.
		Stroll: sim.StrollRules{Bout: 30, Walk: 65, StepEvery: 2, Follow: 7},
		// Roughly one barren cell in sixteen: a tree is always a short walk
		// from a meadow, and there is room to walk between them.
		Trees: 30, TreeWood: 10,
		// One rocky cell in ten. One outcrop fills you up, as one tree does.
		Outcrops: 8, OutcropStone: 10,
		// One tree fills your arms, in 10 ticks, and that is five walls: four
		// close a shelter. A door costs a wall and a half, so three walls and
		// a door take 9: still one tree.
		Work: sim.WorkRules{Gather: 1, Carry: 10, WallWood: 2, DoorWood: 3, StoneCarry: 10,
			// Most of what you can carry from one trip to the rocks.
			BedWood: 4, BedStone: 8, HearthWood: 4, HearthStone: 6,
			// Nearly every bite gives a seed, so one meal fills your pockets. A
			// seedling holds less than a seed takes: it has to grow before it
			// gives one back.
			SeedCarry: 10, SeedBite: EnergyScale, SeedlingEnergy: EnergyScale / 3,
			// A ripe plant takes 64 ticks to bring in with a tool and 257 without,
			// and gives 360 food, about a
			// fifth of what a person eats in a day. Ten people eat three quarters
			// of what a whole field of 40 gives.
			Harvest: 7, HarvestShare: 20, HarvestSeeds: 2, FoodCarry: 20 * EnergyScale,
			// About 4000 ticks of harvesting a day wear out 17 tools, so a village
			// of farmers wants 34 stone a day.
			ToolWood: 1, ToolStone: 2, ToolUses: 240, ToolFactor: 4},
		// A person lives as a herbivore does, and can hunt as well as graze.
		// Going from half full to full takes 56 bites of raw plants, 11 seconds
		// in which you stand still, or 27 beside a hearth.
		PersonEnergy: 30 * EnergyScale, PersonUpkeep: 1, PersonBite: 3 * EnergyScale, PersonFull: 40 * EnergyScale,
		// Predators see 3 cells, so one 6 away is neither a surprise nor
		// already hunting you.
		SpawnClearance: 6,
		// 4 minutes of day and 1 of night, at 5 ticks a second.
		Night: sim.NightRules{Cycle: 1500, Length: 300, PredatorSense: 6},
		// A hunter who reacts 2 ticks late catches a herbivore in 5 ticks on
		// average and 12 in the slowest tenth. If prey ran only at 2 cells, it
		// would be 3 and 6, and with a reach of 1 it is 13 and 30.
		PersonFleeRadius: 3, PersonStrike: 2, Villages: 2,
		// A day and a half for ten people.
		StoreFood: 400 * EnergyScale, StoreWood: 20, StoreStone: 30,
		// A lone predator needs 8 ticks from its first bite to its third, 1.6
		// seconds at 5 ticks a second. Healing one takes 10 seconds.
		PersonHealth: 3, BiteEvery: 4, HealEvery: 50, HealAt: 20 * EnergyScale,
		// Someone sitting at home lives off 4 or 5 plants, or 2 or 3 with a
		// hearth among them. At 100 one plant fed two people.
		RawShare: 12, CookedShare: 25,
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
	config.Seed, config.Water = seed, s.Water
	rules, behavior, initial := e.Rules, e.Behavior, e.Initial
	scaleEnergy(&rules, &behavior, &initial)
	rules.Metabolism = sim.MetabolismRules{Herbivore: s.HerbivoreUpkeep, Predator: s.PredatorUpkeep, Person: s.PersonUpkeep}
	rules.Aging.Herbivore, rules.Aging.Predator = s.HerbivoreLifespan, s.PredatorLifespan
	rules.People = sim.PersonRules{
		Energy: s.PersonEnergy, Health: s.PersonHealth, HealEvery: s.HealEvery, HealAt: s.HealAt,
		Bite: s.PersonBite, Full: s.PersonFull, SpawnClearance: s.SpawnClearance,
	}
	rules.Feeding.PersonBiteEvery, rules.Feeding.PersonStrike = s.BiteEvery, s.PersonStrike
	rules.Feeding.RawShare, rules.Feeding.CookedShare = s.RawShare, s.CookedShare
	rules.Work = s.Work
	rules.Movement.EnergyCost = s.StepCost
	rules.Reproduction.Herbivore.EnergyCost = s.HerbivoreBirthCost
	rules.Reproduction.Herbivore.OffspringEnergy = s.HerbivoreNewborn
	rules.Reproduction.Predator.EnergyCost = s.PredatorBirthCost
	behavior.PredatorReproduceAt = s.PredatorBirthAt
	if s.PredatorBirthAt == 0 {
		behavior.PredatorReproduceAt = math.MaxInt64
	}
	rules.Environment.Fertility = s.Fertility
	rules.Environment.PlantGrowth, rules.Environment.PlantMax = s.PlantGrowth, s.PlantMax
	rules.Environment.RoomsStayBare = true
	rules.Environment.SproutEnergy = s.SproutEnergy
	rules.Reproduction.Herbivore.CrowdLimit = s.HerbivoreCrowdLimit
	rules.Reproduction.Predator.CrowdLimit = s.PredatorCrowdLimit
	if n := s.HerbivoreFloor * cells / 1000; n > 0 {
		rules.Immigration.Herbivore = sim.Immigration{Floor: int32(n), PerTick: s.HerbivoreArrivals, Energy: initial.Herbivore}
	}
	if n := s.PredatorFloor * cells / 1000; n > 0 {
		rules.Immigration.Predator = sim.Immigration{Floor: int32(n), PerTick: s.PredatorArrivals, Energy: initial.Predator}
	}
	if n := s.Trees * cells / 1000; n > 0 {
		rules.Trees = sim.TreeRules{Floor: int32(n), PerTick: 1, Wood: s.TreeWood}
	}
	if n := s.Outcrops * cells / 1000; n > 0 {
		rules.Outcrops = sim.OutcropRules{Floor: int32(n), PerTick: 1, Stone: s.OutcropStone}
	}
	behavior.HerbivoreSpacing = s.HerbivoreSpacing
	behavior.HerbivoreSatedAt = s.HerbivoreFull
	behavior.HerbivoreAlarmRadius = s.AlarmRadius
	behavior.PersonFleeRadius = s.PersonFleeRadius
	behavior.HerbivoreEscapeSteps = s.EscapeSteps
	behavior.Stroll = s.Stroll
	behavior.Night = s.Night
	w, err := sim.NewPopulatedWorld(fmt.Sprintf("game-seed-%d", seed), config, initial, sim.WithRules(rules), sim.WithBehavior(behavior))
	if err != nil || s.Villages == 0 {
		return w, err
	}
	return buildVillages(w, s)
}

// scaleEnergy converts every amount of energy in the engine's default rules
// to game units. WorldSettings sets the rest: upkeep, steps, people and
// herbivore births.
func scaleEnergy(rules *sim.Rules, behavior *sim.BehaviorRules, initial *sim.InitialEnergy) {
	env, births := &rules.Environment, &rules.Reproduction
	for _, v := range []*int64{
		&env.PlantGrowth, &env.SeedThreshold, &env.SeedCost, &env.SeedlingEnergy, &env.SproutEnergy,
		&births.Predator.EnergyCost, &births.Predator.OffspringEnergy,
		&behavior.HerbivoreBite, &behavior.HerbivoreReproduceAt,
		&behavior.PredatorReproduceAt, &behavior.PredatorSatedAt,
		&initial.Plant, &initial.Herbivore, &initial.Predator,
	} {
		*v *= EnergyScale
	}
}
