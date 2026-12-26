package game

import (
	"bytes"
	"slices"
	"strconv"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Interest management: each player is sent only the window around their
// creature, and after the first event of a stream only what changed in it.
//
// Once per tick the server builds a tickView, an immutable index of the
// committed state with every entity's JSON already encoded. Each stream's
// goroutine then cuts its window from the view and diffs it against what
// that stream last sent. The work happens outside the tick and in parallel
// across streams, and a stream that skipped ticks (see subscriber.send)
// still diffs correctly, because it diffs against what it actually sent,
// not against the previous tick. A reconnect is a new stream and starts
// with a full window.

// Level of detail: exact values only where a player needs them. A player
// gets their own creature's energy and what it carries, and the energy of plants within
// NearRadius of it (what they could eat this tick or after one move). Every
// other plant is sent as a growth stage and every other creature with a
// weak flag instead of its energy. Plants grow every tick and predators
// burn energy every tick, so exact values everywhere would change nearly
// every entity every tick and leave change events no smaller than full
// windows.
//
// Coarse fields on the wire:
//
//	plant    "stage": 0, 1 or 2 (the sprite sizes; see playRules.Stages)
//	creature "weak": true below playRules.Weak energy, omitted otherwise
//
// Two things about creatures are sent at both levels, since a player must be
// able to see them: the "health" of a person who is hurt, and "hunting": true on a
// predator hungry enough to hunt.
//
// Structures are always sent whole: they change only when someone takes wood
// or stone from them.
const NearRadius = 2

// DefaultViewRadius is the window's reach in cells from the player's
// creature: 7 gives a 15x15 window.
const DefaultViewRadius = 7

// playRules are the parts of the world's rules a client needs, to offer only
// actions that can succeed and to draw entities. They are served at
// /game/rules, so clients hold no copy of their own.
type playRules struct {
	Bite     int64 `json:"bite"`     // the most energy one feeding may take from a plant
	Upkeep   int64 `json:"upkeep"`   // a person's energy per tick
	StepCost int64 `json:"stepCost"` // energy per cell walked, on top of upkeep
	Full     int64 `json:"full"`     // a person at this energy cannot eat
	Health   int32 `json:"health"`   // a person's unhurt health: the bites that kill one
	HealAt   int64 `json:"healAt"`   // the energy from which wounds heal; 0 when they do not
	Sense    int32 `json:"sense"`    // how far a hunting predator sees, in cells
	Strike   int32 `json:"strike"`   // how far a person reaches prey, in cells
	Carry    int64 `json:"carry"`    // the most wood a person holds
	WallWood int64 `json:"wallWood"` // what a wall costs and holds; 0 when there is no building
	DoorWood int64 `json:"doorWood"` // what a door costs and holds; 0 when there are no doors
	TreeWood int64 `json:"treeWood"` // what a new tree holds
	// StoneCarry is the most stone a person holds, 0 when there is none to
	// take, and OutcropStone what a new outcrop holds.
	StoneCarry   int64 `json:"stoneCarry"`
	OutcropStone int64 `json:"outcropStone"`
	// BedWood and BedStone are what a bed costs, both 0 when there are none.
	BedWood  int64 `json:"bedWood"`
	BedStone int64 `json:"bedStone"`
	// HearthWood and HearthStone are the same for a hearth. RawShare is the
	// percentage of a bite of a plant that feeds a person, rounded down, and
	// CookedShare the same next to a hearth.
	HearthWood  int64 `json:"hearthWood"`
	HearthStone int64 `json:"hearthStone"`
	RawShare    int64 `json:"rawShare"`
	CookedShare int64 `json:"cookedShare"`
	PlantGrowth int64 `json:"plantGrowth"` // the energy a plant gains in a tick
	// SeedCarry is the most seeds a person holds, 0 when there is no planting.
	SeedCarry int64 `json:"seedCarry"`
	// FoodCarry is the most food a person holds, 0 when nothing can be
	// harvested, and HarvestShare the percentage of a plant that becomes food.
	FoodCarry    int64 `json:"foodCarry"`
	HarvestShare int64 `json:"harvestShare"`
	// ToolWood and ToolStone are what a tool costs, ToolUses how many gathers or
	// harvests it lasts, 0 without tools, and ToolFactor how much faster they are
	// with one.
	ToolWood   int64 `json:"toolWood"`
	ToolStone  int64 `json:"toolStone"`
	ToolUses   int64 `json:"toolUses"`
	ToolFactor int64 `json:"toolFactor"`
	// Night is when predators sense you from farther away, and hunt you even
	// when they are fed. Its zero value is a world without nights.
	Night sim.NightRules `json:"night"`
	// Weak is the energy below which a creature is drawn weak. Plants are
	// drawn at stage 0 below Stages[0] energy and 1 below Stages[1].
	Weak   int64    `json:"weak"`
	Stages [2]int64 `json:"stages"`

	// sated is the energy at which a predator stops hunting; 0 means never.
	sated int64
}

func newPlayRules(rules sim.Rules, behavior sim.BehaviorRules) playRules {
	// A plant is full grown shortly before it can seed. Worlds without
	// seeding use the engine's default threshold.
	grown := rules.Environment.SeedThreshold
	if grown == 0 {
		grown = sim.DefaultRules().Environment.SeedThreshold
	}
	// Where people never fill up, what they start with stands in for full.
	full := rules.People.Full
	if full == 0 {
		full = rules.People.Energy
	}
	healAt := rules.People.HealAt
	if rules.People.HealEvery == 0 {
		healAt = 0
	}
	work := rules.Work
	if work.Gather == 0 {
		work = sim.WorkRules{}
	}
	foodCarry := work.FoodCarry
	if work.Harvest == 0 {
		foodCarry = 0
	}
	share := func(percent int64) int64 { // 0 is the engine's way to say all
		if percent == 0 {
			return 100
		}
		return percent
	}
	return playRules{
		Strike:       max(1, rules.Feeding.PersonStrike),
		Carry:        work.Carry,
		WallWood:     work.WallWood,
		DoorWood:     work.DoorWood,
		BedWood:      work.BedWood,
		BedStone:     work.BedStone,
		HearthWood:   work.HearthWood,
		HearthStone:  work.HearthStone,
		RawShare:     share(rules.Feeding.RawShare),
		CookedShare:  share(rules.Feeding.CookedShare),
		PlantGrowth:  rules.Environment.PlantGrowth,
		SeedCarry:    work.SeedCarry,
		FoodCarry:    foodCarry,
		HarvestShare: work.HarvestShare,
		ToolWood:     work.ToolWood,
		ToolStone:    work.ToolStone,
		ToolUses:     work.ToolUses,
		ToolFactor:   work.ToolFactor,
		TreeWood:     rules.Trees.Wood,
		StoneCarry:   work.StoneCarry,
		OutcropStone: rules.Outcrops.Stone,
		Health:       rules.People.Health,
		HealAt:       healAt,
		Sense:        behavior.SenseRadius,
		Night:        behavior.Night,
		sated:        behavior.PredatorSatedAt,
		Bite:         rules.People.Bite,
		Upkeep:       rules.Metabolism.Person,
		StepCost:     rules.Movement.EnergyCost,
		Full:         full,
		Weak:         rules.Reproduction.Herbivore.OffspringEnergy,
		Stages:       [2]int64{grown / 2, grown * 17 / 20},
	}
}

// namedZone is a village on the map.
type namedZone struct {
	Name string `json:"name"`
	zoneJSON
	// Floors are the cells inside its houses and storehouse, and Store is where
	// the store stands.
	Floors []sim.Position `json:"floors"`
	Store  sim.Position   `json:"store"`
}

// terrainJSON is the part of the world that never changes, served once at
// /game/terrain rather than in every event.
type terrainJSON struct {
	Width  int32 `json:"width"`
	Height int32 `json:"height"`
	// Water has a bit for every cell, in row-major order and the lowest bit of
	// each byte first, set where the cell is under water. It is base64 in
	// JSON, and left out of a world without water.
	Water []byte `json:"water,omitempty"`
	// Rock is the same for rocky ground, where nothing grows by itself and
	// outcrops stand.
	Rock []byte `json:"rock,omitempty"`
	// Villages is where the villages are. Inside them nobody builds, and nobody
	// takes apart what stands there, except trees and outcrops.
	Villages []namedZone `json:"villages,omitempty"`
}

func newTerrain(config sim.WorldConfig, ground sim.FertilityRules) (terrainJSON, error) {
	wet, err := sim.Water(config)
	if err != nil {
		return terrainJSON{}, err
	}
	rocky, err := sim.Rock(config, ground.Rock)
	if err != nil {
		return terrainJSON{}, err
	}
	return terrainJSON{Width: config.Width, Height: config.Height, Water: bitset(wet), Rock: bitset(rocky)}, nil
}

// bitset packs cells as terrainJSON describes, and is nil for none.
func bitset(cells []bool) []byte {
	if cells == nil {
		return nil
	}
	b := make([]byte, (len(cells)+7)/8)
	for i, set := range cells {
		if set {
			b[i/8] |= 1 << (i % 8)
		}
	}
	return b
}

func (r playRules) plantStage(energy int64) int64 {
	switch {
	case energy < r.Stages[0]:
		return 0
	case energy < r.Stages[1]:
		return 1
	}
	return 2
}

// tickView is one committed tick, prepared for every stream to cut its
// window from. It is never modified after newTickView returns.
type tickView struct {
	tick          sim.Tick
	hash          string
	width, height int32
	water         func(sim.Position) bool // whether a cell is under water

	// Entities sorted by cell: those in cell c are byCell[cellStart[c]:cellStart[c+1]].
	cellStart []int32
	byCell    []viewEntity
	// solid is which cells keep people out, and crowded which hold a creature.
	solid, crowded []bool
	// controlled holds the position of every creature a player controls,
	// which is where that player's window is centered.
	controlled map[sim.EntityID]sim.Position
}

// viewKind is the list of a tick event an entity belongs to.
type viewKind uint8

const (
	viewCreature viewKind = iota
	viewPlant
	viewStructure
)

type viewEntity struct {
	id     sim.EntityID
	kind   viewKind
	pos    sim.Position
	exact  []byte // with energy
	coarse []byte // with a plant's stage or a creature's weak flag
}

func cellOf(p sim.Position, width int32) int { return int(p.Y)*int(width) + int(p.X) }

func newTickView(rules playRules, config sim.WorldConfig, state sim.WorldState, hash sim.StateHash) *tickView {
	v := &tickView{
		tick:       state.Tick,
		hash:       hash.String(),
		width:      config.Width,
		height:     config.Height,
		water:      sim.WaterAt(config),
		controlled: map[sim.EntityID]sim.Position{},
	}
	cells := int(config.Width) * int(config.Height)
	counts := make([]int32, cells+1)
	v.solid, v.crowded = make([]bool, cells), make([]bool, cells)
	for c := range v.solid {
		v.solid[c] = v.water(sim.Position{X: int32(c % int(config.Width)), Y: int32(c / int(config.Width))})
	}
	type placed struct {
		cell int
		e    viewEntity
	}
	all := make([]placed, 0, len(state.CreatureIDs)+len(state.PlantIDs)+len(state.StructureIDs))
	for _, id := range state.CreatureIDs {
		c := state.Creatures[id]
		if !c.IsAlive() {
			continue
		}
		all = append(all, placed{cellOf(c.Position, config.Width), viewEntity{id: id, pos: c.Position, exact: rules.appendCreature(nil, c, true), coarse: rules.appendCreature(nil, c, false)}})
		v.crowded[cellOf(c.Position, config.Width)] = true
		if c.Controller != sim.NoPlayer {
			v.controlled[id] = c.Position
		}
	}
	for _, id := range state.PlantIDs {
		p := state.Plants[id]
		all = append(all, placed{cellOf(p.Position, config.Width), viewEntity{id: id, kind: viewPlant, pos: p.Position, exact: rules.appendPlant(nil, p, true), coarse: rules.appendPlant(nil, p, false)}})
	}
	for _, id := range state.StructureIDs {
		st := state.Structures[id]
		if st.Kind != sim.StructureDoor && st.Kind != sim.StructureBed {
			v.solid[cellOf(st.Position, config.Width)] = true
		}
		frag := appendStructure(nil, st)
		all = append(all, placed{cellOf(st.Position, config.Width), viewEntity{id: id, kind: viewStructure, pos: st.Position, exact: frag, coarse: frag}})
	}
	// Counting sort by cell, stable so each cell keeps creatures before
	// plants in ID order.
	for _, p := range all {
		counts[p.cell+1]++
	}
	for c := 1; c <= cells; c++ {
		counts[c] += counts[c-1]
	}
	v.cellStart = slices.Clone(counts)
	v.byCell = make([]viewEntity, len(all))
	for _, p := range all {
		v.byCell[counts[p.cell]] = p.e
		counts[p.cell]++
	}
	return v
}

func near(a, b sim.Position, within int32) bool {
	return max(a.X-b.X, b.X-a.X, a.Y-b.Y, b.Y-a.Y) <= within
}

func (r playRules) appendCreature(b []byte, c sim.Creature, exact bool) []byte {
	b = append(b, `{"id":`...)
	b = strconv.AppendUint(b, uint64(c.ID), 10)
	b = append(b, `,"kind":`...)
	b = strconv.AppendUint(b, uint64(c.Kind), 10)
	b = append(b, `,"x":`...)
	b = strconv.AppendInt(b, int64(c.Position.X), 10)
	b = append(b, `,"y":`...)
	b = strconv.AppendInt(b, int64(c.Position.Y), 10)
	if exact {
		b = append(b, `,"energy":`...)
		b = strconv.AppendInt(b, c.Energy, 10)
		if c.Wood > 0 {
			b = append(b, `,"wood":`...)
			b = strconv.AppendInt(b, c.Wood, 10)
		}
		if c.Stone > 0 {
			b = append(b, `,"stone":`...)
			b = strconv.AppendInt(b, c.Stone, 10)
		}
		if c.Seeds > 0 {
			b = append(b, `,"seeds":`...)
			b = strconv.AppendInt(b, c.Seeds, 10)
		}
		if c.Tool > 0 {
			b = append(b, `,"tool":`...)
			b = strconv.AppendInt(b, c.Tool, 10)
		}
		if c.Food > 0 {
			b = append(b, `,"food":`...)
			b = strconv.AppendInt(b, c.Food, 10)
		}
	} else if c.Energy < r.Weak {
		b = append(b, `,"weak":true`...)
	}
	switch c.Kind {
	case sim.KindPerson:
		if c.Health != r.Health {
			b = append(b, `,"health":`...)
			b = strconv.AppendInt(b, int64(c.Health), 10)
		}
	case sim.KindPredator:
		if r.sated == 0 || c.Energy < r.sated {
			b = append(b, `,"hunting":true`...)
		}
	}
	if c.Controller != sim.NoPlayer {
		b = append(b, `,"controller":`...)
		b = strconv.AppendUint(b, uint64(c.Controller), 10)
	}
	return append(b, '}')
}

func (r playRules) appendPlant(b []byte, p sim.Plant, exact bool) []byte {
	b = append(b, `{"id":`...)
	b = strconv.AppendUint(b, uint64(p.ID), 10)
	b = append(b, `,"x":`...)
	b = strconv.AppendInt(b, int64(p.Position.X), 10)
	b = append(b, `,"y":`...)
	b = strconv.AppendInt(b, int64(p.Position.Y), 10)
	if exact {
		b = append(b, `,"energy":`...)
		b = strconv.AppendInt(b, p.Energy, 10)
	} else {
		b = append(b, `,"stage":`...)
		b = strconv.AppendInt(b, r.plantStage(p.Energy), 10)
	}
	return append(b, '}')
}

func appendStructure(b []byte, st sim.Structure) []byte {
	b = append(b, `{"id":`...)
	b = strconv.AppendUint(b, uint64(st.ID), 10)
	b = append(b, `,"kind":`...)
	b = strconv.AppendUint(b, uint64(st.Kind), 10)
	b = append(b, `,"x":`...)
	b = strconv.AppendInt(b, int64(st.Position.X), 10)
	b = append(b, `,"y":`...)
	b = strconv.AppendInt(b, int64(st.Position.Y), 10)
	if st.Wood > 0 {
		b = append(b, `,"wood":`...)
		b = strconv.AppendInt(b, st.Wood, 10)
	}
	if st.Stone > 0 {
		b = append(b, `,"stone":`...)
		b = strconv.AppendInt(b, st.Stone, 10)
	}
	if st.Food > 0 {
		b = append(b, `,"food":`...)
		b = strconv.AppendInt(b, st.Food, 10)
	}
	return append(b, '}')
}

// viewer is one stream's interest state. It belongs to that stream's
// goroutine.
type viewer struct {
	radius int32 // negative: the whole world
	full   bool  // send the whole window every tick, not changes
	sent   map[sim.EntityID]sentEntity
	center sim.Position
	placed bool // center has been set
	first  bool // the next event is the stream's first
}

type sentEntity struct {
	json []byte
	tick sim.Tick // the last tick it was in the window
}

func newViewer(radius int, full bool) *viewer {
	return &viewer{radius: int32(radius), full: full, sent: map[sim.EntityID]sentEntity{}, first: true}
}

// event encodes the tick event for this stream: the window around creature
// (or where the window last was, if the player has no creature now), as a
// full window on the stream's first event and as changes after that.
//
// The event's fields: tick, hash, the world's width and height, view (the
// window's cells, which may reach past the world's edges), full, then
// creatures, plants and structures (on a full event, everything in the window;
// on a change event, entities that entered the window or changed) and removed
// (IDs that left the window, died, were eaten or were used up). A change event
// leaves out structures when there are none to send, which is most ticks.
func (v *viewer) event(tv *tickView, creature sim.EntityID) []byte {
	pos, hasCreature := tv.controlled[creature]
	if hasCreature {
		v.center, v.placed = pos, true
	} else if !v.placed {
		v.center, v.placed = sim.Position{X: tv.width / 2, Y: tv.height / 2}, true
	}
	x0, y0, x1, y1 := int32(0), int32(0), tv.width-1, tv.height-1
	if v.radius >= 0 {
		x0, y0 = v.center.X-v.radius, v.center.Y-v.radius
		x1, y1 = v.center.X+v.radius, v.center.Y+v.radius
	}
	full := v.full || v.first
	v.first = false

	b := make([]byte, 0, 512)
	b = append(b, "event: tick\ndata: "...)
	b = append(b, `{"tick":`...)
	b = strconv.AppendUint(b, uint64(tv.tick), 10)
	b = append(b, `,"hash":"`...)
	b = append(b, tv.hash...)
	b = append(b, `","width":`...)
	b = strconv.AppendInt(b, int64(tv.width), 10)
	b = append(b, `,"height":`...)
	b = strconv.AppendInt(b, int64(tv.height), 10)
	b = append(b, `,"view":{"x0":`...)
	b = strconv.AppendInt(b, int64(x0), 10)
	b = append(b, `,"y0":`...)
	b = strconv.AppendInt(b, int64(y0), 10)
	b = append(b, `,"x1":`...)
	b = strconv.AppendInt(b, int64(x1), 10)
	b = append(b, `,"y1":`...)
	b = strconv.AppendInt(b, int64(y1), 10)
	b = append(b, `},"full":`...)
	b = strconv.AppendBool(b, full)

	// Plants and structures are collected while creatures are written, then
	// written after.
	var plants, structures [][]byte
	b = append(b, `,"creatures":[`...)
	n := 0
	for y := max(y0, 0); y <= min(y1, tv.height-1); y++ {
		row := int(y) * int(tv.width)
		lo, hi := tv.cellStart[row+int(max(x0, 0))], tv.cellStart[row+int(min(x1, tv.width-1))+1]
		for _, e := range tv.byCell[lo:hi] {
			frag := e.coarse
			if hasCreature && (e.id == creature || e.kind == viewPlant && near(e.pos, pos, NearRadius)) {
				frag = e.exact
			}
			prev, known := v.sent[e.id]
			v.sent[e.id] = sentEntity{json: frag, tick: tv.tick}
			if !full && known && string(prev.json) == string(frag) {
				continue
			}
			switch e.kind {
			case viewPlant:
				plants = append(plants, frag)
				continue
			case viewStructure:
				structures = append(structures, frag)
				continue
			}
			if n > 0 {
				b = append(b, ',')
			}
			b = append(b, frag...)
			n++
		}
	}
	b = append(b, `],"plants":[`...)
	b = append(b, bytes.Join(plants, []byte{','})...)
	b = append(b, ']')
	if full || len(structures) > 0 {
		b = append(b, `,"structures":[`...)
		b = append(b, bytes.Join(structures, []byte{','})...)
		b = append(b, ']')
	}

	// Whatever was sent before and is not in the window now has left it.
	var removed []sim.EntityID
	for id, s := range v.sent {
		if s.tick != tv.tick {
			removed = append(removed, id)
			delete(v.sent, id)
		}
	}
	if !full && len(removed) > 0 {
		slices.Sort(removed)
		b = append(b, `,"removed":[`...)
		for i, id := range removed {
			if i > 0 {
				b = append(b, ',')
			}
			b = strconv.AppendUint(b, uint64(id), 10)
		}
		b = append(b, ']')
	}
	return append(b, "}\n\n"...)
}
