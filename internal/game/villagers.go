package game

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Villagers are people the server controls. Each has a session like a player's,
// which nobody can log in to, and every tick decide fills in what a client would
// ask for. The engine cannot tell them from players, so the same rules hold for
// both.
//
// A villager does the first of these that applies: run from danger, go home for
// the night, eat, work. There is no plan beyond the current tick, except for a
// few things they stick to, such as a meal once it has begun.

// firstVillager is the player ID of the first villager. Players count up from 1
// and never get there.
const firstVillager sim.PlayerID = 1 << 32

var villagerNames = []string{"Ada", "Bram", "Cleo", "Dov", "Edda", "Finn"}

const (
	// wary is how near a predator must be before villagers react to it. It is
	// how far predators sense people at night.
	wary = 6
	// dusk is how many ticks before dark villagers want to be at home.
	dusk = 25
	// forage is how many steps a hungry villager goes for a plant.
	forage = 40
)

type villager struct {
	ses     *session
	name    string
	job     string
	village *village
	bed     sim.Position
	house   []sim.Position        // the room the bed is in, with the bed
	indoors map[sim.Position]bool // cells of the village no animal gets to
	rng     *rand.Rand

	eating bool         // a meal goes on until they are full
	tend   sim.Position // the plant they are looking after
	until  sim.Tick     // and until when

	doing, why string
}

// newVillagers gives each of n villagers a bed of the village. Players without a
// bed start in the first ones, so villagers get those after the first house: the
// first of them next door, where a new player sees them. There are none in a
// world without a village, and no more than it has beds.
func newVillagers(n int, v *village, rooms *sim.Rooms, seed uint64) []*villager {
	if v == nil {
		return nil
	}
	indoors := map[sim.Position]bool{}
	for _, cells := range [][]sim.Position{v.beds, v.floors, v.plot} {
		for _, p := range cells {
			indoors[p] = true
		}
	}
	var all []*villager
	for i := range min(n, len(v.beds), len(villagerNames)) {
		bed := v.beds[(i+2)%len(v.beds)]
		all = append(all, &villager{
			ses:  &session{player: firstVillager + sim.PlayerID(i)},
			name: villagerNames[i], job: "farmer", village: v,
			bed: bed, house: rooms.At(bed), indoors: indoors,
			rng: rand.New(rand.NewPCG(seed, uint64(i))),
		})
	}
	return all
}

// gone reports whether the villager has died. Nobody replaces them.
func (v *villager) gone() bool { return v.ses.creature == 0 && v.ses.born > 0 }

// progress is what came of walking somewhere.
type progress int

const (
	lost     progress = iota // there is no way
	arrived                  // already there
	walking                  // took a step
	blocked                  // someone stands in the only way
	besieged                 // a predator is outside
)

func (v *villager) say(doing, why string) { v.doing, v.why = doing, why }

// decide fills in the session's move, feed and plant for this tick.
func (v *villager) decide(g ground) {
	c, ok := g.state.Creatures[v.ses.creature]
	if !ok {
		return
	}
	here, starving := c.Position, c.Energy < g.rules.Full/10
	night, tick := g.rules.Night, g.view.tick
	dark := night.Dark(tick)
	danger := v.danger(g, here, dark)

	// walk takes a step toward the nearest goal and says what came of it. Nobody
	// leaves shelter with a predator about, unless they would starve there.
	walk := func(limit int, goal func(sim.Position) bool) progress {
		next, steps, ok := g.route(here, limit, goal)
		switch {
		case !ok:
			return lost
		case steps == 0:
			return arrived
		case danger && !starving && v.indoors[here] && !v.indoors[next]:
			return besieged
		case g.has(next, viewCreature):
			// An animal that rests against a door would keep them out for good.
			for _, e := range g.in(next) {
				if f := g.meal(here, e.id); f != nil && e.kind == viewCreature && c.Energy < g.rules.Full {
					v.ses.feed = f
				}
			}
			return blocked
		}
		v.ses.move = &next
		return walking
	}

	if danger && !starving && !v.indoors[here] {
		v.say("running for shelter", "a predator is near")
		walk(forage, func(p sim.Position) bool { return v.indoors[p] })
		return
	}

	if night.On() && !(dark && starving) {
		left := int(night.Cycle-night.Length) - int(uint64(tick)%uint64(night.Cycle)) // until dark
		if dark || left <= dusk+forage {
			_, steps, ok := g.route(here, int(g.view.width+g.view.height), func(p sim.Position) bool { return slices.Contains(v.house, p) })
			if dark || ok && left <= dusk+steps {
				v.goHome(walk, dark, v.indoors[here])
				return
			}
		}
	}

	if c.Energy < g.rules.Full*6/10 {
		v.eating = true
	} else if c.Energy >= g.rules.Full {
		v.eating = false
	}
	if v.eating {
		eat := func(f *feedRequest) {
			v.ses.feed, v.ses.grazing = f, f.Target
			why := "hungry"
			if !g.plant(f.Target) {
				why = "hungry, and an animal came close"
			} else if g.cooks(here) {
				why = "hungry, and food by the hearth is cooked"
			}
			v.say("eating", why)
		}
		if f := v.harvest(g, here); f != nil {
			eat(f)
			return
		}
		ripe := func(p sim.Position) bool { return v.ripe(g, p) != 0 }
		for _, goal := range []func(sim.Position) bool{
			func(p sim.Position) bool { return v.indoors[p] && g.cooks(p) && ripe(p) },
			func(p sim.Position) bool { return v.indoors[p] && ripe(p) },
			ripe,
		} {
			switch walk(forage, goal) {
			case lost:
				continue
			case besieged:
				v.say("waiting indoors", "hungry, but a predator is outside")
			case blocked:
				v.say("waiting", "hungry, but someone is in the way")
			case walking:
				v.say("going to eat", "hungry")
			case arrived:
				v.ses.grazing = v.ripe(g, here)
				eat(v.harvest(g, here))
			}
			return
		}
		v.say("looking for food", "hungry, and nothing is ripe")
		// Keep the field going, hungry or not: it is the way out.
	}

	var gaps []sim.Position
	if c.Seeds > 0 {
		for _, p := range v.village.plants {
			if !g.has(p, viewPlant) && !g.has(p, viewCreature) {
				gaps = append(gaps, p)
			}
		}
	}
	if len(gaps) > 0 {
		gap := func(p sim.Position) *sim.Position {
			for _, q := range gaps {
				if to := g.planting(p, c.Seeds, pressRequest{Kind: pressPlant, X: q.X, Y: q.Y}); to != nil {
					return to
				}
			}
			return nil
		}
		switch walk(forage, func(p sim.Position) bool { return v.indoors[p] && gap(p) != nil }) {
		case arrived:
			v.ses.plant = gap(here)
			v.say("planting", "there is a gap in the field")
			return
		case walking:
			v.say("going to plant", "there is a gap in the field")
			return
		case besieged:
			v.say("waiting indoors", "a predator is outside")
			return
		case blocked:
			v.say("waiting", "someone is in the way to the field")
			return
		}
	}

	if tick >= v.until {
		v.tend, v.until = v.village.plants[v.rng.IntN(len(v.village.plants))], tick+sim.Tick(40+v.rng.IntN(60))
	}
	switch walk(forage, func(p sim.Position) bool { return p == v.tend }) {
	case besieged:
		v.say("waiting indoors", "a predator is outside")
	case walking:
		if v.indoors[here] && slices.Contains(v.village.plot, here) {
			v.say("walking the field", "checking on the plants")
		} else {
			v.say("going to the field", "it is day, and there is work")
		}
	case arrived:
		v.say("tending the field", "there is no gap to plant")
	case blocked, lost:
		v.say("waiting", "someone is in the way")
		v.until = tick // look after another plant
	}
	if v.eating {
		v.why = "hungry, but nothing is ripe yet"
	}
}

// goHome walks to the bed, or to any free cell of the house when someone lies
// in it. Whoever is kept out of there spends the night in the field.
func (v *villager) goHome(walk func(int, func(sim.Position) bool) progress, dark, inside bool) {
	const anywhere = 1 << 30
	why := "it is getting dark"
	if dark {
		why = "it is night"
	}
	at := walk(anywhere, func(p sim.Position) bool { return p == v.bed })
	if at == lost || at == blocked {
		at = walk(anywhere, func(p sim.Position) bool { return slices.Contains(v.house, p) })
	}
	switch {
	case at == arrived && dark:
		v.say("sleeping", why)
	case at == arrived:
		v.say("going to bed", why)
	case at == walking:
		v.say("going home", why)
	case at == besieged:
		v.say("staying in the field", why+", and a predator is outside")
	case inside:
		v.say("waiting", why+", and someone is in the way")
	default:
		v.say("looking for shelter", why+", and someone is in the way home")
		walk(anywhere, func(p sim.Position) bool { return v.indoors[p] })
	}
}

// danger reports whether a predator that hunts people is near.
func (v *villager) danger(g ground, here sim.Position, dark bool) bool {
	for _, id := range g.state.CreatureIDs {
		c := g.state.Creatures[id]
		if c.Kind == sim.KindPredator && c.IsAlive() && near(c.Position, here, wary) &&
			(dark || g.rules.sated == 0 || c.Energy < g.rules.sated) {
			return true
		}
	}
	return false
}

// ripe returns the smallest plant within reach of p that fills a whole bite, or
// zero. The smallest is soon used up and sown again, while the others grow on.
func (v *villager) ripe(g ground, p sim.Position) sim.EntityID {
	var best sim.EntityID
	least := int64(math.MaxInt64)
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			for _, e := range g.in(sim.Position{X: p.X + dx, Y: p.Y + dy}) {
				if e.kind != viewPlant {
					continue
				}
				if n := g.state.Plants[e.id].Energy; n >= g.rules.Bite && n < least && g.meal(p, e.id) != nil {
					best, least = e.id, n
				}
			}
		}
	}
	return best
}

// harvest is the next thing to eat for someone at here: an animal they can
// strike, or a bite of the plant they are eating. The last bite takes what it
// grows in this tick too, so nothing is left of it and the cell is free for a
// seed. It is nil when there is neither.
func (v *villager) harvest(g ground, here sim.Position) *feedRequest {
	f := g.food(here, v.ses.grazing)
	if f != nil && !g.plant(f.Target) {
		return f
	}
	if f = g.meal(here, v.ses.grazing); f != nil {
		f.Amount = min(g.state.Plants[f.Target].Energy+g.rules.PlantGrowth, g.rules.Bite)
	}
	return f
}

// describe adds to the view who the villagers are and what they are doing.
func (v *tickView) describe(state sim.WorldState, villagers []*villager) {
	for _, vi := range villagers {
		for id, pos := range v.controlled {
			if state.Creatures[id].Controller != vi.ses.player {
				continue
			}
			about, _ := json.Marshal(struct {
				Name  string `json:"name"`
				Job   string `json:"job"`
				Doing string `json:"doing"`
				Why   string `json:"why"`
			}{vi.name, vi.job, vi.doing, vi.why})
			about[0] = ',' // goes on after the creature's own fields
			c := cellOf(pos, v.width)
			for i := v.cellStart[c]; i < v.cellStart[c+1]; i++ {
				if e := &v.byCell[i]; e.id == id {
					e.exact = append(e.exact[:len(e.exact)-1:len(e.exact)-1], about...)
					e.coarse = append(e.coarse[:len(e.coarse)-1:len(e.coarse)-1], about...)
				}
			}
		}
	}
}
