package sim

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

// Work is what people do with materials: take wood from trees, walls and doors
// and stone from outcrops, and build walls and doors with wood. Planting seeds
// is work too. It has its own phase, after reproduction. Only players ask for
// it, so it is not part of Intents, which generators and distributed workers
// produce.

// GatherIntent asks the actor to take wood or stone from a structure next to
// them, whichever it holds, or to harvest food from a plant.
// Taking the last of it removes the structure, so this is also how walls and
// doors come down.
type GatherIntent struct {
	ActorID  EntityID `json:"actor"`
	TargetID EntityID `json:"target"`
}

// BuildIntent asks the actor to build a wall, door, bed or hearth on a cell
// next to them.
type BuildIntent struct {
	ActorID EntityID `json:"actor"`
	To      Position `json:"to"`
	// Kind is StructureWall, StructureDoor, StructureBed or StructureHearth.
	// Zero means a wall.
	Kind StructureKind `json:"kind,omitempty"`
}

// built is the kind of structure the intent asks for, or zero when it asks for
// something that cannot be built.
func (i BuildIntent) built() StructureKind {
	switch i.Kind {
	case 0, StructureWall:
		return StructureWall
	case StructureDoor, StructureBed, StructureHearth:
		return i.Kind
	}
	return 0
}

// PlantIntent asks the actor to plant a seed on a cell next to them.
type PlantIntent struct {
	ActorID EntityID `json:"actor"`
	To      Position `json:"to"`
}

// StoreIntent asks the actor to put things into a store next to them, or with
// negative amounts to take them out. All of it happens or none.
type StoreIntent struct {
	ActorID EntityID `json:"actor"`
	StoreID EntityID `json:"store"`
	Food    int64    `json:"food,omitempty"`
	Wood    int64    `json:"wood,omitempty"`
	Stone   int64    `json:"stone,omitempty"`
}

// MakeIntent asks the actor to make a stone tool from the wood and stone they
// carry.
type MakeIntent struct {
	ActorID EntityID `json:"actor"`
}

// WorkRules configure the work phase. The zero value disables it.
type WorkRules struct {
	// Gather is the most wood or stone taken in one action. Zero refuses all work. It
	// must be non-negative, and the other fields are checked only when it is
	// positive.
	Gather int64
	// Carry is the most wood a person can hold. It must be at least WallWood,
	// or nobody could build.
	Carry int64
	// WallWood is what a wall costs, and the wood it then holds. It must be
	// positive.
	WallWood int64
	// DoorWood is what a door costs, and the wood it then holds. Zero means
	// doors cannot be built. It must be non-negative and, when positive, at
	// most Carry.
	DoorWood int64
	// StoneCarry is the most stone a person can hold, apart from their wood.
	// Zero means nobody can take any. It must be non-negative.
	StoneCarry int64
	// BedWood and BedStone are what a bed costs, and what it then holds. Beds
	// cannot be built when both are zero. They must be non-negative and at most
	// Carry and StoneCarry.
	BedWood, BedStone int64
	// HearthWood and HearthStone are the same for a hearth.
	HearthWood, HearthStone int64
	// SeedCarry is the most seeds a person can hold. Zero means a world
	// without seeds or planting. It must be non-negative, and the two fields
	// below are checked only when it is positive.
	SeedCarry int64
	// SeedBite is the smallest bite of a plant that gives a person a seed. It
	// must be positive.
	SeedBite int64
	// SeedlingEnergy is what a planted seedling starts with. It must be
	// positive and less than SeedBite. Otherwise eating a fresh seedling would
	// give back its seed, and planting and eating in turn would be food from
	// nothing.
	SeedlingEnergy int64
	// Harvest is the most energy a person takes out of a plant in one action,
	// and HarvestShare the percentage of it that becomes food, rounded down. The
	// rest is lost. The harvest that leaves a plant with less than SeedBite brings
	// HarvestSeeds seeds. A plant that never had that much brings none, or
	// planting and harvesting in turn would be food from nothing.
	// Zero Harvest means nothing can be harvested. Otherwise it must be positive,
	// HarvestShare between 1 and 100, and FoodCarry, the most food a person can
	// hold, positive.
	Harvest, HarvestShare, HarvestSeeds, FoodCarry int64
	// ToolWood and ToolStone are what a tool costs, ToolUses how many gathers and
	// harvests it lasts, and ToolFactor how many times as much each of them takes
	// with one. Zero ToolUses means a world without tools. Otherwise it must be
	// positive, the costs non-negative and at most what a person can carry, and
	// ToolFactor at least 1.
	ToolWood, ToolStone, ToolUses, ToolFactor int64
}

func (r WorkRules) validate() error {
	if r.Gather < 0 {
		return fmt.Errorf("wood gathered must be non-negative: %d", r.Gather)
	}
	if r.Gather == 0 {
		return nil
	}
	if r.WallWood <= 0 {
		return fmt.Errorf("wall wood must be positive: %d", r.WallWood)
	}
	if r.Carry < r.WallWood {
		return fmt.Errorf("wood carried (%d) must be at least what a wall costs (%d)", r.Carry, r.WallWood)
	}
	if r.DoorWood < 0 {
		return fmt.Errorf("door wood must be non-negative: %d", r.DoorWood)
	}
	if r.Carry < r.DoorWood {
		return fmt.Errorf("wood carried (%d) must be at least what a door costs (%d)", r.Carry, r.DoorWood)
	}
	if r.StoneCarry < 0 {
		return fmt.Errorf("stone carried must be non-negative: %d", r.StoneCarry)
	}
	for _, kind := range []StructureKind{StructureBed, StructureHearth} {
		wood, stone := r.cost(kind)
		if wood < 0 || stone < 0 {
			return fmt.Errorf("what a %s costs must be non-negative: %d wood and %d stone", kind, wood, stone)
		}
		if r.Carry < wood || r.StoneCarry < stone {
			return fmt.Errorf("wood and stone carried (%d and %d) must be at least what a %s costs (%d and %d)", r.Carry, r.StoneCarry, kind, wood, stone)
		}
	}
	if r.ToolUses < 0 || r.ToolWood < 0 || r.ToolStone < 0 || r.ToolUses > 0 && (r.ToolFactor < 1 || r.ToolWood > r.Carry || r.ToolStone > r.StoneCarry) {
		return fmt.Errorf("a tool must have uses (%d), cost what a person can carry (%d wood, %d stone) and multiply work by at least 1 (%d)", r.ToolUses, r.ToolWood, r.ToolStone, r.ToolFactor)
	}
	if r.Harvest < 0 {
		return fmt.Errorf("what one harvest takes must be non-negative: %d", r.Harvest)
	}
	if r.Harvest > 0 && (r.HarvestShare < 1 || r.HarvestShare > 100 || r.FoodCarry <= 0) {
		return fmt.Errorf("a harvest must give between 1 and 100 percent (%d) and food carried must be positive (%d)", r.HarvestShare, r.FoodCarry)
	}
	if r.HarvestSeeds < 0 {
		return fmt.Errorf("seeds from a harvest must be non-negative: %d", r.HarvestSeeds)
	}
	if r.SeedCarry < 0 {
		return fmt.Errorf("seeds carried must be non-negative: %d", r.SeedCarry)
	}
	if r.SeedCarry == 0 {
		return nil
	}
	if r.SeedBite <= 0 {
		return fmt.Errorf("the bite that gives a seed must be positive: %d", r.SeedBite)
	}
	if r.SeedlingEnergy <= 0 || r.SeedlingEnergy >= r.SeedBite {
		return fmt.Errorf("a planted seedling's energy must be positive and less than the bite that gives a seed (%d): %d", r.SeedBite, r.SeedlingEnergy)
	}
	return nil
}

// WorkRejection explains why a gather or build was not applied.
type WorkRejection uint8

const (
	WorkAccepted WorkRejection = iota
	WorkRejectedDisabled
	WorkRejectedDuplicate
	WorkRejectedUnknownActor
	WorkRejectedDeadActor
	WorkRejectedNotPerson
	WorkRejectedUnknownTarget
	WorkRejectedOutOfReach
	WorkRejectedCorner
	WorkRejectedCarryingMax
	WorkRejectedOutOfBounds
	WorkRejectedOccupied
	WorkRejectedStructure
	WorkRejectedNotEnoughWood
	WorkRejectedUnknownKind
	WorkRejectedNoDoors
	WorkRejectedNoPlanting
	WorkRejectedNoSeeds
	WorkRejectedPlant
	WorkRejectedWater
	WorkRejectedStoneMax
	WorkRejectedNotEnoughStone
	WorkRejectedNoBeds
	WorkRejectedNoHearths
	WorkRejectedNoHarvest
	WorkRejectedFoodMax
	WorkRejectedStore
	WorkRejectedNotStore
	WorkRejectedNotEnoughFood
	WorkRejectedStoreLacks
	WorkRejectedNothing
	WorkRejectedNoTools
	WorkRejectedHasTool
)

// cost is what a structure of the given kind costs to build, in wood and
// stone. Both are zero when it cannot be built.
func (r WorkRules) cost(kind StructureKind) (wood, stone int64) {
	switch kind {
	case StructureWall:
		return r.WallWood, 0
	case StructureDoor:
		return r.DoorWood, 0
	case StructureBed:
		return r.BedWood, r.BedStone
	case StructureHearth:
		return r.HearthWood, r.HearthStone
	}
	return 0, 0
}

func (r WorkRejection) String() string {
	switch r {
	case WorkAccepted:
		return "accepted"
	case WorkRejectedDisabled:
		return "this world has no building"
	case WorkRejectedDuplicate:
		return "more than one gather, build or planting"
	case WorkRejectedUnknownActor:
		return "unknown actor"
	case WorkRejectedDeadActor:
		return "dead actor"
	case WorkRejectedNotPerson:
		return "only people gather, build and plant"
	case WorkRejectedUnknownTarget:
		return "no such structure"
	case WorkRejectedOutOfReach:
		return "not a neighboring cell"
	case WorkRejectedCorner:
		return "structures block the corner"
	case WorkRejectedCarryingMax:
		return "cannot carry more wood"
	case WorkRejectedStoneMax:
		return "cannot carry more stone"
	case WorkRejectedNotEnoughStone:
		return "not enough stone"
	case WorkRejectedNoBeds:
		return "this world has no beds"
	case WorkRejectedNoHearths:
		return "this world has no hearths"
	case WorkRejectedOutOfBounds:
		return "cell is out of bounds"
	case WorkRejectedOccupied:
		return "a creature is in the cell"
	case WorkRejectedStructure:
		return "the cell already holds a structure"
	case WorkRejectedNotEnoughWood:
		return "not enough wood"
	case WorkRejectedUnknownKind:
		return "that cannot be built"
	case WorkRejectedNoDoors:
		return "this world has no doors"
	case WorkRejectedNoPlanting:
		return "this world has no planting"
	case WorkRejectedNoSeeds:
		return "no seeds to plant"
	case WorkRejectedWater:
		return "that cell is under water"
	case WorkRejectedPlant:
		return "the cell already holds a plant"
	case WorkRejectedNoHarvest:
		return "nothing can be harvested in this world"
	case WorkRejectedFoodMax:
		return "cannot carry more food"
	case WorkRejectedStore:
		return "a store cannot be taken down"
	case WorkRejectedNotStore:
		return "that is not a store"
	case WorkRejectedNotEnoughFood:
		return "not enough food"
	case WorkRejectedStoreLacks:
		return "the store does not hold that much"
	case WorkRejectedNothing:
		return "nothing to put in or take out"
	case WorkRejectedNoTools:
		return "this world has no tools"
	case WorkRejectedHasTool:
		return "the tool in hand still works"
	default:
		return fmt.Sprintf("WorkRejection(%d)", uint8(r))
	}
}

// withTool is how much an action that takes amount by hand takes when actor does
// it. It wears their tool, if they have one.
func (r WorkRules) withTool(actor *Creature, amount int64) int64 {
	if actor.Tool == 0 || r.ToolUses == 0 {
		return amount
	}
	actor.Tool--
	if amount > math.MaxInt64/r.ToolFactor {
		return math.MaxInt64
	}
	return amount * r.ToolFactor
}

// workIntents are the gathers, builds and plantings that passed the input
// checks.
type workIntents struct {
	gather []GatherIntent
	build  []BuildIntent
	plant  []PlantIntent
	store  []StoreIntent
	tool   []MakeIntent
}

// WorkOutcome is the verdict on one actor's work.
type WorkOutcome struct {
	ActorID EntityID
	Result  WorkRejection
	// Gained is what a gather brought the actor: stone from an outcrop, or a bed or
	// hearth without wood, food from a plant, and wood from anything else.
	Gained int64
	// Lost is what left something built and was not carried off, because the
	// actor had no room for it.
	Lost int64
}

type WorkResult struct {
	// Outcomes holds one entry per actor, in the order they were resolved.
	Outcomes []WorkOutcome
}

// gainSeeds gives each living person a seed for an accepted bite of at least
// SeedBite from a plant, while they have room for one. It runs right after
// feeding, so a seed can be planted in the tick that brought it. Each person
// has at most one accepted bite, so the order does not matter. resolveWork
// validates the rules before the tick can commit.
func gainSeeds(state *WorldState, fed FeedingResult, rules WorkRules) {
	if rules.Gather == 0 || rules.SeedCarry == 0 {
		return
	}
	for _, o := range fed.Outcomes {
		if _, plant := state.Plants[o.Intent.TargetID]; !plant || !o.Accepted() || o.Intent.Amount < rules.SeedBite {
			continue
		}
		c := state.Creatures[o.Intent.ActorID]
		if c.Kind != KindPerson || !c.IsAlive() || c.Seeds >= rules.SeedCarry {
			continue
		}
		c.Seeds++
		c.Version++
		state.Creatures[c.ID] = c
	}
}

// resolveWork resolves gathers, builds and plantings one at a time, each against what
// the ones before it left, so a cell that a wall has just left can be built
// on at once. Each actor gets one action; more are all rejected.
//
// Work is what players contest with each other, so the order is not actor ID,
// which would favor the same one every time. Each actor draws one value per
// tick and the lowest goes first, with the actor ID breaking equal draws.
func resolveWork(config WorldConfig, state *WorldState, work workIntents, rules WorkRules) (WorkResult, error) {
	if err := rules.validate(); err != nil {
		return WorkResult{}, err
	}
	type action struct {
		actor  EntityID
		draw   uint32
		count  int
		gather *GatherIntent
		build  *BuildIntent
		plant  *PlantIntent
		store  *StoreIntent
		tool   *MakeIntent
	}
	byActor := make(map[EntityID]*action, len(work.gather)+len(work.build)+len(work.plant)+len(work.store)+len(work.tool))
	var actions []*action
	of := func(actor EntityID) *action {
		a := byActor[actor]
		if a == nil {
			rng := NewDecisionRandom(config.Seed, state.Tick, actor, DecisionKindWorkOrder, 0)
			a = &action{actor: actor, draw: rng.Uint32()}
			byActor[actor] = a
			actions = append(actions, a)
		}
		a.count++
		return a
	}
	for i := range work.gather {
		of(work.gather[i].ActorID).gather = &work.gather[i]
	}
	for i := range work.build {
		of(work.build[i].ActorID).build = &work.build[i]
	}
	for i := range work.plant {
		of(work.plant[i].ActorID).plant = &work.plant[i]
	}
	for i := range work.store {
		of(work.store[i].ActorID).store = &work.store[i]
	}
	for i := range work.tool {
		of(work.tool[i].ActorID).tool = &work.tool[i]
	}
	if len(actions) == 0 {
		return WorkResult{}, nil
	}
	slices.SortFunc(actions, func(a, b *action) int {
		return cmp.Or(cmp.Compare(a.draw, b.draw), cmp.Compare(a.actor, b.actor))
	})

	structures := newStructureCells(config, state)
	if structures.kinds == nil {
		structures.kinds = map[Position]StructureKind{}
	}
	occupancy, err := livingOccupancy(state)
	if err != nil {
		return WorkResult{}, err
	}
	plants := make(map[Position][]EntityID)
	if len(work.build)+len(work.plant) > 0 {
		for _, id := range state.PlantIDs {
			if p := state.Plants[id]; p.IsAlive() {
				plants[p.Position] = append(plants[p.Position], id)
			}
		}
	}

	var result WorkResult
	for _, a := range actions {
		o := WorkOutcome{ActorID: a.actor}
		actor, exists := state.Creatures[a.actor]
		switch {
		case rules.Gather == 0:
			o.Result = WorkRejectedDisabled
		case a.count > 1:
			o.Result = WorkRejectedDuplicate
		case !exists:
			o.Result = WorkRejectedUnknownActor
		case !actor.IsAlive():
			o.Result = WorkRejectedDeadActor
		case actor.Kind != KindPerson:
			o.Result = WorkRejectedNotPerson

		case a.tool != nil:
			switch {
			case rules.ToolUses == 0:
				o.Result = WorkRejectedNoTools
			case actor.Tool > 0:
				o.Result = WorkRejectedHasTool
			case actor.Wood < rules.ToolWood:
				o.Result = WorkRejectedNotEnoughWood
			case actor.Stone < rules.ToolStone:
				o.Result = WorkRejectedNotEnoughStone
			default:
				actor.Wood -= rules.ToolWood
				actor.Stone -= rules.ToolStone
				actor.Tool = rules.ToolUses
				actor.Version++
				state.Creatures[actor.ID] = actor
			}

		case a.store != nil:
			store := state.Structures[a.store.StoreID]
			if o.Result = validateStore(store, structures, actor, *a.store, rules); o.Result != WorkAccepted {
				break
			}
			for _, m := range storeMoves(&actor, &store, *a.store, rules) {
				if m.amount > 0 && *m.held > math.MaxInt64-m.amount {
					return WorkResult{}, fmt.Errorf("store %d would overflow", store.ID)
				}
				*m.held += m.amount
				*m.carried -= m.amount
			}
			actor.Version++
			store.Version++
			state.Creatures[actor.ID], state.Structures[store.ID] = actor, store

		case a.gather != nil && state.Plants[a.gather.TargetID].ID != 0:
			plant := state.Plants[a.gather.TargetID]
			if o.Result = validateHarvest(structures, actor, plant, rules); o.Result != WorkAccepted {
				break
			}
			taken, err := plant.Consume(rules.withTool(&actor, rules.Harvest))
			if err != nil {
				return WorkResult{}, fmt.Errorf("harvest plant %d: %w", plant.ID, err)
			}
			state.Plants[plant.ID] = plant
			if !plant.IsAlive() { // the cell is free for a seed at once
				plants[plant.Position] = slices.DeleteFunc(plants[plant.Position], func(id EntityID) bool { return id == plant.ID })
			}
			if plant.Energy < rules.SeedBite && plant.Energy+taken >= rules.SeedBite {
				actor.Seeds += max(0, min(rules.HarvestSeeds, rules.SeedCarry-actor.Seeds))
			}
			food := taken/100*rules.HarvestShare + taken%100*rules.HarvestShare/100
			o.Gained = min(food, rules.FoodCarry-actor.Food)
			o.Lost = food - o.Gained
			actor.Food += o.Gained
			actor.Version++
			state.Creatures[actor.ID] = actor

		case a.gather != nil:
			target := state.Structures[a.gather.TargetID]
			if o.Result = validateGather(state, structures, actor, *a.gather, rules); o.Result != WorkAccepted {
				break
			}
			holds, carried, carry := &target.Wood, &actor.Wood, rules.Carry
			if target.Wood == 0 { // an outcrop, or a bed or hearth whose wood is gone
				holds, carried, carry = &target.Stone, &actor.Stone, rules.StoneCarry
			}
			had := actor.Tool
			taken := min(rules.withTool(&actor, rules.Gather), *holds)
			kept := min(taken, max(carry-*carried, 0))
			if target.Kind == StructureTree || target.Kind == StructureOutcrop {
				taken = kept
			}
			o.Gained, o.Lost = kept, taken-kept
			if kept > 0 || actor.Tool != had {
				*carried += kept
				actor.Version++
				state.Creatures[actor.ID] = actor
			}
			*holds -= taken
			target.Version++
			state.Structures[target.ID] = target
			if target.Wood == 0 && target.Stone == 0 {
				delete(state.Structures, target.ID)
				state.StructureIDs = slices.DeleteFunc(state.StructureIDs, func(id EntityID) bool { return id == target.ID })
				delete(structures.kinds, target.Position)
			}

		case a.plant != nil:
			to := a.plant.To
			if o.Result = validatePlanting(config, structures, occupancy, plants, actor, to, rules); o.Result != WorkAccepted {
				break
			}
			if err := checkIDAllocation(state, 1); err != nil {
				return WorkResult{}, fmt.Errorf("plant: %w", err)
			}
			id := state.NextEntity
			state.NextEntity++
			if state.Plants == nil {
				state.Plants = make(map[EntityID]Plant)
			}
			state.Plants[id] = Plant{ID: id, Position: to, Energy: rules.SeedlingEnergy, Health: 1}
			state.PlantIDs = append(state.PlantIDs, id)
			plants[to] = append(plants[to], id)
			actor.Seeds--
			actor.Version++
			state.Creatures[actor.ID] = actor

		default:
			to, kind := a.build.To, a.build.built()
			if o.Result = validateBuild(config, structures, occupancy, actor, *a.build, rules); o.Result != WorkAccepted {
				break
			}
			if err := checkIDAllocation(state, 1); err != nil {
				return WorkResult{}, fmt.Errorf("%s: %w", kind, err)
			}
			wood, stone := rules.cost(kind)
			id := state.NextEntity
			state.NextEntity++
			if state.Structures == nil {
				state.Structures = make(map[EntityID]Structure)
			}
			state.Structures[id] = Structure{ID: id, Kind: kind, Position: to, Wood: wood, Stone: stone}
			state.StructureIDs = append(state.StructureIDs, id)
			structures.kinds[to] = kind
			actor.Wood -= wood
			actor.Stone -= stone
			actor.Version++
			state.Creatures[actor.ID] = actor
			// What grew there is destroyed, and removed with the dead.
			for _, plantID := range plants[to] {
				p := state.Plants[plantID]
				p.Kill()
				state.Plants[plantID] = p
			}
			delete(plants, to)
		}
		result.Outcomes = append(result.Outcomes, o)
	}
	return result, nil
}

func validateGather(state *WorldState, structures structureCells, actor Creature, intent GatherIntent, rules WorkRules) WorkRejection {
	target, exists := state.Structures[intent.TargetID]
	switch {
	case !exists:
		return WorkRejectedUnknownTarget
	case target.Kind == StructureStore:
		return WorkRejectedStore
	case !withinReach(actor.Position, target.Position):
		return WorkRejectedOutOfReach
	case structures.cornerBlocked(actor.Kind, actor.Position, target.Position):
		return WorkRejectedCorner
	case target.Kind == StructureTree && actor.Wood >= rules.Carry:
		// Walls still come down with full hands, or a person carrying all
		// they can could be walled in for good.
		return WorkRejectedCarryingMax
	case target.Kind == StructureOutcrop && actor.Stone >= rules.StoneCarry:
		return WorkRejectedStoneMax
	}
	return WorkAccepted
}

func validateHarvest(structures structureCells, actor Creature, plant Plant, rules WorkRules) WorkRejection {
	switch {
	case rules.Harvest == 0:
		return WorkRejectedNoHarvest
	case !plant.IsAlive():
		return WorkRejectedUnknownTarget
	case !withinReach(actor.Position, plant.Position):
		return WorkRejectedOutOfReach
	case structures.cornerBlocked(actor.Kind, actor.Position, plant.Position):
		return WorkRejectedCorner
	case actor.Food >= rules.FoodCarry:
		return WorkRejectedFoodMax
	}
	return WorkAccepted
}

// storeMove is one kind of thing going from a person to a store, or with a
// negative amount the other way.
type storeMove struct {
	amount        int64
	carried, held *int64
	carry         int64 // the most a person holds
	full, short   WorkRejection
}

func storeMoves(actor *Creature, store *Structure, intent StoreIntent, rules WorkRules) []storeMove {
	return []storeMove{
		{intent.Food, &actor.Food, &store.Food, rules.FoodCarry, WorkRejectedFoodMax, WorkRejectedNotEnoughFood},
		{intent.Wood, &actor.Wood, &store.Wood, rules.Carry, WorkRejectedCarryingMax, WorkRejectedNotEnoughWood},
		{intent.Stone, &actor.Stone, &store.Stone, rules.StoneCarry, WorkRejectedStoneMax, WorkRejectedNotEnoughStone},
	}
}

func validateStore(store Structure, structures structureCells, actor Creature, intent StoreIntent, rules WorkRules) WorkRejection {
	switch {
	case store.ID == 0:
		return WorkRejectedUnknownTarget
	case store.Kind != StructureStore:
		return WorkRejectedNotStore
	case !withinReach(actor.Position, store.Position):
		return WorkRejectedOutOfReach
	case structures.cornerBlocked(actor.Kind, actor.Position, store.Position):
		return WorkRejectedCorner
	case intent.Food == 0 && intent.Wood == 0 && intent.Stone == 0:
		return WorkRejectedNothing
	}
	for _, m := range storeMoves(&actor, &store, intent, rules) {
		switch {
		case m.amount > 0 && *m.carried < m.amount:
			return m.short
		case m.amount < 0 && m.amount < -*m.held:
			return WorkRejectedStoreLacks
		case m.amount < 0 && m.amount < *m.carried-m.carry:
			return m.full
		}
	}
	return WorkAccepted
}

// validatePlanting checks a planting. plants holds the living plants of every
// cell without a structure; a cell that was just built on is caught by the
// structure check. Fertility does not matter: the map limits where plants
// spread by themselves, not where people put them.
func validatePlanting(
	config WorldConfig,
	structures structureCells,
	occupancy map[Position]EntityID,
	plants map[Position][]EntityID,
	actor Creature,
	to Position,
	rules WorkRules,
) WorkRejection {
	_, occupied := occupancy[to]
	switch {
	case rules.SeedCarry == 0:
		return WorkRejectedNoPlanting
	case !to.InBounds(config.Width, config.Height):
		return WorkRejectedOutOfBounds
	case !withinReach(actor.Position, to):
		return WorkRejectedOutOfReach
	case structures.water.at(to):
		return WorkRejectedWater
	case structures.filled(to):
		return WorkRejectedStructure
	case occupied: // the actor's own cell included
		return WorkRejectedOccupied
	case structures.cornerBlocked(actor.Kind, actor.Position, to):
		return WorkRejectedCorner
	case len(plants[to]) > 0:
		return WorkRejectedPlant
	case actor.Seeds == 0:
		return WorkRejectedNoSeeds
	}
	return WorkAccepted
}

func validateBuild(
	config WorldConfig,
	structures structureCells,
	occupancy map[Position]EntityID,
	actor Creature,
	intent BuildIntent,
	rules WorkRules,
) WorkRejection {
	to, kind := intent.To, intent.built()
	wood, stone := rules.cost(kind)
	_, occupied := occupancy[to]
	switch {
	case kind == 0:
		return WorkRejectedUnknownKind
	case wood == 0 && stone == 0:
		switch kind {
		case StructureBed:
			return WorkRejectedNoBeds
		case StructureHearth:
			return WorkRejectedNoHearths
		}
		return WorkRejectedNoDoors
	case !to.InBounds(config.Width, config.Height):
		return WorkRejectedOutOfBounds
	case !withinReach(actor.Position, to):
		return WorkRejectedOutOfReach
	case structures.water.at(to):
		return WorkRejectedWater
	case structures.filled(to):
		return WorkRejectedStructure
	case occupied: // the actor's own cell included
		return WorkRejectedOccupied
	case structures.cornerBlocked(actor.Kind, actor.Position, to):
		return WorkRejectedCorner
	case actor.Wood < wood:
		return WorkRejectedNotEnoughWood
	case actor.Stone < stone:
		return WorkRejectedNotEnoughStone
	}
	return WorkAccepted
}
