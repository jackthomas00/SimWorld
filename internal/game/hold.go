package game

import (
	"errors"
	"math"

	"github.com/jackthomas00/simworld/internal/sim"
)

// holdRequest is what a player's hands are doing: the direction they hold
// and whether they hold the eat key. It stays in force until the next one, so
// a client sends it when a key goes down or up and not once per step. Each
// tick the server turns it into an ordinary move and feed, from where the
// person then stands. A client that named cells itself would race the tick:
// one that had just landed would ask for the cell it already stood in.
//
// The input log records the resulting moves and feeds, so replay needs to
// know nothing about held keys.
type holdRequest struct {
	DX  int32 `json:"dx"` // -1, 0 or 1
	DY  int32 `json:"dy"`
	Eat bool  `json:"eat"`
	// Seq grows with every request of a client. Requests can overtake each
	// other on the way, and a key press that arrived after its release would
	// otherwise leave the person walking.
	Seq uint64 `json:"seq"`
}

func (h holdRequest) validate() error {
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
}

func (h *holding) update(r holdRequest) {
	if (r.DX != 0 || r.DY != 0) && r.Seq > h.tapSeq {
		h.tap.DX, h.tap.DY, h.tapSeq = r.DX, r.DY, r.Seq
	}
	h.tap.Eat = h.tap.Eat || r.Eat
	if r.Seq > h.now.Seq {
		h.now = r
	}
}

// take returns what to do this tick and forgets the taps.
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
	h.now.DX, h.now.DY, h.now.Eat = 0, 0, false
	h.tap = holdRequest{}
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
	for _, e := range g.in(p) {
		if e.kind == viewStructure && g.state.Structures[e.id].Kind == sim.StructureTree {
			return true
		}
	}
	return false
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

// act fills in the session's move and feed for this tick from its held keys.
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
	if !h.Eat || ses.feed != nil || (g.rules.Full != 0 && c.Energy >= g.rules.Full) {
		return
	}
	// Grazing takes standing still, but a herbivore can be caught on the run.
	// Eating follows moving, so it reaches from where the move lands.
	from := c.Position
	if ses.move != nil {
		from = *ses.move
	}
	f := g.food(from, ses.grazing)
	if f == nil || ses.move != nil && g.plant(f.Target) {
		return
	}
	ses.feed = f
	if g.plant(f.Target) {
		ses.grazing = f.Target
	}
}
