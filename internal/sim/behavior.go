package sim

import (
	"fmt"
	"math"
	"slices"
)

// BehaviorRules configures the herbivore and predator intent generator.
type BehaviorRules struct {
	// SenseRadius is the Chebyshev distance at which a creature sees food,
	// prey and predators. It must be between 1 and MaxSenseRadius.
	SenseRadius int32
	// FleeRadius is the distance at which a herbivore notices a predator and
	// flees instead of foraging. It must be between 1 and SenseRadius. At 1,
	// herbivores cannot see a predator that is two cells away, which can step
	// in and eat in the same tick.
	FleeRadius int32
	// HerbivoreBite is the most energy a herbivore requests from a plant in
	// one feeding. It must be positive.
	HerbivoreBite int64
	// HerbivoreReproduceAt and PredatorReproduceAt are the energy levels at
	// which each kind tries to reproduce. Both must be positive. They should
	// exceed the kind's BirthRules.EnergyCost, or every attempt is rejected.
	HerbivoreReproduceAt int64
	PredatorReproduceAt  int64
	// PredatorSatedAt, when positive, is the energy at which a predator stops
	// hunting: it reproduces if it can and otherwise rests in place. This
	// caps how fast predators convert prey into energy. Zero disables it.
	PredatorSatedAt int64
	// HerbivoreSpacing, when positive, makes herbivores spread out: one with
	// at least this many living creatures in its eight neighboring cells
	// steps to its least crowded free neighbor instead of grazing in place.
	// It must be at most 8. Zero disables it.
	HerbivoreSpacing int32
	// HerbivoreSatedAt, when positive, is the energy at which a herbivore is
	// full and stops eating. One bite may carry it past this. Zero lets
	// herbivores eat without end.
	HerbivoreSatedAt int64
	// HerbivoreAlarmRadius, when positive, makes alarm spread: a herbivore
	// also flees when another one within this distance has a predator within
	// FleeRadius. Zero disables it.
	HerbivoreAlarmRadius int32
	// PersonFleeRadius, when positive, is the distance at which a herbivore
	// flees a person, as FleeRadius is for predators. People do not raise the
	// alarm. It must be at most SenseRadius. Zero means herbivores ignore
	// people.
	PersonFleeRadius int32
	// HerbivoreEscapeSteps, when positive, lets a fleeing herbivore that no
	// single step takes farther from danger look for a way around it, up to
	// this many steps long, and graze if there is none. It must be at most
	// MaxEscapeSteps. Zero makes such a herbivore stand still.
	HerbivoreEscapeSteps int32
	// Stroll makes predators that are not hungry walk about. The zero value
	// makes them rest in place.
	Stroll StrollRules
	// Night makes predators more dangerous for part of every day. The zero
	// value turns it off.
	Night NightRules
}

// StrollRules are what a predator at or above PredatorSatedAt does when it
// neither reproduces nor hunts. Its time is divided into bouts, and one draw
// per bout decides whether it walks or rests. Walking, it keeps near a herd it
// senses, just out of the herd's sight, or else keeps to one heading. Resting,
// it lies down beside a tree if it senses one. It never walks up to a herbivore
// or a person: no step brings it within FleeRadius of one and nearer to the
// nearest. At night (see NightRules) it does not stroll, it lies still.
//
// Which bout it is follows from the tick and the predator's ID, so strolling
// adds nothing to the state.
type StrollRules struct {
	// Bout is the length of a bout in ticks. Zero turns strolling off, and
	// then the other fields must be zero too.
	Bout int32
	// Walk is how many bouts in a hundred are spent walking, from 1 to 100.
	Walk int32
	// StepEvery is how many ticks one step takes, from 1 to Bout. Hunters
	// step every tick.
	StepEvery int32
	// Follow is how far a walking predator senses herbivores to follow. Zero
	// means it follows none. Otherwise it must be at least FleeRadius + 2,
	// because it follows no closer than FleeRadius + 1, and at most
	// MaxSenseRadius.
	Follow int32
}

// On reports whether predators that are not hungry walk about.
func (s StrollRules) On() bool { return s.Bout > 0 }

func (s StrollRules) validate(fleeRadius int32) error {
	switch {
	case s == (StrollRules{}):
		return nil
	case s.Bout < 1:
		return fmt.Errorf("a stroll bout must last at least 1 tick: %d", s.Bout)
	case s.Walk < 1 || s.Walk > 100:
		return fmt.Errorf("walking bouts must be between 1 and 100 percent: %d", s.Walk)
	case s.StepEvery < 1 || s.StepEvery > s.Bout:
		return fmt.Errorf("a stroll step must take between 1 and %d ticks: %d", s.Bout, s.StepEvery)
	case s.Follow != 0 && (s.Follow < fleeRadius+2 || s.Follow > MaxSenseRadius):
		return fmt.Errorf("follow radius must be 0 or between %d and %d: %d", fleeRadius+2, MaxSenseRadius, s.Follow)
	}
	return nil
}

// NightRules divide time into days that end in a night. Predators hunt by
// sight in the day and by scent at night:
//   - In the day they sense prey within SenseRadius, as always, but only prey
//     that no structure hides.
//   - At night they sense it within PredatorSense, through structures too, and
//     ones that are sated still hunt people.
//
// The time of day follows from the tick, so it is not part of the state.
type NightRules struct {
	// Cycle is the length of a day with its night, in ticks. Zero turns night
	// off, and then the other fields must be zero too.
	Cycle int32
	// Length is how many ticks at the end of each cycle are night. It must be
	// between 1 and Cycle - 1.
	Length int32
	// PredatorSense replaces SenseRadius for predators at night. It must be
	// between SenseRadius and MaxSenseRadius.
	PredatorSense int32
}

// On reports whether there are days and nights.
func (n NightRules) On() bool { return n.Cycle > 0 }

// Dark reports whether it is night in the state with this tick, whose
// creatures decide what to do in the tick that follows.
func (n NightRules) Dark(tick Tick) bool {
	return n.On() && uint64(tick)%uint64(n.Cycle) >= uint64(n.Cycle-n.Length)
}

func (n NightRules) validate(senseRadius int32) error {
	switch {
	case n == (NightRules{}):
		return nil
	case n.Cycle < 2:
		return fmt.Errorf("a day must last at least 2 ticks: %d", n.Cycle)
	case n.Length < 1 || n.Length >= n.Cycle:
		return fmt.Errorf("night must last between 1 and %d ticks: %d", n.Cycle-1, n.Length)
	case n.PredatorSense < senseRadius || n.PredatorSense > MaxSenseRadius:
		return fmt.Errorf("predator sense at night must be between %d and %d: %d", senseRadius, MaxSenseRadius, n.PredatorSense)
	}
	return nil
}

// MaxSenseRadius bounds the square each creature scans per tick.
const MaxSenseRadius = 64

// MaxEscapeSteps bounds the search of each cornered herbivore per tick.
const MaxEscapeSteps = 16

func DefaultBehaviorRules() BehaviorRules {
	return BehaviorRules{
		SenseRadius:          3,
		FleeRadius:           3,
		HerbivoreBite:        3,
		HerbivoreReproduceAt: 40,
		PredatorReproduceAt:  80,
		PredatorSatedAt:      30,
		PersonFleeRadius:     2,
	}
}

// Validate reports whether the rules can drive a generator.
func (rules BehaviorRules) Validate() error {
	if rules.SenseRadius < 1 || rules.SenseRadius > MaxSenseRadius {
		return fmt.Errorf("sense radius must be between 1 and %d: %d", MaxSenseRadius, rules.SenseRadius)
	}
	if rules.FleeRadius < 1 || rules.FleeRadius > rules.SenseRadius {
		return fmt.Errorf("flee radius must be between 1 and sense radius %d: %d", rules.SenseRadius, rules.FleeRadius)
	}
	if rules.HerbivoreBite <= 0 {
		return fmt.Errorf("herbivore bite must be positive: %d", rules.HerbivoreBite)
	}
	if rules.PredatorSatedAt < 0 {
		return fmt.Errorf("predator satiation must be non-negative: %d", rules.PredatorSatedAt)
	}
	if rules.HerbivoreSpacing < 0 || rules.HerbivoreSpacing > 8 {
		return fmt.Errorf("herbivore spacing must be between 0 and 8: %d", rules.HerbivoreSpacing)
	}
	if rules.HerbivoreSatedAt < 0 {
		return fmt.Errorf("herbivore satiation must be non-negative: %d", rules.HerbivoreSatedAt)
	}
	if rules.HerbivoreAlarmRadius < 0 || rules.HerbivoreAlarmRadius > MaxSenseRadius {
		return fmt.Errorf("herbivore alarm radius must be between 0 and %d: %d", MaxSenseRadius, rules.HerbivoreAlarmRadius)
	}
	if rules.PersonFleeRadius < 0 || rules.PersonFleeRadius > rules.SenseRadius {
		return fmt.Errorf("person flee radius must be between 0 and sense radius %d: %d", rules.SenseRadius, rules.PersonFleeRadius)
	}
	if rules.HerbivoreReproduceAt <= 0 || rules.PredatorReproduceAt <= 0 {
		return fmt.Errorf("reproduction thresholds must be positive: herbivore %d, predator %d",
			rules.HerbivoreReproduceAt, rules.PredatorReproduceAt)
	}

	if rules.HerbivoreEscapeSteps < 0 || rules.HerbivoreEscapeSteps > MaxEscapeSteps {
		return fmt.Errorf("herbivore escape steps must be between 0 and %d: %d", MaxEscapeSteps, rules.HerbivoreEscapeSteps)
	}
	if err := rules.Stroll.validate(rules.FleeRadius); err != nil {
		return err
	}

	return rules.Night.validate(rules.SenseRadius)
}

// NewBehaviorGenerator returns an IntentGenerator that drives herbivores and
// predators. Intents depend only on the snapshot, the config and the rules.
//
// Herbivores, in priority order:
//  1. If a predator is within FleeRadius, or a person within
//     PersonFleeRadius, flee: move to the free neighbor farthest from the
//     nearest sensed predator or such person, if that improves on staying.
//     With HerbivoreEscapeSteps on, if none improves, take the first step of
//     the shortest way to a farther cell that never leads nearer, and if
//     there is none eat the nearest plant in reach. Nothing else.
//     Herbivores run from every predator alike: they cannot tell a hungry one.
//     With HerbivoreAlarmRadius on, one that sees another herbivore in that
//     danger flees from the same predators, if it can get farther from them.
//     Then, with HerbivoreSpacing on, one with that many neighbors moves to
//     its least crowded free neighbor, if that improves on staying, and eats
//     the nearest plant in reach there. It does not reproduce.
//     One at or above HerbivoreSatedAt never eats: after the steps above it
//     reproduces if it can, and otherwise rests.
//  2. If energy is at least HerbivoreReproduceAt and a neighbor is free,
//     reproduce there and do not move.
//  3. If a plant is in reach, eat the nearest one and do not move.
//  4. If a plant is sensed, step toward the nearest one, and also eat it if
//     the destination will be in reach.
//  5. Otherwise wander.
//
// Predators follow the same steps 2-5 with herbivores and people as food, and
// do not flee.
// A predator at or above PredatorSatedAt only reproduces or rests, or strolls
// with Stroll on (see StrollRules), except that at night it hunts people it
// senses. See NightRules for what predators sense
// in the day and at night.
//
// Structures block all of this: a creature never steps into one or through a
// corner closed by two, and does not go for food behind such a corner. It
// still senses over structures and does not plan a way around them.
//
// Randomness: each living creature draws exactly one value from its movement
// stream and one from its reproduction stream every tick, used or not. A
// strolling predator also draws one value from its stroll stream, which is
// keyed by the bout instead of the tick, so it draws the same one all bout.
// Feeding decisions are deterministic and draw nothing.
func NewBehaviorGenerator(rules BehaviorRules) (IntentGenerator, error) {
	if err := rules.Validate(); err != nil {
		return nil, err
	}

	return func(config WorldConfig, snapshot WorldState) (Intents, error) {
		b := newBehavior(config, snapshot, rules)
		return b.generate(), nil
	}, nil
}

// behavior holds read-only indexes over one snapshot. The indexes are dense
// grids with one slot per cell of the window, in row-major order (see cell),
// so the per-cell lookups that dominate intent generation are array reads, not
// map lookups.
//
// The window is the part of the world the generator can see: the whole world
// for the sequential and parallel generators, or a region and its halo for
// GenerateRegion. Entities outside the window are left out, scans never visit
// cells outside it, and a neighbor outside it counts as free. With a halo of
// HaloWidth cells none of that is reached for a creature inside the region, so
// the window cannot change its intents.
type behavior struct {
	config   WorldConfig
	snapshot WorldState
	rules    BehaviorRules
	window   Rect
	width    int

	// creatureAt holds the living creature in each cell, or 0, and
	// creatureKind its kind. Living creatures occupy distinct cells in a valid
	// state; otherwise the last one in CreatureIDs order wins.
	creatureAt   []EntityID
	creatureKind []EntityKind

	// filled marks the cells that hold a structure or water. It is nil when
	// the window has none.
	filled []bool
	// water is the world's, or nil when the window has none.
	water *waterMap
	// treeAt holds the tree in each cell, or 0. It is nil when there are none,
	// or when nothing looks for trees.
	treeAt []EntityID

	// The living plants in cell i are plantIDs[plantStart[i]:plantStart[i+1]],
	// in ascending ID order.
	plantStart []int
	plantIDs   []EntityID
}

func newBehavior(config WorldConfig, snapshot WorldState, rules BehaviorRules) *behavior {
	return newWindowBehavior(config, snapshot, rules, worldRect(config))
}

// newWindowBehavior indexes the part of snapshot inside window, which must lie
// inside the world.
func newWindowBehavior(config WorldConfig, snapshot WorldState, rules BehaviorRules, window Rect) *behavior {
	cells := int(window.Width()) * int(window.Height())
	b := &behavior{
		config:       config,
		snapshot:     snapshot,
		rules:        rules,
		window:       window,
		width:        int(window.Width()),
		creatureAt:   make([]EntityID, cells),
		creatureKind: make([]EntityKind, cells),
		plantStart:   make([]int, cells+1),
	}
	for _, id := range snapshot.CreatureIDs {
		c, ok := snapshot.Creatures[id]
		if !ok || !c.IsAlive() || !window.Contains(c.Position) {
			continue
		}
		i := b.cell(c.Position)
		b.creatureAt[i], b.creatureKind[i] = id, c.Kind
	}

	fill := func(p Position) {
		if b.filled == nil {
			b.filled = make([]bool, cells)
		}
		b.filled[b.cell(p)] = true
	}
	if water := waterFor(config); water != nil {
		for y := window.MinY; y < window.MaxY; y++ {
			for x := window.MinX; x < window.MaxX; x++ {
				if p := (Position{X: x, Y: y}); water.at(p) {
					b.water = water
					fill(p)
				}
			}
		}
	}
	for _, id := range snapshot.StructureIDs {
		st, ok := snapshot.Structures[id]
		if !ok || !window.Contains(st.Position) {
			continue
		}
		fill(st.Position)
		if rules.Stroll.On() && st.Kind == StructureTree {
			if b.treeAt == nil {
				b.treeAt = make([]EntityID, cells)
			}
			b.treeAt[b.cell(st.Position)] = id
		}
	}

	// Counting sort by cell. Visiting plants in ascending ID order keeps each
	// cell's run ascending.
	type located struct {
		cell int
		id   EntityID
	}
	plants := make([]located, 0, len(snapshot.PlantIDs))
	for _, id := range sortedIDs(snapshot.PlantIDs) {
		p, ok := snapshot.Plants[id]
		if !ok || !p.IsAlive() || !window.Contains(p.Position) {
			continue
		}
		i := b.cell(p.Position)
		plants = append(plants, located{cell: i, id: id})
		b.plantStart[i+1]++
	}
	for i := range cells {
		b.plantStart[i+1] += b.plantStart[i]
	}
	b.plantIDs = make([]EntityID, len(plants))
	next := slices.Clone(b.plantStart[:cells])
	for _, p := range plants {
		b.plantIDs[next[p.cell]] = p.id
		next[p.cell]++
	}
	return b
}

// cell returns the grid index of a position inside the window.
func (b *behavior) cell(p Position) int {
	return int(p.Y-b.window.MinY)*b.width + int(p.X-b.window.MinX)
}

// filledAt reports whether p holds a structure the window shows, or water.
func (b *behavior) filledAt(p Position) bool {
	return b.filled != nil && b.window.Contains(p) && b.filled[b.cell(p)]
}

// structureAt reports whether p holds a structure the window shows.
func (b *behavior) structureAt(p Position) bool {
	return b.filledAt(p) && !b.water.at(p)
}

// reaches reports whether a creature at from can act on to: the cell is its
// own or a neighbor, and nothing closes the corner between them.
func (b *behavior) reaches(from, to Position) bool {
	return withinReach(from, to) && (b.filled == nil || !cornerBlocked(from, to, b.filledAt))
}

// sensedFrom narrows at to what a creature at from should go for: it leaves
// out neighbors behind a closed corner. They are as near as food gets, so a
// creature that counted them would stand there and starve. For the same reason
// it leaves out what lies across water: creatures walk straight at food and do
// not plan a way around, and unlike a wall, water is never taken down. Food is
// across water when water is on the straight line to it (see clearLine).
func (b *behavior) sensedFrom(from Position, at func(Position) []EntityID) func(Position) []EntityID {
	if b.filled == nil {
		return at
	}
	return func(p Position) []EntityID {
		if withinReach(from, p) && !b.reaches(from, p) {
			return nil
		}
		found := at(p)
		if len(found) > 0 && b.water != nil && !clearLine(from, p, b.water.at) {
			return nil
		}
		return found
	}
}

// inSightOf narrows at to the cells that a creature at from can see.
func (b *behavior) inSightOf(from Position, at func(Position) []EntityID) func(Position) []EntityID {
	if b.filled == nil {
		return at
	}
	return func(p Position) []EntityID {
		if found := at(p); len(found) > 0 && b.sees(from, p) {
			return found
		}
		return nil
	}
}

// sees reports whether no structure hides to from a creature at from. Water
// hides nothing.
func (b *behavior) sees(from, to Position) bool {
	return clearLine(from, to, b.structureAt)
}

// clearLine reports whether nothing that blocks is on the straight line from
// one cell to another. It walks the line one cell at a time along the longer
// axis, rounding the other to the nearest cell, halves away from from. A
// blocking cell on the way, other than to itself, closes the line, and so does
// a closed corner. Every cell it reads lies between the two.
func clearLine(from, to Position, blocks func(Position) bool) bool {
	steps := int32(chebyshevDistance(from, to))
	along := func(d, i int32) int32 { // d*i/steps, rounded
		if d < 0 {
			return -((-2*d*i + steps) / (2 * steps))
		}
		return (2*d*i + steps) / (2 * steps)
	}
	last := from
	for i := int32(1); i <= steps; i++ {
		p := Position{X: from.X + along(to.X-from.X, i), Y: from.Y + along(to.Y-from.Y, i)}
		if p != to && blocks(p) || cornerBlocked(last, p, blocks) {
			return false
		}
		last = p
	}
	return true
}

func (b *behavior) generate() Intents {
	var out Intents
	b.generateFor(sortedIDs(b.snapshot.CreatureIDs), &out)
	return out
}

// generateFor appends the intents of the living, uncontrolled creatures in
// ids, in order. A controlled creature gets no intents and draws nothing, and
// streams are keyed by actor, so skipping it leaves every other creature's
// draws unchanged. It only reads b, so calls on disjoint ids may run
// concurrently.
func (b *behavior) generateFor(ids []EntityID, out *Intents) {
	for _, id := range ids {
		c, ok := b.snapshot.Creatures[id]
		if !ok || !c.IsAlive() || c.Controller != NoPlayer {
			continue
		}

		moveRNG := NewDecisionRandom(b.config.Seed, b.snapshot.Tick, id, DecisionKindMovementIntent, 0)
		birthRNG := NewDecisionRandom(b.config.Seed, b.snapshot.Tick, id, DecisionKindReproductionIntent, 0)
		moveDraw, birthDraw := moveRNG.Uint32(), birthRNG.Uint32()

		switch c.Kind {
		case KindHerbivore:
			b.herbivore(c, moveDraw, birthDraw, out)
		case KindPredator:
			b.predator(c, moveDraw, birthDraw, out)
		}
	}
}

func (b *behavior) herbivore(c Creature, moveDraw, birthDraw uint32, out *Intents) {
	full := b.rules.HerbivoreSatedAt > 0 && c.Energy >= b.rules.HerbivoreSatedAt
	feed := func(target EntityID) FeedIntent {
		amount := min(b.rules.HerbivoreBite, b.snapshot.Plants[target].Energy)
		return FeedIntent{ActorID: c.ID, TargetID: target, Amount: amount}
	}
	predators := b.kindAt(KindPredator)
	var people []Position
	if b.rules.PersonFleeRadius > 0 {
		people = b.within(c.Position, b.rules.PersonFleeRadius, b.kindAt(KindPerson))
	}
	if len(people) > 0 || b.anyWithin(c.Position, b.rules.FleeRadius, predators) {
		threats := append(b.within(c.Position, b.rules.SenseRadius, predators), people...)
		to, ok := b.flee(c.Position, threats, moveDraw)
		if !ok {
			to, ok = b.escape(c.Position, threats, moveDraw)
		}
		if ok {
			out.Move = append(out.Move, MoveIntent{ActorID: c.ID, To: to})
		} else if b.rules.HerbivoreEscapeSteps > 0 && !full {
			if target, _, found := b.nearest(c.Position, 1, b.sensedFrom(c.Position, b.plantsAtCell)); found {
				out.Feed = append(out.Feed, feed(target))
			}
		}
		return
	}
	if to, ok := b.alarmed(c.Position, moveDraw); ok {
		out.Move = append(out.Move, MoveIntent{ActorID: c.ID, To: to})
		return
	}

	if to, ok := b.spread(c.Position, moveDraw); ok {
		out.Move = append(out.Move, MoveIntent{ActorID: c.ID, To: to})
		if target, _, found := b.nearest(to, 1, b.sensedFrom(to, b.plantsAtCell)); found && !full {
			out.Feed = append(out.Feed, feed(target))
		}
		return
	}
	if full {
		if c.Energy >= b.rules.HerbivoreReproduceAt {
			if to, ok := pick(b.freeNeighbors(c.Position), birthDraw); ok {
				out.Reproduce = append(out.Reproduce, ReproductionIntent{ParentID: c.ID, To: to})
			}
		}
		return
	}
	b.forage(c, b.rules.SenseRadius, b.rules.HerbivoreReproduceAt, b.plantsAtCell, feed, moveDraw, birthDraw, out)
}

func (b *behavior) predator(c Creature, moveDraw, birthDraw uint32, out *Intents) {
	feed := func(target EntityID) FeedIntent {
		return FeedIntent{ActorID: c.ID, TargetID: target}
	}
	sense, prey := b.rules.SenseRadius, b.seenBy(c.Position, KindHerbivore, KindPerson)
	dark := b.rules.Night.Dark(b.snapshot.Tick)
	if dark {
		sense, prey = b.rules.Night.PredatorSense, b.kindAt(KindHerbivore, KindPerson)
	}

	if b.rules.PredatorSatedAt > 0 && c.Energy >= b.rules.PredatorSatedAt {
		if people := b.kindAt(KindPerson); dark {
			if _, _, found := b.nearest(c.Position, sense, b.sensedFrom(c.Position, people)); found {
				b.forage(c, sense, math.MaxInt64, people, feed, moveDraw, birthDraw, out)
				return
			}
		}
		if c.Energy >= b.rules.PredatorReproduceAt {
			if to, ok := pick(b.freeNeighbors(c.Position), birthDraw); ok {
				out.Reproduce = append(out.Reproduce, ReproductionIntent{ParentID: c.ID, To: to})
				return
			}
		}
		if to, ok := b.stroll(c); ok {
			out.Move = append(out.Move, MoveIntent{ActorID: c.ID, To: to})
		}
		return
	}

	b.forage(c, sense, b.rules.PredatorReproduceAt, prey, feed, moveDraw, birthDraw, out)
}

// forage implements the shared steps: reproduce, eat in reach, approach food,
// or wander. The creature senses food within sense cells.
func (b *behavior) forage(
	c Creature,
	sense int32,
	reproduceAt int64,
	food func(Position) []EntityID,
	feed func(EntityID) FeedIntent,
	moveDraw, birthDraw uint32,
	out *Intents,
) {
	staying := false
	if c.Energy >= reproduceAt {
		if to, ok := pick(b.freeNeighbors(c.Position), birthDraw); ok {
			out.Reproduce = append(out.Reproduce, ReproductionIntent{ParentID: c.ID, To: to})
			staying = true
		}
	}

	target, targetPos, found := b.nearest(c.Position, sense, b.sensedFrom(c.Position, food))
	if found && withinReach(c.Position, targetPos) {
		out.Feed = append(out.Feed, feed(target))
		return
	}
	if staying {
		return
	}

	if found {
		if to, ok := b.approach(c.Position, targetPos, moveDraw); ok {
			out.Move = append(out.Move, MoveIntent{ActorID: c.ID, To: to})
			if b.reaches(to, targetPos) {
				out.Feed = append(out.Feed, feed(target))
			}
		}
		return
	}

	if to, ok := b.wander(c.Position, moveDraw); ok {
		out.Move = append(out.Move, MoveIntent{ActorID: c.ID, To: to})
	}
}

// flee picks the free neighbor that maximizes the distance to the nearest
// threat. It reports false when no neighbor improves on staying.
func (b *behavior) flee(from Position, threats []Position, draw uint32) (Position, bool) {
	best, bestScore := bestBy(b.freeNeighbors(from), func(p Position) int64 { return nearestDistance(p, threats) })
	if len(best) == 0 || bestScore <= nearestDistance(from, threats) {
		return Position{}, false
	}
	return pick(best, draw)
}

// nearestDistance returns the distance from p to the nearest of cells, or -1
// if there are none.
func nearestDistance(p Position, cells []Position) int64 {
	nearest := int64(-1)
	for _, c := range cells {
		if d := chebyshevDistance(p, c); nearest < 0 || d < nearest {
			nearest = d
		}
	}
	return nearest
}

// escape finds a way out for a herbivore that flee cannot help: along the
// edge of the world, out of a corner or around trees. It searches free cells
// breadth first, up to HerbivoreEscapeSteps steps away and never nearer to a
// threat than from is. At the first depth that has a cell farther from the
// threats it keeps the farthest ones, and picks among the first steps of all
// shortest ways there. It reports false if the rule is off or there is no way.
//
// While nothing else moves, each step shortens the way by one, so a herbivore
// does not turn back halfway. It reads cells up to HerbivoreEscapeSteps away;
// see HaloWidth.
func (b *behavior) escape(from Position, threats []Position, draw uint32) (Position, bool) {
	n := b.rules.HerbivoreEscapeSteps
	if n <= 0 {
		return Position{}, false
	}
	firsts := b.freeNeighbors(from)
	if len(firsts) == 0 {
		return Position{}, false
	}
	here := nearestDistance(from, threats)

	// via holds, for each cell within n of from, which of firsts start a
	// shortest way to it, one bit each, and depth the length of that way.
	side := int(2*n + 1)
	index := func(p Position) int { return int(p.Y-from.Y+n)*side + int(p.X-from.X+n) }
	via, depth := make([]uint8, side*side), make([]int32, side*side)
	depth[index(from)] = -1 // never go back

	var level, next []Position
	visit := func(p Position, d int32, bits uint8) {
		i := index(p)
		switch {
		case depth[i] == 0:
			if nearestDistance(p, threats) < here {
				depth[i] = -1
				return
			}
			depth[i], via[i] = d, bits
			next = append(next, p)
		case depth[i] == d:
			via[i] |= bits
		}
	}
	for i, p := range firsts {
		visit(p, 1, 1<<i)
	}
	for d := int32(1); len(next) > 0; d++ {
		level, next = next, level[:0]
		best, score := bestBy(level, func(p Position) int64 { return nearestDistance(p, threats) })
		if score > here {
			var bits uint8
			for _, p := range best {
				bits |= via[index(p)]
			}
			var steps []Position
			for i, p := range firsts {
				if bits>>i&1 == 1 {
					steps = append(steps, p)
				}
			}
			return pick(steps, draw)
		}
		if d == n {
			break
		}
		for _, p := range level {
			for _, q := range b.freeNeighbors(p) {
				visit(q, d+1, via[index(p)])
			}
		}
	}
	return Position{}, false
}

// compass lists the eight headings clockwise from north.
var compass = [8][2]int32{{0, -1}, {1, -1}, {1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}}

// stroll picks the step of a predator that is not hungry, and reports false
// when it stays where it is this tick. See StrollRules.
//
// Bouts start at a different tick for each predator. Tick t is in bout
// (t + ID mod Bout) / Bout, computed without overflow. The bout's draw is used
// as follows: bits 0-15 modulo 100 are below Walk in a walking bout, bits
// 29-31 are the heading, and bit 28 is the side it turns to first when
// something is in the way.
//
// It reads herbivores within Follow, creatures within FleeRadius + 1 and trees
// within SenseRadius; see HaloWidth.
func (b *behavior) stroll(c Creature) (Position, bool) {
	rules := b.rules.Stroll
	if !rules.On() || b.rules.Night.Dark(b.snapshot.Tick) {
		return Position{}, false
	}
	length := uint64(rules.Bout)
	bout := uint64(b.snapshot.Tick) / length
	within := uint64(b.snapshot.Tick)%length + uint64(c.ID)%length
	if within >= length {
		bout, within = bout+1, within-length
	}
	rng := NewDecisionRandom(b.config.Seed, Tick(bout), c.ID, DecisionKindStroll, 0)
	draw := rng.Uint32()
	if within%uint64(rules.StepEvery) != 0 {
		return Position{}, false
	}

	if int32(draw&0xffff%100) >= rules.Walk {
		if b.treeAt == nil {
			return Position{}, false
		}
		_, tree, found := b.nearest(c.Position, b.rules.SenseRadius, b.treesAtCell)
		if !found || withinReach(c.Position, tree) {
			return Position{}, false
		}
		return b.approach(c.Position, tree, draw)
	}

	if rules.Follow > 0 {
		_, herd, found := b.nearest(c.Position, rules.Follow, b.seenBy(c.Position, KindHerbivore))
		if found && chebyshevDistance(c.Position, herd) > int64(b.rules.FleeRadius)+1 {
			return b.approach(c.Position, herd, draw)
		}
	}
	// It goes where it likes, but does not walk up to anyone. Only those near
	// enough to be within FleeRadius after one step matter.
	others := b.within(c.Position, b.rules.FleeRadius+1, b.seenBy(c.Position, KindHerbivore, KindPerson))
	here := nearestDistance(c.Position, others)
	intrudes := func(to Position) bool {
		d := nearestDistance(to, others)
		return len(others) > 0 && d <= int64(b.rules.FleeRadius) && d < here
	}

	free := b.freeNeighbors(c.Position)
	heading, side := int(draw>>29), 1
	if draw>>28&1 == 1 {
		side = -1
	}
	for _, turn := range [...]int{0, side, -side, 2 * side, -2 * side} {
		o := compass[(heading+turn+8)%8]
		if to := (Position{X: c.Position.X + o[0], Y: c.Position.Y + o[1]}); slices.Contains(free, to) && !intrudes(to) {
			return to, true
		}
	}
	return Position{}, false
}

// alarmed picks where a herbivore with no predator within its own FleeRadius
// runs when another herbivore within HerbivoreAlarmRadius has one within
// FleeRadius. It flees every predator near enough to have raised the alarm,
// and reports false if there is no alarm or no neighbor is farther from them.
//
// It reads cells up to HerbivoreAlarmRadius + FleeRadius away; see HaloWidth.
func (b *behavior) alarmed(from Position, draw uint32) (Position, bool) {
	if b.rules.HerbivoreAlarmRadius <= 0 {
		return Position{}, false
	}
	threats := b.within(from, b.rules.HerbivoreAlarmRadius+b.rules.FleeRadius, b.kindAt(KindPredator))
	if len(threats) == 0 {
		return Position{}, false
	}
	herbivores := b.kindAt(KindHerbivore)
	heard := false
	b.scan(from, b.rules.HerbivoreAlarmRadius, func(p Position) bool {
		if p != from && len(herbivores(p)) > 0 {
			heard = slices.ContainsFunc(threats, func(t Position) bool {
				return chebyshevDistance(p, t) <= int64(b.rules.FleeRadius)
			})
		}
		return !heard
	})
	if !heard {
		return Position{}, false
	}
	return b.flee(from, threats, draw)
}

// spread picks the free neighbor of a crowded herbivore that has the fewest
// creatures around it, not counting the herbivore itself. Among equally
// crowded cells it prefers those with a plant in reach. It reports false when
// spacing is off, the herbivore is not crowded, or no neighbor is less
// crowded than its own cell.
//
// It reads cells two away from the herbivore; see HaloWidth.
func (b *behavior) spread(from Position, draw uint32) (Position, bool) {
	if b.rules.HerbivoreSpacing <= 0 {
		return Position{}, false
	}
	crowd := b.crowding(from, from)
	if crowd < int64(b.rules.HerbivoreSpacing) {
		return Position{}, false
	}
	// Twice the crowding, less one with food in reach, orders by crowding
	// first and food second.
	best, bestScore := bestBy(b.freeNeighbors(from), func(p Position) int64 {
		score := -2 * b.crowding(p, from)
		if b.anyWithin(p, 1, b.sensedFrom(p, b.plantsAtCell)) {
			score++
		}
		return score
	})
	if len(best) == 0 || bestScore <= -2*crowd+1 {
		return Position{}, false
	}
	return pick(best, draw)
}

// crowding counts the living creatures in p's eight neighboring cells, except
// one at self.
func (b *behavior) crowding(p, self Position) int64 {
	var n int64
	b.scan(p, 1, func(q Position) bool {
		if q != p && q != self && b.creatureAt[b.cell(q)] != 0 {
			n++
		}
		return true
	})
	return n
}

// approach picks the free neighbor closest to target. It reports false when
// no neighbor is closer than the current cell.
func (b *behavior) approach(from, target Position, draw uint32) (Position, bool) {
	best, bestScore := bestBy(b.freeNeighbors(from), func(p Position) int64 { return -chebyshevDistance(p, target) })
	if len(best) == 0 || -bestScore >= chebyshevDistance(from, target) {
		return Position{}, false
	}
	return pick(best, draw)
}

// wander picks uniformly among the free neighbors and staying put. Staying
// produces no intent.
func (b *behavior) wander(from Position, draw uint32) (Position, bool) {
	to, _ := pick(append(b.freeNeighbors(from), from), draw)
	return to, to != from
}

// freeNeighbors lists in-bounds neighbors that a creature at from could step
// to: no living creature, structure or water holds them and no closed corner is in
// the way. They are in neighborOffsets order. A neighbor outside the window is
// unseen and counts as free.
func (b *behavior) freeNeighbors(from Position) []Position {
	free := make([]Position, 0, len(neighborOffsets))
	for _, o := range neighborOffsets {
		p := Position{X: from.X + o[0], Y: from.Y + o[1]}
		// The window lies inside the world, so one check covers the common
		// case of a neighbor inside the window.
		if !b.window.Contains(p) {
			if p.InBounds(b.config.Width, b.config.Height) {
				free = append(free, p)
			}
			continue
		}
		if b.creatureAt[b.cell(p)] != 0 {
			continue
		}
		if b.filled != nil && (b.filledAt(p) || cornerBlocked(from, p, b.filledAt)) {
			continue
		}
		free = append(free, p)
	}
	return free
}

// nearest finds the entity returned by at that is closest to from within
// radius, breaking distance ties by lowest ID.
func (b *behavior) nearest(from Position, radius int32, at func(Position) []EntityID) (EntityID, Position, bool) {
	var (
		best     EntityID
		bestPos  Position
		bestDist int64 = -1
	)
	b.scan(from, radius, func(p Position) bool {
		d := chebyshevDistance(from, p)
		for _, id := range at(p) {
			if bestDist < 0 || d < bestDist || (d == bestDist && id < best) {
				best, bestPos, bestDist = id, p, d
			}
		}
		return true
	})
	return best, bestPos, bestDist >= 0
}

// within lists the cells within radius of from that hold at least one entity
// returned by at.
func (b *behavior) within(from Position, radius int32, at func(Position) []EntityID) []Position {
	var cells []Position
	b.scan(from, radius, func(p Position) bool {
		if len(at(p)) > 0 {
			cells = append(cells, p)
		}
		return true
	})
	return cells
}

// anyWithin reports whether within would return any cell.
func (b *behavior) anyWithin(from Position, radius int32, at func(Position) []EntityID) bool {
	found := false
	b.scan(from, radius, func(p Position) bool {
		found = len(at(p)) > 0
		return !found
	})
	return found
}

// scan visits every cell of the window within radius of from in row-major
// order, stopping early if visit returns false. The square is clipped to the
// window, which lies inside the world, before the loop, so no out-of-bounds
// or unseen cell is considered.
func (b *behavior) scan(from Position, radius int32, visit func(Position) bool) {
	r, w := int64(radius), b.window
	minX, maxX := max(int64(from.X)-r, int64(w.MinX)), min(int64(from.X)+r, int64(w.MaxX)-1)
	minY, maxY := max(int64(from.Y)-r, int64(w.MinY)), min(int64(from.Y)+r, int64(w.MaxY)-1)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if !visit(Position{X: int32(x), Y: int32(y)}) {
				return
			}
		}
	}
}

// kindAt returns the living creature in a cell if it is one of kinds, as a
// slice that shares the grid's storage, so the lookup does not allocate.
// Callers must not modify it.
func (b *behavior) kindAt(kinds ...EntityKind) func(Position) []EntityID {
	var wanted uint64 // a bit per kind
	for _, k := range kinds {
		wanted |= 1 << k
	}
	return func(p Position) []EntityID {
		i := b.cell(p)
		if b.creatureAt[i] == 0 || wanted>>b.creatureKind[i]&1 == 0 {
			return nil
		}
		return b.creatureAt[i : i+1 : i+1]
	}
}

func (b *behavior) plantsAtCell(p Position) []EntityID {
	i := b.cell(p)
	return b.plantIDs[b.plantStart[i]:b.plantStart[i+1]:b.plantStart[i+1]]
}

// treesAtCell returns the tree in a cell. Only call it if treeAt is not nil.
func (b *behavior) treesAtCell(p Position) []EntityID {
	i := b.cell(p)
	if b.treeAt[i] == 0 {
		return nil
	}
	return b.treeAt[i : i+1 : i+1]
}

// seenBy returns the living creatures of kinds in a cell that a predator at
// from sees by day: with Night on, structures hide them.
func (b *behavior) seenBy(from Position, kinds ...EntityKind) func(Position) []EntityID {
	at := b.kindAt(kinds...)
	if b.rules.Night.On() {
		return b.inSightOf(from, at)
	}
	return at
}

// bestBy returns the candidates with the highest score, in input order.
func bestBy(candidates []Position, score func(Position) int64) ([]Position, int64) {
	var (
		best      []Position
		bestScore int64
	)
	for _, p := range candidates {
		s := score(p)
		switch {
		case len(best) == 0 || s > bestScore:
			best, bestScore = []Position{p}, s
		case s == bestScore:
			best = append(best, p)
		}
	}
	return best, bestScore
}
