package game

import "github.com/jackthomas00/simworld/internal/sim"

// neighbors are the steps to the cells around one, straight ones first so that routes do not
// zigzag where they need not.
var neighbors = [8][2]int32{{0, -1}, {1, 0}, {0, 1}, {-1, 0}, {1, -1}, {1, 1}, {-1, 1}, {-1, -1}}

// canPass reports whether a person at a may step to its neighbor b, as far as
// water and structures go. Everything that looks for a way asks this one
// function, so a rule on who may use a door belongs here.
func (g ground) canPass(a, b sim.Position) bool {
	return b.InBounds(g.view.width, g.view.height) && !g.blocked(b) && !g.cornerClosed(a, b)
}

// route finds the shortest way on foot from a cell to the nearest one that is a
// goal, at most limit steps away. It returns the first step and how many there
// are: from itself and 0 when that is a goal already.
//
// It goes round creatures where it can. Where one stands in the only way, as in
// a door, the route leads through it, and the first step may then be taken: the
// walker has to wait. Reporting no way instead would send them off somewhere
// else, only to come back as soon as the creature is out of reach.
func (g ground) route(from sim.Position, limit int, goal func(sim.Position) bool) (next sim.Position, steps int, ok bool) {
	if goal(from) {
		return from, 0, true
	}
	if next, steps, ok = g.search(from, limit, goal, true); !ok {
		next, steps, ok = g.search(from, limit, goal, false)
	}
	return next, steps, ok
}

// search is route for one way of treating creatures: as walls, or not at all.
func (g ground) search(from sim.Position, limit int, goal func(sim.Position) bool, around bool) (sim.Position, int, bool) {
	type reached struct {
		at, first sim.Position
		steps     int
	}
	seen := make([]bool, int(g.view.width)*int(g.view.height))
	seen[cellOf(from, g.view.width)] = true
	queue := []reached{{at: from}}
	for i := 0; i < len(queue) && queue[i].steps < limit; i++ {
		r := queue[i]
		for _, d := range neighbors {
			p := sim.Position{X: r.at.X + d[0], Y: r.at.Y + d[1]}
			if !p.InBounds(g.view.width, g.view.height) || seen[cellOf(p, g.view.width)] ||
				!g.canPass(r.at, p) || around && g.has(p, viewCreature) {
				continue
			}
			seen[cellOf(p, g.view.width)] = true
			first := r.first
			if r.steps == 0 {
				first = p
			}
			if goal(p) {
				return first, r.steps + 1, true
			}
			queue = append(queue, reached{p, first, r.steps + 1})
		}
	}
	return from, 0, false
}
