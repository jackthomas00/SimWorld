package game

import (
	"slices"

	"github.com/jackthomas00/simworld/internal/sim"
)

// What a village does about a player, going by what its villagers know. Once half
// of them have seen or heard of enough theft, the player is shut out: doors stay
// shut, nobody trades, and whoever sees them at the store stops them. By day they
// are let into the storehouse if they carry something, so that they can pay it back.
// Suspicion alone shuts nobody out.
//
// These rules are for players. The server drops the inputs before the engine sees
// them, as it does for keepVillage.

const (
	refusedDoor  = "the village has shut its doors to you"
	refusedTake  = "a villager stops you"
	refusedTrade = "nobody here trades with a thief"
	refusedShut  = "nobody is minding the store"
	refusedSwap  = "that is not worth anything here"
)

// woodPrice is how much food the village gives or takes for one wood, by the same
// rule as the price of stone.
func (cr *crew) woodPrice() int64 {
	return max(1, cr.priceOf(fairWood, cr.store.Wood))
}

// markup is what the shop asks of a player for its goods, in percent of what they
// are worth: less of those the keeper likes. That is all being liked is good for.
// It stays above 100, so that nobody lives off buying and selling back.
func (cr *crew) markup(state sim.WorldState, who sim.PlayerID) int64 {
	if v := cr.minding(state); v != nil {
		switch v.judge(who).feels() {
		case 1:
			return 125
		case 2:
			return 110
		}
	}
	return usualMarkup
}

const usualMarkup = 150

// asks is what one wood and one stone cost in the shop at a markup.
func (cr *crew) asks(markup int64) goodsJSON {
	return goodsJSON{Wood: max(1, cr.woodPrice()*markup/100), Stone: max(1, cr.price()*markup/100)}
}

// pays is what the shop gives for one. It goes by what the store would hold with
// a load more, so that buying a load does not raise what selling it brings.
func (cr *crew) pays(r playRules) goodsJSON {
	return goodsJSON{
		Wood:  max(1, cr.priceOf(fairWood, cr.store.Wood+r.Carry)),
		Stone: max(1, cr.priceOf(fairPrice, cr.store.Stone+r.StoneCarry)),
	}
}

// owes is what a player must bring before no villager holds a theft against them
// any more, in food, and whether they are shut out until then.
func (cr *crew) owes(who sim.PlayerID) (debt int64, shut bool) {
	alive := cr.alive()
	angry := 0
	for _, v := range alive {
		if o := v.judge(who); o.proven <= -minor {
			debt = max(debt, -o.proven)
			angry++
		}
	}
	return debt, angry > 0 && angry*2 >= len(alive)
}

// distrusts reports whether whoever minds the store knows a player for a thief who
// has not paid. They do not buy back what was taken from them.
func (cr *crew) distrusts(state sim.WorldState, who sim.PlayerID) bool {
	v := cr.minding(state)
	return v != nil && v.judge(who).proven <= -minor
}

// inside reports whether a cell is indoors in this village or in its field.
func (v *village) inside(p sim.Position) bool {
	return slices.Contains(v.indoors(), p)
}

// letsIn reports whether a village that shut a player out lets them step from a to
// b. Whoever is inside may leave.
func (cr *crew) letsIn(g ground, c sim.Creature, a, b sim.Position) bool {
	v := cr.village
	door := v.built[b] == sim.StructureDoor
	if v.inside(a) || !door && !v.inside(b) {
		return true
	}
	if g.rules.Night.Dark(g.view.tick) || c.Food+c.Wood+c.Stone == 0 {
		return false
	}
	// The doors of the storehouse have its floor on one side.
	return slices.Contains(v.shop, b) || slices.ContainsFunc(v.shop, func(p sim.Position) bool { return apart(p, b) == 1 && (p.X == b.X || p.Y == b.Y) })
}

// shutTo returns the cells next to a player that they may not enter.
func (s *Server) shutTo(ses *session) []sim.Position {
	c, ok := s.state.Creatures[ses.creature]
	if !ok {
		return nil
	}
	var out []sim.Position
	for _, cr := range s.crews {
		if !cr.village.zone.contains(c.Position) && !s.nextTo(cr.village.zone, c.Position) {
			continue
		}
		if _, shut := cr.owes(ses.player); !shut {
			continue
		}
		for _, d := range neighbors {
			p := sim.Position{X: c.Position.X + d[0], Y: c.Position.Y + d[1]}
			if !cr.letsIn(s.ground(), c, c.Position, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *Server) nextTo(z zoneJSON, p sim.Position) bool {
	return slices.ContainsFunc(neighbors[:], func(d [2]int32) bool {
		return z.contains(sim.Position{X: p.X + d[0], Y: p.Y + d[1]})
	})
}

// answer drops what a village does not let a player do, and works out what a swap
// comes to. The caller holds s.mu.
func (s *Server) answer(g ground, ses *session) {
	refuse := func(input, why string) {
		ses.refused = append(ses.refused, outcomeJSON{Input: input, Result: why})
	}
	ses.swapped = false
	if ses.move != nil && slices.Contains(s.shutTo(ses), *ses.move) {
		ses.move = nil
		refuse("move", refusedDoor)
	}
	u := ses.store
	if u == nil {
		return
	}
	var cr *crew
	for _, c := range s.crews {
		if c.store.ID == u.Target {
			cr = c
		}
	}
	shut, closed := false, false
	if cr != nil {
		_, shut = cr.owes(ses.player)
		closed = shut || cr.distrusts(g.state, ses.player)
	}
	if u.Swap {
		switch {
		case cr == nil || cr.people == 0 || u.Food != 0 || (u.Wood == 0) == (u.Stone == 0) || max(u.Wood, -u.Wood, u.Stone, -u.Stone) > g.rules.Carry+g.rules.StoneCarry:
			refuse("store", refusedSwap)
			ses.store = nil
		case closed:
			refuse("store", refusedTrade)
			ses.store = nil
		case cr.minding(g.state) == nil:
			refuse("store", refusedShut)
			ses.store = nil
		default:
			paid := *u
			price := cr.asks(cr.markup(g.state, ses.player))
			if u.Wood > 0 || u.Stone > 0 {
				price = cr.pays(g.rules)
			}
			paid.Food = -(u.Stone*price.Stone + u.Wood*price.Wood)
			ses.store, ses.swapped = &paid, true
		}
		return
	}
	if shut && (u.Food < 0 || u.Wood < 0 || u.Stone < 0) {
		here := g.state.Creatures[ses.creature].Position
		for _, p := range cr.awake(g.state) {
			if g.sees(p, here) {
				refuse("store", refusedTake)
				ses.store = nil
				return
			}
		}
	}
}

// stockFor is what a player is told about the villages.
func (s *Server) stockFor(ses *session) []villageJSON {
	out := s.stock()
	for i := range out {
		if i < len(s.crews) {
			out[i].Owed, out[i].Shut = s.crews[i].owes(ses.player)
			cr := *s.crews[i] // as of now, like stock
			cr.look(s.ground())
			out[i].Asks, out[i].Usual, out[i].Pays = cr.asks(cr.markup(s.state, ses.player)), cr.asks(usualMarkup), cr.pays(s.rules)
			out[i].Closed = out[i].Shut || s.crews[i].distrusts(s.state, ses.player)
		}
	}
	return out
}
