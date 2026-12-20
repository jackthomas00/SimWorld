package game

import (
	"errors"
	"math"

	"github.com/jackthomas00/simworld/internal/sim"
)

// holdRequest is what a player's hands are doing: the direction they hold,
// whether they hold the use key, and what they press on with the pointer. It
// stays in force until the next one, so a client sends it when something goes
// down or up and not once per step. Each tick the server turns it into an
// ordinary move, feed, gather and build, from where the person then stands. A
// client that named cells itself would race the tick: one that had just landed
// would ask for the cell it already stood in.
//
// The input log records the resulting inputs, so replay needs to
// know nothing about held keys.
type holdRequest struct {
	DX int32 `json:"dx"` // -1, 0 or 1
	DY int32 `json:"dy"`
	// Use does the most useful thing in reach: see ground.act.
	Use bool `json:"use"`
	// Press is nil while nothing is pressed.
	Press *pressRequest `json:"press"`
	// Seq grows with every request of a client. Requests can overtake each
	// other on the way, and a key press that arrived after its release would
	// otherwise leave the person walking.
	Seq uint64 `json:"seq"`
}

// pressRequest asks to eat something, to take wood from what stands in a cell
// or harvest what grows there,
// to build something there, or to plant a seed. The client says which when the button goes down,
// and it stays that way: a server that judged by what is in the cell would
// build a wall where a felled tree stood, and take down each wall it had just
// built. Food is named by ID instead of by cell, because prey moves.
type pressRequest struct {
	Kind   string       `json:"kind"` // one of the press constants
	X      int32        `json:"x"`
	Y      int32        `json:"y"`
	Target sim.EntityID `json:"target"` // what to eat; unused otherwise
}

const (
	pressGather = "gather"
	pressBuild  = "build" // a wall
	pressDoor   = "door"
	pressBed    = "bed"
	pressHearth = "hearth"
	pressPlant  = "plant"
	pressEat    = "eat"
)

func (h holdRequest) validate() error {
	if p := h.Press; p != nil {
		switch p.Kind {
		case pressGather, pressBuild, pressDoor, pressBed, pressHearth, pressPlant:
		case pressEat:
			if p.Target == 0 {
				return errors.New("hold: eating needs a target")
			}
		default:
			return errors.New("hold: press kind must be gather, build, door, bed, hearth, plant or eat")
		}
	}
	if h.DX < -1 || h.DX > 1 || h.DY < -1 || h.DY > 1 {
		return errors.New("hold: dx and dy must be -1, 0 or 1")
	}
	return nil
}

// holding is a session's held keys, and the taps since the last tick: a key
// pressed and released between two ticks still counts once.
type holding struct {
	now    holdRequest
	tap    holdRequest // the last direction, and whether use was pressed at all
	tapSeq uint64
	// pressed are the presses not acted on yet, oldest first. A tick has room
	// for one, and clicking four cells quickly or dragging across
	// them means all four.
	pressed []pressRequest
}

func (h *holding) update(r holdRequest) {
	if (r.DX != 0 || r.DY != 0) && r.Seq > h.tapSeq {
		h.tap.DX, h.tap.DY, h.tapSeq = r.DX, r.DY, r.Seq
	}
	// A request that only changes a key repeats the press.
	if r.Press != nil && (h.now.Press == nil || *r.Press != *h.now.Press) && len(h.pressed) < maxPressed {
		h.pressed = append(h.pressed, *r.Press)
	}
	h.tap.Use = h.tap.Use || r.Use
	if r.Seq > h.now.Seq {
		h.now = r
	}
}

// maxPressed bounds how far clicks can run ahead of the ticks.
const maxPressed = 8

// take returns what to do this tick and forgets the taps. The presses stay:
// act takes as many as it needs to find something to do.
func (h *holding) take() holdRequest {
	out := h.now
	if out.DX == 0 && out.DY == 0 {
		out.DX, out.DY = h.tap.DX, h.tap.DY
	}
	out.Use = out.Use || h.tap.Use
	h.tap = holdRequest{}
	return out
}

// letGo releases every key, for a player whose stream is gone.
func (h *holding) letGo() {
	h.now.DX, h.now.DY, h.now.Use, h.now.Press = 0, 0, false, nil
	h.tap, h.pressed = holdRequest{}, nil
}

// ground answers what is in a cell at the tick players last saw.
type ground struct {
	view  *tickView
	state sim.WorldState
	rules playRules
	// village is nil in a world without one.
	village *village
}

func (g ground) in(p sim.Position) []viewEntity {
	if !p.InBounds(g.view.width, g.view.height) {
		return nil
	}
	c := cellOf(p, g.view.width)
	return g.view.byCell[g.view.cellStart[c]:g.view.cellStart[c+1]]
}

func (g ground) has(p sim.Position, kind viewKind) bool {
	for _, e := range g.in(p) {
		if e.kind == kind {
			return true
		}
	}
	return false
}

// natural reports whether p holds a tree or an outcrop: what people gather from
// and walk around, as opposed to what they build.
func (g ground) natural(p sim.Position) bool {
	st, ok := g.structure(p)
	return ok && natural(st.Kind)
}

func natural(kind sim.StructureKind) bool {
	return kind == sim.StructureTree || kind == sim.StructureOutcrop
}

// blocked reports whether p keeps a person out: water does, and any structure
// but a door or a bed.
func (g ground) blocked(p sim.Position) bool { return g.view.blocked(p) }

func (v *tickView) blocked(p sim.Position) bool {
	return p.InBounds(v.width, v.height) && v.solid[cellOf(p, v.width)]
}

// cornerClosed is the engine's corner rule, for a person.
func (g ground) cornerClosed(a, b sim.Position) bool {
	return g.view.cornerClosed(a, b)
}

func (v *tickView) cornerClosed(a, b sim.Position) bool {
	return a.X != b.X && a.Y != b.Y &&
		v.blocked(sim.Position{X: a.X, Y: b.Y}) && v.blocked(sim.Position{X: b.X, Y: a.Y})
}

// step picks the cell to move to when walking from a in a direction, or
// returns false to stay. It goes around what is in the way where it can, so
// that walking does not stop at every animal and tree:
//   - a blocked diagonal becomes whichever straight step is open;
//   - a straight step into a creature, tree, outcrop or water becomes a diagonal past
//     it, so you walk along a bank instead of stopping at it. A
//     wall is there to stop people, so it does. A door lets them through.
//
// With no way around, it still tries a cell that only a creature holds,
// since the creature may leave it this tick.
//
// The client predicts its first step with the same rules: nextStep in
// static/index.html.
func (g ground) step(a sim.Position, dx, dy int32) (sim.Position, bool) {
	if dx == 0 && dy == 0 {
		return a, false
	}
	at := func(dx, dy int32) sim.Position { return sim.Position{X: a.X + dx, Y: a.Y + dy} }
	ahead := at(dx, dy)
	ways := []sim.Position{ahead}
	switch {
	case dx != 0 && dy != 0:
		ways = append(ways, at(dx, 0), at(0, dy))
	case g.has(ahead, viewCreature) || g.natural(ahead) || g.view.water(ahead):
		if dx != 0 {
			ways = append(ways, at(dx, -1), at(dx, 1))
		} else {
			ways = append(ways, at(-1, dy), at(1, dy))
		}
	}
	for _, creaturesToo := range []bool{false, true} {
		for _, p := range ways {
			if p.InBounds(g.view.width, g.view.height) && !g.blocked(p) && !g.cornerClosed(a, p) &&
				(creaturesToo || !g.has(p, viewCreature)) {
				return p, true
			}
		}
	}
	return a, false
}

// plantAt returns the plant in a cell, or zero.
func (g ground) plantAt(p sim.Position) sim.EntityID {
	for _, e := range g.in(p) {
		if e.kind == viewPlant {
			return e.id
		}
	}
	return 0
}

// plant reports whether id is a plant.
func (g ground) plant(id sim.EntityID) bool {
	_, ok := g.state.Plants[id]
	return ok
}

// reaches reports whether a person at a can strike prey at b: next to them, or
// two cells away where the world's rules allow it and nothing but a door is
// in between. It is the engine's rule (clearStrike in internal/sim/feeding.go).
func (g ground) reaches(a, b sim.Position) bool {
	if near(a, b, 1) {
		return !g.cornerClosed(a, b)
	}
	if g.rules.Strike < 2 || !near(a, b, 2) {
		return false
	}
	for y := min(a.Y, b.Y); y <= max(a.Y, b.Y); y++ {
		for x := min(a.X, b.X); x <= max(a.X, b.X); x++ {
			mid := sim.Position{X: x, Y: y}
			if mid != a && mid != b && near(a, mid, 1) && near(mid, b, 1) &&
				!g.blocked(mid) && !g.cornerClosed(a, mid) && !g.cornerClosed(mid, b) {
				return true
			}
		}
	}
	return false
}

// cooks reports whether a person at p eats plants cooked: the engine's rule
// (hearthBeside in internal/sim/feeding.go).
func (g ground) cooks(p sim.Position) bool {
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			q := sim.Position{X: p.X + dx, Y: p.Y + dy}
			if st, ok := g.structure(q); ok && st.Kind == sim.StructureHearth && !g.cornerClosed(p, q) {
				return true
			}
		}
	}
	return false
}

// gain is what a person at p gets from a bite of a plant.
func (g ground) gain(p sim.Position, bite int64) int64 {
	return sim.FeedingRules{RawShare: g.rules.RawShare, CookedShare: g.rules.CookedShare}.PlantGain(bite, g.cooks(p))
}

// meal is a person at p eating target: a herbivore they can strike, or a bite
// of a plant next to them. A plant too small to feed them is left to grow. It is nil when they cannot.
func (g ground) meal(p sim.Position, target sim.EntityID) *feedRequest {
	if c, ok := g.state.Creatures[target]; ok {
		if c.Kind == sim.KindHerbivore && g.reaches(p, c.Position) {
			return &feedRequest{Target: target}
		}
		return nil
	}
	plant, ok := g.state.Plants[target]
	if n := min(plant.Energy, g.rules.Bite); ok && near(p, plant.Position, 1) && !g.cornerClosed(p, plant.Position) && g.gain(p, n) > 0 {
		return &feedRequest{Target: target, Amount: n}
	}
	return nil
}

// food picks what a person at p should eat: the nearest herbivore they can
// strike, which is eaten whole, or else a plant. That is the one they were
// last eating from while it lasts, so a meal does not hop between plants, and
// otherwise the one with the most energy. The client marks the same choice
// before you eat: nextFood in static/index.html.
func (g ground) food(p sim.Position, last sim.EntityID) *feedRequest {
	size := func(id sim.EntityID) int64 {
		if id == last {
			return math.MaxInt64
		}
		return g.state.Plants[id].Energy
	}
	var plant *feedRequest
	for reach := int32(1); reach <= max(1, g.rules.Strike); reach++ {
		for dy := -reach; dy <= reach; dy++ {
			for dx := -reach; dx <= reach; dx++ {
				for _, e := range g.in(sim.Position{X: p.X + dx, Y: p.Y + dy}) {
					f := g.meal(p, e.id)
					if f == nil {
						continue
					}
					if e.kind == viewCreature {
						return f
					}
					if plant == nil || size(e.id) > size(plant.Target) {
						plant = f
					}
				}
			}
		}
	}
	return plant
}

// material picks the tree or outcrop that the use key takes from, for person c
// who will stand at p. It never picks a wall: holding a key must not take your
// shelter down.
func (g ground) material(p sim.Position, c sim.Creature) *gatherRequest {
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			q := sim.Position{X: p.X + dx, Y: p.Y + dy}
			if g.natural(q) {
				if f, _ := g.work(p, c, pressRequest{Kind: pressGather, X: q.X, Y: q.Y}); f != nil {
					return f
				}
			}
		}
	}
	return nil
}

// structure returns what stands in a cell.
func (g ground) structure(p sim.Position) (sim.Structure, bool) {
	for _, e := range g.in(p) {
		if e.kind == viewStructure {
			return g.state.Structures[e.id], true
		}
	}
	return sim.Structure{}, false
}

// work turns a press on a cell into a gather or a build for person c, who will
// stand at p. What people built comes down with full arms; trees and outcrops need
// room for what they give. It returns neither when there is
// nothing to do there, or not any more: a press goes on after the tree is
// gone and the wall stands. The client says why when the button goes down.
func (g ground) work(p sim.Position, c sim.Creature, w pressRequest) (*gatherRequest, *buildRequest) {
	to := sim.Position{X: w.X, Y: w.Y}
	if to == p || !near(p, to, 1) || !to.InBounds(g.view.width, g.view.height) || g.cornerClosed(p, to) {
		return nil, nil
	}
	st, filled := g.structure(to)
	if g.view.water(to) {
		return nil, nil
	}
	switch {
	case w.Kind == pressGather && g.village.owns(to), w.Kind != pressGather && g.village.covers(to):
		return nil, nil // keepVillage would refuse it; the client has said so
	case w.Kind == pressGather && filled && st.Kind == sim.StructureTree && c.Wood >= g.rules.Carry,
		w.Kind == pressGather && filled && st.Kind == sim.StructureOutcrop && c.Stone >= g.rules.StoneCarry:
		return nil, nil
	case w.Kind == pressGather && filled:
		return &gatherRequest{Target: st.ID}, nil
	case w.Kind == pressGather && c.Food < g.rules.FoodCarry:
		if id := g.plantAt(to); id != 0 {
			return &gatherRequest{Target: id}, nil
		}
		return nil, nil
	case w.Kind == pressBuild && !filled && c.Wood >= g.rules.WallWood:
		return nil, &buildRequest{X: to.X, Y: to.Y}
	case w.Kind == pressDoor && !filled && g.rules.DoorWood > 0 && c.Wood >= g.rules.DoorWood:
		return nil, &buildRequest{X: to.X, Y: to.Y, Door: true}
	case w.Kind == pressBed && !filled && g.rules.BedWood+g.rules.BedStone > 0 && c.Wood >= g.rules.BedWood && c.Stone >= g.rules.BedStone:
		return nil, &buildRequest{X: to.X, Y: to.Y, Bed: true}
	case w.Kind == pressHearth && !filled && g.rules.HearthWood+g.rules.HearthStone > 0 && c.Wood >= g.rules.HearthWood && c.Stone >= g.rules.HearthStone:
		return nil, &buildRequest{X: to.X, Y: to.Y, Hearth: true}
	}
	return nil, nil
}

// planting turns a press on a cell into planting a seed there, for a person who
// will stand at p with the given seeds. Like work, it returns nothing once
// there is nothing left to do: the plant stands.
func (g ground) planting(p sim.Position, seeds int64, w pressRequest) *sim.Position {
	to := sim.Position{X: w.X, Y: w.Y}
	if seeds == 0 || to == p || !near(p, to, 1) || !to.InBounds(g.view.width, g.view.height) || g.cornerClosed(p, to) ||
		g.has(to, viewStructure) || g.has(to, viewPlant) || g.view.water(to) {
		return nil
	}
	return &to
}

// mouthful is how much carried food a person eats in a tick.
const mouthful = EnergyScale

// act fills in the session's move, feed and work for this tick from what is
// held. One the client named itself stands.
//
// The use key strikes prey in reach, or else eats food carried, or else eats a
// plant, or else takes wood
// from a tree or stone from an outcrop. So a person in a chase or on a walk past trees just keeps
// it down.
func (g ground) act(ses *session) {
	h := ses.hold.take()
	c, ok := g.state.Creatures[ses.creature]
	if !ok {
		return
	}
	if ses.move == nil {
		if to, ok := g.step(c.Position, h.DX, h.DY); ok {
			ses.move = &to
		}
	}
	// Eating and work follow moving, so they reach from where the move lands.
	from := c.Position
	if ses.move != nil {
		from = *ses.move
	}
	hungry := g.rules.Full == 0 || c.Energy < g.rules.Full
	eat := func(f *feedRequest) bool {
		// Grazing takes standing still, but prey can be caught on the run.
		if f == nil || ses.feed != nil || !hungry || ses.move != nil && g.plant(f.Target) {
			return false
		}
		ses.feed = f
		if g.plant(f.Target) {
			ses.grazing = f.Target
		}
		return true
	}
	press := func(p pressRequest) bool {
		if p.Kind == pressEat {
			return eat(g.meal(from, p.Target))
		}
		if p.Kind == pressPlant {
			ses.plant = g.planting(from, c.Seeds, p)
			return ses.plant != nil
		}
		ses.gather, ses.build = g.work(from, c, p)
		return ses.gather != nil || ses.build != nil
	}
	busy := ses.feed != nil || ses.gather != nil || ses.build != nil || ses.plant != nil || ses.store != nil
	for !busy && len(ses.hold.pressed) > 0 {
		busy = press(ses.hold.pressed[0])
		ses.hold.pressed = ses.hold.pressed[1:]
	}
	if !busy && h.Press != nil {
		busy = press(*h.Press)
	}
	if !h.Use {
		return
	}
	food := g.food(from, ses.grazing)
	if (food == nil || g.plant(food.Target)) && c.Food > 0 {
		food = &feedRequest{Target: c.ID, Amount: min(c.Food, mouthful)}
	}
	if !eat(food) && !busy {
		ses.gather = g.material(from, c)
	}
}
