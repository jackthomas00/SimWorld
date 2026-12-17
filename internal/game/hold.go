package game

import (
	"errors"
	"math"

	"github.com/jackthomas00/simworld/internal/sim"
)

// holdRequest is what a player's hands are doing: the direction they hold,
// whether they hold the eat key, and the cell they press on to work there. It stays in force until the next one, so
// a client sends it when a key goes down or up and not once per step. Each
// tick the server turns it into an ordinary move, feed, gather and build, from where the
// person then stands. A client that named cells itself would race the tick:
// one that had just landed would ask for the cell it already stood in.
//
// The input log records the resulting inputs, so replay needs to
// know nothing about held keys.
type holdRequest struct {
	DX  int32 `json:"dx"` // -1, 0 or 1
	DY  int32 `json:"dy"`
	Eat bool  `json:"eat"`
	// Work is nil while nothing is pressed.
	Work *workRequest `json:"work"`
	// Seq grows with every request of a client. Requests can overtake each
	// other on the way, and a key press that arrived after its release would
	// otherwise leave the person walking.
	Seq uint64 `json:"seq"`
}

// workRequest asks to take wood from what stands in a cell, or to build a wall
// there. The client says which when the button goes down, and it stays that
// way: a server that judged by what is in the cell would build a wall where a
// felled tree stood, and take down each wall it had just built.
type workRequest struct {
	Kind string `json:"kind"` // workGather or workBuild
	X    int32  `json:"x"`
	Y    int32  `json:"y"`
}

const (
	workGather = "gather"
	workBuild  = "build"
)

func (h holdRequest) validate() error {
	if h.Work != nil && h.Work.Kind != workGather && h.Work.Kind != workBuild {
		return errors.New("hold: work kind must be gather or build")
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
	tap    holdRequest // the last direction, and whether eat was pressed at all
	tapSeq uint64
	// pressed are the cells pressed and not worked yet, oldest first. Work is
	// one action a tick, and clicking four cells quickly or dragging across
	// them means all four.
	pressed []workRequest
}

func (h *holding) update(r holdRequest) {
	if (r.DX != 0 || r.DY != 0) && r.Seq > h.tapSeq {
		h.tap.DX, h.tap.DY, h.tapSeq = r.DX, r.DY, r.Seq
	}
	// A request that only changes a key repeats the cell still pressed.
	if r.Work != nil && (h.now.Work == nil || *r.Work != *h.now.Work) && len(h.pressed) < maxPressed {
		h.pressed = append(h.pressed, *r.Work)
	}
	h.tap.Eat = h.tap.Eat || r.Eat
	if r.Seq > h.now.Seq {
		h.now = r
	}
}

// maxPressed bounds how far clicks can run ahead of the ticks.
const maxPressed = 8

// take returns what to do this tick and forgets the taps. The cells pressed
// stay: act takes as many as it needs to find something to do.
func (h *holding) take() holdRequest {
	out := h.now
	if out.DX == 0 && out.DY == 0 {
		out.DX, out.DY = h.tap.DX, h.tap.DY
	}
	out.Eat = out.Eat || h.tap.Eat
	h.tap = holdRequest{}
	return out
}

// letGo releases every key, for a player whose stream is gone.
func (h *holding) letGo() {
	h.now.DX, h.now.DY, h.now.Eat, h.now.Work = 0, 0, false, nil
	h.tap, h.pressed = holdRequest{}, nil
}

// ground answers what is in a cell at the tick players last saw.
type ground struct {
	view  *tickView
	state sim.WorldState
	rules playRules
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

func (g ground) tree(p sim.Position) bool {
	st, ok := g.structure(p)
	return ok && st.Kind == sim.StructureTree
}

// cornerClosed is the engine's corner rule.
func (g ground) cornerClosed(a, b sim.Position) bool {
	return a.X != b.X && a.Y != b.Y &&
		g.has(sim.Position{X: a.X, Y: b.Y}, viewStructure) && g.has(sim.Position{X: b.X, Y: a.Y}, viewStructure)
}

// step picks the cell to move to when walking from a in a direction, or
// returns false to stay. It goes around what is in the way where it can, so
// that walking does not stop at every animal and tree:
//   - a blocked diagonal becomes whichever straight step is open;
//   - a straight step into a creature or tree becomes a diagonal past it. A
//     wall is there to stop people, so it does.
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
	case g.has(ahead, viewCreature) || g.tree(ahead):
		if dx != 0 {
			ways = append(ways, at(dx, -1), at(dx, 1))
		} else {
			ways = append(ways, at(-1, dy), at(1, dy))
		}
	}
	for _, creaturesToo := range []bool{false, true} {
		for _, p := range ways {
			if p.InBounds(g.view.width, g.view.height) && !g.has(p, viewStructure) && !g.cornerClosed(a, p) &&
				(creaturesToo || !g.has(p, viewCreature)) {
				return p, true
			}
		}
	}
	return a, false
}

// plant reports whether id is a plant.
func (g ground) plant(id sim.EntityID) bool {
	_, ok := g.state.Plants[id]
	return ok
}

// food picks what a person at p should eat: a herbivore in reach, which is
// eaten whole, or else a plant. That is the one they were last eating from
// while it lasts, so a meal does not hop between plants, and otherwise the
// one with the most energy. The client marks the same choice before you eat:
// nextFood in static/index.html.
func (g ground) food(p sim.Position, last sim.EntityID) *feedRequest {
	size := func(id sim.EntityID) int64 {
		if id == last {
			return math.MaxInt64
		}
		return g.state.Plants[id].Energy
	}
	var best *feedRequest
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			q := sim.Position{X: p.X + dx, Y: p.Y + dy}
			if g.cornerClosed(p, q) {
				continue
			}
			for _, e := range g.in(q) {
				switch e.kind {
				case viewCreature:
					if g.state.Creatures[e.id].Kind == sim.KindHerbivore {
						return &feedRequest{Target: e.id}
					}
				case viewPlant:
					if n := min(g.state.Plants[e.id].Energy, g.rules.Bite); n > 0 && (best == nil || size(e.id) > size(best.Target)) {
						best = &feedRequest{Target: e.id, Amount: n}
					}
				}
			}
		}
	}
	return best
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

// work turns a press on a cell into a gather or a build for a person who
// will stand at p with the given wood. It returns neither when there is
// nothing to do there, or not any more: a press goes on after the tree is
// gone and the wall stands. The client says why when the button goes down.
func (g ground) work(p sim.Position, wood int64, w workRequest) (*gatherRequest, *sim.Position) {
	to := sim.Position{X: w.X, Y: w.Y}
	if to == p || !near(p, to, 1) || !to.InBounds(g.view.width, g.view.height) || g.cornerClosed(p, to) {
		return nil, nil
	}
	st, filled := g.structure(to)
	switch {
	case w.Kind == workGather && filled && (st.Kind == sim.StructureWall || wood < g.rules.Carry):
		return &gatherRequest{Target: st.ID}, nil
	case w.Kind == workBuild && !filled && wood >= g.rules.WallWood:
		return nil, &to
	}
	return nil, nil
}

// act fills in the session's move, feed and work for this tick from its held keys.
// One the client named itself stands.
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
	from := c.Position
	if ses.move != nil {
		from = *ses.move
	}
	idle := func() bool { return ses.gather == nil && ses.build == nil }
	for idle() && len(ses.hold.pressed) > 0 {
		ses.gather, ses.build = g.work(from, c.Wood, ses.hold.pressed[0])
		ses.hold.pressed = ses.hold.pressed[1:]
	}
	if idle() && h.Work != nil {
		ses.gather, ses.build = g.work(from, c.Wood, *h.Work)
	}
	if !h.Eat || ses.feed != nil || (g.rules.Full != 0 && c.Energy >= g.rules.Full) {
		return
	}
	// Grazing takes standing still, but a herbivore can be caught on the run.
	// Eating follows moving, so it reaches from where the move lands.
	f := g.food(from, ses.grazing)
	if f == nil || ses.move != nil && g.plant(f.Target) {
		return
	}
	ses.feed = f
	if g.plant(f.Target) {
		ses.grazing = f.Target
	}
}
