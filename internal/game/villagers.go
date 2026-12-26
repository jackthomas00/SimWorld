package game

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Villagers are people the server controls. Each has a session like a player's,
// which nobody can log in to, and every tick decide fills in what a client would
// ask for. The engine cannot tell them from players, so the same rules hold for
// both.
//
// A villager does the first of these that applies: run from danger, call out
// a theft, go home for the night, eat, tell others of a theft, go on with a
// trade, bring what they carry to the store, get a tool, do their job. There is no
// plan beyond the current tick, except for a few things they stick to, such as
// the plant they are harvesting.

// firstVillager is the player ID of the first villager. Players count up from 1
// and never get there.
const firstVillager sim.PlayerID = 1 << 32

var villagerNames = []string{"Ada", "Bram", "Cleo", "Dov", "Edda", "Finn", "Gwen", "Hugo", "Iris", "Joss",
	"Kai", "Lena", "Milo", "Nora", "Otto", "Pia", "Quin", "Rosa", "Sven", "Tilda"}

const (
	// wary is how near a predator must be before villagers react to it. It is
	// how far predators sense people at night.
	wary = 6
	// dusk is how many ticks before dark villagers want to be at home.
	dusk = 25
	// forage is how many steps a villager goes for shelter or work.
	forage = 40
	// patience is how many ticks in a row someone may stand in the way before a
	// villager steps aside.
	patience = 2
	// ripeAt is the energy from which farmers harvest a plant. They bring in
	// smaller ones, down to hungryRipeAt, when the store is empty.
	ripeAt       = 16 * EnergyScale
	hungryRipeAt = 4 * EnergyScale
	// enough is how much wood, and how much stone, a village wants in store.
	enough = 300
	// foodWanted is how many days of food, and stoneWanted how much stone, a
	// village that is doing well has. Prices compare the store with them.
	foodWanted, stoneWanted = 3, 100
	// fairPrice is the food a stone is worth where both are as wanted. Six stones
	// then fetch as much food as a person can carry.
	fairPrice = 240
	// fairWood is the same for one wood. A village wants as much of it as of stone.
	fairWood = 40
)

// job is what a villager does with their day.
type job string

const (
	farmer     job = "farmer"
	woodcutter job = "woodcutter"
	quarrier   job = "quarrier"
	trader     job = "trader"
	// keeper minds the store, and players trade with nobody else.
	keeper job = "storekeeper"
)

// crew is the villagers of a village and what they know together: what is in the
// store, and who does what.
type crew struct {
	village  *village
	indoors  map[sim.Position]bool // cells of any village no animal gets to
	all      []*villager
	quarries bool  // whether they know how to break stone
	other    *crew // whom they trade with, if anyone

	road                    int   // steps to the other store, 0 without a way
	foodBought, stoneBought int64 // so far, on their own trips and others'

	store  sim.Structure // as of this tick
	people int           // who are still alive
	days   float64       // how long the food lasts them
	next   sim.Tick      // when to hand out jobs again

	deeds   []*deed  // what players did here, oldest first
	starved []death  // villagers who did
	hush    sim.Tick // until when nobody else remarks on a player
}

type villager struct {
	ses   *session
	crew  *crew
	name  string
	job   job
	bed   sim.Position
	house []sim.Position // the room the bed is in, with the bed
	rng   *rand.Rand

	eating  bool         // a meal goes on until they are full
	hauling bool         // on the way to the store with what they carry
	trip    good         // what they are taking to the other village
	loaded  bool         // whether they have it
	bought  string       // why they carry what they do, after a swap
	target  sim.EntityID // the plant they are harvesting, which is left to them
	gap     sim.Position // the gap they are planting, when sowing
	sowing  bool
	tend    sim.Position // the plant they are looking after
	until   sim.Tick     // and until when
	stuck   int          // ticks in a row in which someone was in the way
	memory

	doing, why string
}

// newCrews gives each village n villagers, and each of those a bed. Players
// without a bed start in the first ones, so villagers get those after the first
// house: the first of them next door, where a new player sees them. A village has
// no more villagers than beds outside that house.
func newCrews(n int, vs villages, rooms *sim.Rooms, seed uint64) []*crew {
	if n <= 0 {
		return nil
	}
	var crews []*crew
	indoors, id := map[sim.Position]bool{}, 0
	for i, v := range vs {
		for _, p := range v.indoors() {
			indoors[p] = true
		}
		cr := &crew{village: v, indoors: indoors, quarries: i > 0 || len(vs) == 1}
		for k := range min(n, len(v.beds)-2, len(villagerNames)/len(villagePlans)) {
			bed := v.beds[k+2]
			cr.all = append(cr.all, &villager{
				ses: &session{player: firstVillager + sim.PlayerID(id)}, crew: cr,
				name: villagerNames[id], job: farmer, bed: bed, house: rooms.At(bed),
				rng: rand.New(rand.NewPCG(seed, uint64(id))),
			})
			id++
		}
		crews = append(crews, cr)
	}
	if len(crews) == 2 {
		crews[0].other, crews[1].other = crews[1], crews[0]
	}
	return crews
}

// dailyFood is about what one person eats in a day, walking a third of it.
func dailyFood(r playRules) int64 {
	cycle := int64(r.Night.Cycle)
	return cycle*r.Upkeep + cycle*r.StepCost/3
}

// planCrews has every crew look into its store, and then hand out jobs knowing
// what is in the others. The caller holds s.mu.
func (s *Server) planCrews(g ground) {
	for _, cr := range s.crews {
		cr.look(g)
	}
	for _, cr := range s.crews {
		cr.plan(g)
	}
}

func (cr *crew) alive() []*villager {
	var alive []*villager
	for _, v := range cr.all {
		if !v.gone() {
			alive = append(alive, v)
		}
	}
	return alive
}

// look takes stock.
func (cr *crew) look(g ground) {
	cr.store, _ = g.structure(cr.village.store)
	cr.people, cr.days = len(cr.alive()), 0
	if need := dailyFood(g.rules) * int64(max(1, cr.people)); need > 0 {
		cr.days = float64(cr.store.Food) / float64(need)
	}
}

// price is how much food the village gives or takes for a stone. It follows from
// what is in the store: the scarcer stone is the more, and the scarcer food is the
// less. Each counts for at most three times and at least a third of what is fair.
func (cr *crew) price() int64 { return cr.priceOf(fairPrice, cr.store.Stone) }

// priceOf is price for a good with a fair price, of which the store holds have.
func (cr *crew) priceOf(fair float64, have int64) int64 {
	scarce := func(have, want float64) float64 { return min(3, max(1./3, want/max(have, 0.01))) }
	return int64(fair * scarce(float64(have), stoneWanted) / scarce(cr.days, foodWanted))
}

// plan now and then hands out the jobs by what the village is short of: the less
// food there is the more farmers, up to what the field has work for. One keeps the store. Someone trades while there is a road, two when
// the village is badly off, and the others bring whatever there is less of.
func (cr *crew) plan(g ground) {
	alive := cr.alive()
	if len(alive) == 0 || g.view.tick < cr.next {
		return
	}
	cr.next = g.view.tick + 100
	if len(alive) > 2 {
		alive[0].job = keeper // the same one for as long as they live
		alive = alive[1:]
	}
	traders := 0
	if cr.other != nil {
		there := cr.other.village.store
		_, steps, ok := g.search(sim.Position{X: cr.village.store.X + 1, Y: cr.village.store.Y}, 1<<30, func(p sim.Position) bool { return near(p, there, 1) }, false)
		if cr.road = 0; ok {
			cr.road, traders = steps, 1
			if cr.days < 1.5 || cr.store.Stone < 10 {
				traders = 2
			}
		}
	}
	traders = min(traders, len(alive)/3)
	farmers := (len(alive)*4 + 9) / 10
	switch {
	case cr.days < 1:
		farmers = len(alive)
	case cr.days < 2:
		farmers = (len(alive)*7 + 9) / 10
	}
	if cr.store.Stone >= g.rules.ToolStone {
		// With tools a few are enough for the whole field, and the others do more
		// for the village by bringing something to sell.
		farmers = min(farmers, len(cr.village.plants)/6+1)
	}
	wood, stone := cr.store.Wood, cr.store.Stone
	if wood < 10 {
		farmers = min(farmers, len(alive)-traders-1) // without wood there are no tools
	}
	if !cr.quarries {
		stone = enough // so nobody goes for it
	}
	for i, v := range alive {
		switch {
		case i >= len(alive)-traders:
			v.job = trader
		case i < farmers || wood >= enough && stone >= enough:
			v.job = farmer
		case wood <= stone:
			v.job = woodcutter
			wood += g.rules.Carry
		default:
			v.job = quarrier
			stone += g.rules.StoneCarry
		}
	}
}

// taken reports whether someone else is harvesting a plant, and sown whether
// someone else is planting a gap.
func (v *villager) taken(id sim.EntityID) bool {
	return slices.ContainsFunc(v.crew.all, func(o *villager) bool { return o != v && !o.gone() && o.target == id })
}

func (v *villager) sown(p sim.Position) bool {
	return slices.ContainsFunc(v.crew.all, func(o *villager) bool { return o != v && !o.gone() && o.sowing && o.gap == p })
}

// stock is what clients are told about the villages. The caller holds s.mu.
func (s *Server) stock() []villageJSON {
	var out []villageJSON
	for i, v := range s.villages {
		st, _ := s.ground().structure(v.store)
		j := villageJSON{Food: st.Food, Wood: st.Wood, Stone: st.Stone}
		if i < len(s.crews) {
			cr := *s.crews[i] // as of now: the crew itself looks before it decides
			cr.look(s.ground())
			j.People, j.Price, j.WoodPrice = cr.people, cr.price(), cr.woodPrice()
			if v := cr.minding(s.state); v != nil {
				j.Keeper = v.ses.creature
			}
			if cr.people > 0 {
				j.Days = int64(cr.days * 10)
			}
		}
		out = append(out, j)
	}
	return out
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
	healing                  // too badly hurt to go out
)

func (v *villager) say(doing, why string) { v.doing, v.why = doing, why }

// turn is one villager deciding about one tick.
type turn struct {
	*villager
	g              ground
	me             sim.Creature
	here           sim.Position
	dark, danger   bool
	starving, hurt bool
}

// decide fills in what the villager's session asks for in this tick.
func (v *villager) decide(g ground) {
	c, ok := g.state.Creatures[v.ses.creature]
	if !ok {
		return
	}
	t := &turn{villager: v, g: g, me: c, here: c.Position, dark: g.rules.Night.Dark(g.view.tick), starving: c.Energy < g.rules.Full/10}
	t.danger = v.danger(g, t.here, t.dark)
	t.hurt = c.Health < g.rules.Health && g.rules.HealAt > 0 && c.Energy >= g.rules.HealAt
	target, sowing := v.target, v.sowing
	v.target, v.sowing, v.asleep = 0, false, false
	switch {
	case t.flee() || t.call() || t.sleep() || t.eat() || t.warn() || t.trade() || t.haul() || t.equip():
	case v.job == keeper && t.keep():
	case (v.job == woodcutter || v.job == quarrier) && t.gather():
	default:
		v.target, v.sowing = target, sowing
		t.farm()
	}
	if v.ses.move == nil {
		return
	}
	if o, taken := g.person(*v.ses.move); taken && o != c.ID {
		v.stuck++
	} else {
		v.stuck = 0
	}
	if v.stuck > patience {
		// Two people who want past each other would stand there for good.
		v.stuck = 0
		for _, i := range v.rng.Perm(len(neighbors)) {
			p := sim.Position{X: t.here.X + neighbors[i][0], Y: t.here.Y + neighbors[i][1]}
			if g.canPass(t.here, p) && !g.has(p, viewCreature) && (v.crew.indoors[p] || !t.danger) {
				v.ses.move = &p
				return
			}
		}
	}
}

// person returns the person in a cell.
func (g ground) person(p sim.Position) (sim.EntityID, bool) {
	for _, e := range g.in(p) {
		if e.kind == viewCreature && g.state.Creatures[e.id].Kind == sim.KindPerson {
			return e.id, true
		}
	}
	return 0, false
}

// walk takes a step toward the nearest goal where nobody stands and says what
// came of it. Nobody leaves shelter hurt or with a predator about, unless they
// would starve there.
func (t *turn) walk(limit int, goal func(sim.Position) bool) progress {
	next, steps, ok := t.g.route(t.here, limit, func(p sim.Position) bool {
		return goal(p) && (p == t.here || !t.g.has(p, viewCreature))
	})
	out := ok && steps > 0 && t.crew.indoors[t.here] && !t.crew.indoors[next] && !t.starving
	switch {
	case !ok:
		return lost
	case steps == 0:
		return arrived
	case out && t.danger:
		return besieged
	case out && t.hurt && !t.dark:
		return healing
	}
	if _, person := t.g.person(next); !person && t.g.has(next, viewCreature) {
		// An animal that rests against a door would keep them out for good.
		for _, e := range t.g.in(next) {
			if f := t.g.meal(t.here, e.id); f != nil && e.kind == viewCreature && t.me.Energy < t.g.rules.Full {
				t.ses.feed = f
			}
		}
		return blocked
	}
	// A person may be about to leave the cell.
	t.ses.move = &next
	return walking
}

// tell says what a villager is doing on their way. It reports whether there is
// a way at all.
func (t *turn) tell(at progress, doing, why string) bool {
	switch at {
	case lost:
		return false
	case besieged:
		t.say("waiting indoors", "a predator is outside")
	case healing:
		t.say("resting", "hurt")
	case blocked:
		t.say("waiting", "someone is in the way")
	default:
		t.say(doing, why)
	}
	return true
}

func (t *turn) flee() bool {
	if !t.danger || t.starving || t.crew.indoors[t.here] {
		return false
	}
	if t.walk(forage, func(p sim.Position) bool { return t.crew.indoors[p] }) == lost {
		return false // too far from any: go on
	}
	t.say("running for shelter", "a predator is near")
	return true
}

// sleep sends the villager home in time for the night and keeps them there.
func (t *turn) sleep() bool {
	night := t.g.rules.Night
	if !night.On() || t.dark && t.starving {
		return false
	}
	left := int(night.Cycle-night.Length) - int(uint64(t.g.view.tick)%uint64(night.Cycle)) // until dark
	if !t.dark {
		if left > dusk+forage+t.crew.road {
			return false
		}
		_, steps, ok := t.g.route(t.here, int(t.g.view.width+t.g.view.height), func(p sim.Position) bool { return slices.Contains(t.house, p) })
		if !ok || left > dusk+steps {
			return false
		}
	}
	if t.crew.watchman(t.g.view.tick) == t.villager {
		if !t.eat() {
			t.watch()
		}
		return true
	}
	t.goHome()
	return true
}

// goHome walks to the bed, or to any free cell of the house when someone lies
// in it. Whoever is kept out of there spends the night in the field.
func (t *turn) goHome() {
	const anywhere = 1 << 30
	why := "it is getting dark"
	if t.dark {
		why = "it is night"
	}
	at := t.walk(anywhere, func(p sim.Position) bool { return p == t.bed })
	if at == lost || at == blocked {
		at = t.walk(anywhere, func(p sim.Position) bool { return slices.Contains(t.house, p) })
	}
	switch {
	case at == arrived && t.dark:
		t.asleep = true
		t.say("sleeping", why)
	case at == arrived:
		t.say("going to bed", why)
	case at == walking:
		t.say("going home", why)
	case at == besieged:
		t.say("staying in the field", why+", and a predator is outside")
	case t.crew.indoors[t.here]:
		t.say("waiting", why+", and someone is in the way")
	default:
		t.say("looking for shelter", why+", and someone is in the way home")
		t.walk(anywhere, func(p sim.Position) bool { return t.crew.indoors[p] })
	}
}

// beside returns the test for cells from which a person reaches p.
func (t *turn) beside(p sim.Position) func(sim.Position) bool {
	return func(q sim.Position) bool { return q != p && near(p, q, 1) && !t.g.cornerClosed(q, p) }
}

// eat is a meal, from below six tenths full until as good as full: what they carry, or
// else from the store. With nothing in either it lets them work in the field,
// whatever their job, since what they harvest is food they carry.
func (t *turn) eat() bool {
	full := t.g.rules.Full
	if t.me.Energy > full-mouthful { // less than a mouthful is missing
		t.eating = false
	} else if t.me.Energy < full*6/10 {
		t.eating = true
	}
	if !t.eating {
		return false
	}
	if f := t.g.food(t.here, 0); f != nil && !t.g.plant(f.Target) {
		t.ses.feed = f
		t.say("eating", "hungry, and an animal came close")
		return true
	}
	if t.me.Food > 0 {
		t.ses.feed = &feedRequest{Target: t.me.ID, Amount: min(t.me.Food, mouthful)}
		t.say("eating", "hungry")
		return true
	}
	if t.loaded && !t.starving {
		return false // on the road, and their food is at home
	}
	if t.crew.store.Food > 0 {
		at := t.walk(forage, t.beside(t.crew.village.store))
		if at == arrived {
			n := min(t.crew.store.Food, full-t.me.Energy, t.g.rules.FoodCarry)
			t.ses.store = &storeRequest{Target: t.crew.store.ID, Food: -n}
			t.crew.store.Food -= n // gone for whoever decides after them
			t.say("taking food from the store", "hungry")
			return true
		}
		if t.tell(at, "going to the store", "hungry") {
			return true
		}
	}
	if t.farm() {
		t.why = "hungry, and the store is empty"
	}
	return true
}

// haul brings a load to the store: full arms, or whatever a farmer holds when
// there is nothing more to harvest.
func (t *turn) haul() bool {
	c, r := t.me, t.g.rules
	if c.Food+c.Wood+c.Stone == 0 {
		t.hauling, t.bought = false, ""
	} else if c.Food >= r.FoodCarry*8/10 || c.Wood >= r.Carry || c.Stone >= r.StoneCarry {
		t.hauling = true
	}
	if !t.hauling {
		return false
	}
	load := "food"
	if c.Wood > 0 {
		load = "wood"
	} else if c.Stone > 0 {
		load = "stone"
	}
	at := t.walk(1<<30, t.beside(t.crew.village.store))
	if at == arrived {
		t.ses.store = &storeRequest{Target: t.crew.store.ID, Food: c.Food, Wood: c.Wood, Stone: c.Stone}
		t.say("filling the store", "brought "+load)
		return true
	}
	why := "the village needs it"
	if t.bought != "" {
		load, why = t.boughtWhat(), t.bought
	}
	return t.tell(at, "carrying "+load+" to the store", why)
}

// good is what villages trade in.
type good string

const (
	noGood    good = ""
	foodGood  good = "food"
	stoneGood good = "stone"
)

// boughtWhat names what a trader brings home.
func (t *turn) boughtWhat() string {
	if t.me.Stone > 0 {
		return "stone"
	}
	return "food"
}

// worth returns what is worth taking to the other village: what fetches more
// there than here, if both can spare it. Nobody sells their last day of food.
func (t *turn) worth() good {
	here, there := t.crew.price(), t.crew.other.price()
	switch {
	case there*4 > here*5 && t.crew.store.Stone >= t.g.rules.StoneCarry && t.crew.other.days > 1:
		return stoneGood
	case here*4 > there*5 && t.crew.days > 1 && t.crew.other.store.Stone >= t.g.rules.StoneCarry:
		return foodGood
	}
	return noGood
}

// trade is a trip to the other village: take a load from the store, swap it there
// at that village's price, and carry home what it brought.
func (t *turn) trade() bool {
	cr, other, r := t.crew, t.crew.other, t.g.rules
	if other == nil {
		t.trip, t.loaded = noGood, false
		return false
	}
	if t.trip == noGood {
		left := int(r.Night.Cycle-r.Night.Length) - int(uint64(t.g.view.tick)%uint64(max(1, r.Night.Cycle)))
		if t.job != trader || t.hauling || cr.road == 0 || t.hurt || r.Night.On() && left < 2*cr.road+dusk+forage {
			return false
		}
		if t.me.Food+t.me.Wood+t.me.Stone > 0 {
			t.hauling = true // empty their hands first
			return false
		}
		if t.trip = t.worth(); t.trip == noGood {
			return false
		}
	}
	home, there := cr.price(), other.price()
	why := fmt.Sprintf("a stone is worth %.1f food there and %.1f at home", float64(there)/EnergyScale, float64(home)/EnergyScale)
	mine, got := t.me.Stone, t.me.Food
	if t.trip == foodGood {
		mine, got = got, mine
	}
	end := func(bought string) bool {
		t.trip, t.loaded, t.bought = noGood, false, bought
		t.hauling = t.me.Food+t.me.Stone > 0
		return t.haul()
	}
	if !t.loaded {
		if mine > 0 {
			t.loaded = true
		} else {
			if t.worth() != t.trip {
				return end("")
			}
			at := t.walk(forage, t.beside(cr.village.store))
			if at == arrived {
				t.ses.store = &storeRequest{Target: cr.store.ID}
				if t.trip == foodGood {
					n := min(r.FoodCarry, cr.store.Food)
					t.ses.store.Food = -n
					cr.store.Food -= n
				} else {
					n := min(r.StoneCarry, cr.store.Stone)
					t.ses.store.Stone = -n
					cr.store.Stone -= n
				}
				t.say("loading "+string(t.trip), why)
				return true
			}
			return t.tell(at, "fetching "+string(t.trip)+" to sell", why)
		}
	}
	if t.loaded && got > 0 {
		return end("swapped in " + other.village.name)
	}
	if mine == 0 {
		return end("")
	}
	at := t.walk(1<<30, t.beside(other.village.store))
	if at != arrived {
		wanted := stoneGood
		if t.trip == stoneGood {
			wanted = foodGood
		}
		return t.tell(at, fmt.Sprintf("going to %s to swap %s for %s", other.village.name, t.trip, wanted), why)
	}
	// As many stones as both sides can pay for and the trader can carry.
	var stones int64
	if t.trip == stoneGood {
		stones = min(mine, min(other.store.Food, r.FoodCarry)/there)
	} else {
		stones = min(mine/there, other.store.Stone, r.StoneCarry)
	}
	if stones == 0 {
		return end(other.village.name + " had nothing to swap")
	}
	food := stones * there
	if t.trip == stoneGood {
		t.ses.store = &storeRequest{Target: other.store.ID, Stone: stones, Food: -food}
		other.store.Stone, other.store.Food = other.store.Stone+stones, other.store.Food-food
		cr.foodBought, other.stoneBought = cr.foodBought+food, other.stoneBought+stones
		t.say("swapping stone for food", fmt.Sprintf("%d stone for %d food", stones, food/EnergyScale))
	} else {
		t.ses.store = &storeRequest{Target: other.store.ID, Stone: -stones, Food: food}
		other.store.Stone, other.store.Food = other.store.Stone-stones, other.store.Food+food
		cr.stoneBought, other.foodBought = cr.stoneBought+stones, other.foodBought+food
		t.say("swapping food for stone", fmt.Sprintf("%d food for %d stone", food/EnergyScale, stones))
	}
	return true
}

// equip gets a tool for whoever works without one, as long as the store has what
// it takes.
func (t *turn) equip() bool {
	r, c, st := t.g.rules, t.me, &t.crew.store
	if r.ToolUses == 0 || c.Tool > 0 || t.job == trader || t.job == keeper {
		return false
	}
	wood, stone := max(0, r.ToolWood-c.Wood), max(0, r.ToolStone-c.Stone)
	if wood+stone == 0 {
		t.ses.craft = true
		t.say("making a tool", "the old one is worn out")
		return true
	}
	if st.Wood < wood || st.Stone < stone {
		return false
	}
	at := t.walk(1<<30, t.beside(t.crew.village.store))
	if at == arrived {
		t.ses.store = &storeRequest{Target: st.ID, Wood: -wood, Stone: -stone}
		st.Wood, st.Stone = st.Wood-wood, st.Stone-stone
		t.say("taking wood and stone for a tool", "the old one is worn out")
		return true
	}
	return t.tell(at, "fetching wood and stone for a tool", "the old one is worn out")
}

// keep is standing at the store for whoever wants to trade.
func (t *turn) keep() bool {
	at := t.walk(1<<30, func(p sim.Position) bool { return p == t.crew.village.counter })
	if at == lost { // someone stands there
		at = t.walk(1<<30, t.beside(t.crew.village.store))
	}
	if at == arrived {
		t.say("minding the store", "anyone may buy and sell here by day")
		return true
	}
	return t.tell(at, "going to the storehouse", "it is time to open")
}

// minding returns who trades for the village now: the keeper, if they are up and
// next to the store.
func (cr *crew) minding(state sim.WorldState) *villager {
	for v, p := range cr.awake(state) {
		if v.job == keeper && near(p, cr.village.store, 1) {
			return v
		}
	}
	return nil
}

// gather brings wood from trees or stone from outcrops. Whoever finds none
// helps in the field.
func (t *turn) gather() bool {
	kind, what := sim.StructureTree, "wood"
	if t.job == quarrier {
		kind, what = sim.StructureOutcrop, "stone"
	}
	reach := func(p sim.Position) *gatherRequest {
		for _, d := range neighbors {
			q := sim.Position{X: p.X + d[0], Y: p.Y + d[1]}
			if st, ok := t.g.structure(q); ok && st.Kind == kind && !t.g.cornerClosed(p, q) {
				return &gatherRequest{Target: st.ID}
			}
		}
		return nil
	}
	why := fmt.Sprintf("the village has %d %s and wants %d", t.held(what), what, enough)
	at := t.walk(forage, func(p sim.Position) bool { return !t.crew.indoors[p] && reach(p) != nil })
	if at == arrived {
		t.ses.gather = reach(t.here)
		doing := "cutting wood"
		if what == "stone" {
			doing = "breaking stone"
		}
		t.say(doing, why)
		return true
	}
	return t.tell(at, "going for "+what, why)
}

func (t *turn) held(what string) int64 {
	if what == "stone" {
		return t.crew.store.Stone
	}
	return t.crew.store.Wood
}

// farm plants gaps in the field and harvests what is ripe. It reports whether
// there was something to do.
func (t *turn) farm() bool {
	v, g := t.crew.village, t.g
	if t.me.Seeds > 0 {
		var gaps []sim.Position
		for _, p := range v.plants {
			if !g.has(p, viewPlant) && !t.sown(p) {
				gaps = append(gaps, p)
			}
		}
		gap := func(p sim.Position) *sim.Position {
			for _, q := range gaps {
				if to := g.planting(p, t.me.Seeds, pressRequest{Kind: pressPlant, X: q.X, Y: q.Y}); to != nil {
					if who, taken := g.person(*to); !taken || who == t.me.ID {
						return to
					}
				}
			}
			return nil
		}
		if len(gaps) > 0 {
			at := t.walk(forage, func(p sim.Position) bool { return t.crew.indoors[p] && gap(p) != nil })
			if at == arrived {
				t.ses.plant = gap(t.here)
				t.gap, t.sowing, t.target = *t.ses.plant, true, 0
				t.say("planting", "there is a gap in the field")
				return true
			}
			if t.tell(at, "going to plant", "there is a gap in the field") {
				t.target = 0
				return true
			}
		}
	}
	t.sowing = false

	// The plant they began with, or else the nearest that is ripe.
	least := int64(ripeAt)
	if t.crew.days < 0.5 {
		least = hungryRipeAt
	}
	crops := map[sim.Position]sim.EntityID{} // what they may harvest
	if _, stands := g.state.Plants[t.target]; !stands {
		t.target = 0
	}
	for _, p := range v.plants {
		if id := g.plantAt(p); id != 0 && (id == t.target || t.target == 0 && g.state.Plants[id].Energy >= least && !t.taken(id)) {
			crops[p] = id
		}
	}
	ripe := func(p sim.Position) sim.EntityID {
		for _, d := range neighbors {
			q := sim.Position{X: p.X + d[0], Y: p.Y + d[1]}
			if id := crops[q]; id != 0 && !g.cornerClosed(p, q) {
				return id
			}
		}
		return 0
	}
	at := lost
	if len(crops) > 0 {
		at = t.walk(forage, func(p sim.Position) bool { return t.crew.indoors[p] && ripe(p) != 0 })
	}
	if at == arrived {
		t.target = ripe(t.here)
		t.ses.gather = &gatherRequest{Target: t.target}
		t.say("harvesting", "the plant is ripe")
		return true
	}
	if t.tell(at, "going to harvest", "a plant is ripe") {
		return true
	}
	t.target = 0

	if t.me.Food > 0 && !t.eating && !t.loaded {
		t.hauling = true
	}
	if t.g.view.tick >= t.until {
		t.tend, t.until = v.plants[t.rng.IntN(len(v.plants))], t.g.view.tick+sim.Tick(40+t.rng.IntN(60))
	}
	at = t.walk(forage, func(p sim.Position) bool { return p == t.tend })
	if at == arrived {
		t.say("tending the field", "nothing is ripe")
	} else if at == lost {
		t.until = 0 // look after another plant
		t.say("waiting", "nothing is ripe")
	} else {
		t.tell(at, "walking the field", "nothing is ripe")
	}
	return false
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

// describe adds to the view who the villagers are and what they are doing.
func (v *tickView) describe(state sim.WorldState, villagers []*villager) {
	for _, vi := range villagers {
		for id, pos := range v.controlled {
			if state.Creatures[id].Controller != vi.ses.player {
				continue
			}
			about, _ := json.Marshal(struct {
				Name  string `json:"name"`
				Job   job    `json:"job"`
				Doing string `json:"doing"`
				Why   string `json:"why"`
				Says  string `json:"says,omitempty"`
			}{vi.name, vi.job, vi.doing, vi.why, vi.says})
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
