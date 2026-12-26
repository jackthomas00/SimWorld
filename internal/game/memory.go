package game

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackthomas00/simworld/internal/sim"
)

// What villagers know about players. A deed is a player taking something from a
// village's store or giving to it. Villagers who see it know of it, and tell
// those they meet. A theft nobody saw is noticed by the next one at the store,
// who can only suspect somebody.
//
// Each villager judges a player by the deeds they know of, so one can be thanked
// at the field and shouted at in the street. None of this is world state: it is
// lost when the server stops.

const (
	// daySight and nightSight are how far villagers see what people do, in
	// cells. By day that is as far as a player sees.
	daySight, nightSight = 7, 3
	// earshot is how near two villagers must be to talk.
	earshot = 2
	// about is how near the store someone must be seen to be suspected later,
	// and aboutFor how many ticks before a theft that still counts.
	about, aboutFor = 4, 150
	// callFor is how long a witness stands and calls out, warnFor how long they
	// look for others to tell, and speakFor how long words can be read.
	callFor, warnFor, speakFor = 10, 80, 20
	// remarkEvery is how long a villager who has told a player what they think
	// of them waits before doing so again, a day, and hushFor how long the others
	// of the village leave it at that.
	remarkEvery, hushFor = 1500, 100
	// forgetAfter is when a deed no longer counts, five days.
	forgetAfter = 7500
	// minor is the food a deed or a debt must be worth for anyone to care, and
	// major what makes a friend or an enemy: about what a person eats in a day.
	// watchFor is how long after a theft someone keeps watch at night, two days.
	watchFor     = 3000
	minor, major = 5 * EnergyScale, 25 * EnergyScale
)

// deed is what a player did at a village's store.
type deed struct {
	by    sim.PlayerID // for the server; a villager knows it only if seen
	tick  sim.Tick
	worth int64  // in food at the village's price, negative when taken
	what  string // "20 food"
	seen  bool   // by any villager
}

// known is one villager's knowledge of a deed.
type known struct {
	from    string       // who told them, empty when they saw or found out themselves
	suspect sim.PlayerID // whom they suspect, when nobody saw it
}

// death is a villager who starved.
type death struct {
	name string
	tick sim.Tick
}

// memory is what a villager remembers and is about to say.
type memory struct {
	knows    map[*deed]known
	about    map[sim.PlayerID]sim.Tick // when each player was last seen near the store
	remarked map[sim.PlayerID]sim.Tick
	news     *deed // what they are telling the others
	calling  sim.Tick
	warning  sim.Tick
	asleep   bool

	says  string
	quiet sim.Tick // when what they say is over
}

func (v *villager) speak(tick sim.Tick, format string, args ...any) {
	v.says, v.quiet = fmt.Sprintf(format, args...), tick+speakFor
}

func (v *villager) pick(lines ...string) string { return lines[v.rng.IntN(len(lines))] }

func playerName(p sim.PlayerID) string { return fmt.Sprintf("P%d", p) }

// sees reports whether someone at a sees what a person at b does. Walls, doors,
// trees and outcrops between them are in the way, water is not.
func (g ground) sees(a, b sim.Position) bool {
	far := int32(daySight)
	if g.rules.Night.Dark(g.view.tick) {
		far = nightSight
	}
	if !near(a, b, far) {
		return false
	}
	// Walk from the lesser cell, so that both see each other or neither does.
	if b.Y < a.Y || b.Y == a.Y && b.X < a.X {
		a, b = b, a
	}
	dx, dy := b.X-a.X, b.Y-a.Y
	n := max(dx, -dx, dy)
	round := func(d, i int32) int32 { // d*i/n to the nearest cell
		return (2*d*i+n+2*n*n)/(2*n) - n
	}
	for i := int32(1); i < n; i++ {
		if st, ok := g.structure(sim.Position{X: a.X + round(dx, i), Y: a.Y + round(dy, i)}); ok {
			switch st.Kind {
			case sim.StructureWall, sim.StructureDoor, sim.StructureTree, sim.StructureOutcrop:
				return false
			}
		}
	}
	return true
}

// awake returns the villagers who can see and talk, with where they are.
func (cr *crew) awake(state sim.WorldState) map[*villager]sim.Position {
	at := map[*villager]sim.Position{}
	for _, v := range cr.all {
		if c, ok := state.Creatures[v.ses.creature]; ok && !v.asleep {
			at[v] = c.Position
		}
	}
	return at
}

// notice is what villagers see, hear and find out in a tick that just ended. The
// caller holds s.mu.
func (s *Server) notice(report sim.TickReport) {
	if len(s.crews) == 0 {
		return
	}
	g, players := s.ground(), map[sim.PlayerID]sim.Position{}
	byPlayer := map[sim.PlayerID]*session{}
	for _, ses := range s.sessions {
		if c, ok := g.state.Creatures[ses.creature]; ok {
			players[ses.player], byPlayer[ses.player] = c.Position, ses
		}
	}
	for _, cr := range s.crews {
		at := cr.awake(g.state)
		cr.recall(g.view.tick)
		for _, o := range report.Store {
			st, ok := g.state.Structures[o.Input.Intent.StoreID]
			pos, playing := players[o.Input.Player]
			if ok && playing && !byPlayer[o.Input.Player].swapped && o.Succeeded() && st.Position == cr.village.store {
				witnesses := cr.witness(g, at, o.Input.Player, pos, o.Input.Intent)
				for i := range byPlayer[o.Input.Player].outcomes {
					if out := &byPlayer[o.Input.Player].outcomes[i]; out.Input == "store" {
						out.Seen = witnesses
					}
				}
			}
		}
		cr.findOut(g, at)
		cr.talk(g, at)
		cr.meet(g, at, players)
	}
}

// recall forgets old deeds, ends what was being said and remembers who starved.
func (cr *crew) recall(tick sim.Tick) {
	cr.deeds = slices.DeleteFunc(cr.deeds, func(d *deed) bool {
		old := tick > d.tick+forgetAfter
		for _, v := range cr.all {
			if old {
				delete(v.knows, d)
			}
		}
		return old
	})
	for _, v := range cr.all {
		if tick >= v.quiet {
			v.says = ""
		}
		if v.ses.died == "hunger" {
			cr.starved = append(cr.starved, death{v.name, tick})
		}
	}
}

// witness records a deed and has those who see it react. It returns their names.
func (cr *crew) witness(g ground, at map[*villager]sim.Position, by sim.PlayerID, pos sim.Position, did sim.StoreIntent) string {
	price := cr.price()
	d := &deed{by: by, tick: g.view.tick, worth: did.Food + did.Stone*price + did.Wood*cr.woodPrice()}
	var parts []string
	for _, p := range []struct {
		n    int64
		name string
	}{{did.Food / EnergyScale, "food"}, {did.Wood, "wood"}, {did.Stone, "stone"}} {
		if p.n != 0 && p.n < 0 == (d.worth < 0) {
			parts = append(parts, fmt.Sprintf("%d %s", max(p.n, -p.n), p.name))
		}
	}
	d.what = strings.Join(parts, " and ")
	var names []string
	for _, v := range cr.all {
		if p, ok := at[v]; ok && g.sees(p, pos) {
			names = append(names, v.name)
			if d.what != "" {
				v.learn(d, known{})
			}
		}
	}
	d.seen = len(names) > 0
	if d.what == "" {
		return strings.Join(names, ", ")
	}
	cr.deeds = append(cr.deeds, d)
	var saw []*villager
	for _, v := range cr.all {
		if _, knows := v.knows[d]; knows {
			saw = append(saw, v)
		}
	}
	// The nearest speaks for all of them.
	slices.SortStableFunc(saw, func(a, b *villager) int { return int(apart(at[a], pos) - apart(at[b], pos)) })
	for i, v := range saw {
		v.react(g, d, i)
	}
	if k := cr.minding(g.state); k != nil && d.worth > 0 && slices.Contains(saw, k) {
		// The keeper keeps count: what is handed over to them everyone hears of.
		for _, v := range cr.all {
			if _, knows := v.knows[d]; !knows {
				v.learn(d, known{from: k.name})
			}
		}
	}
	return strings.Join(names, ", ")
}

// apart is how many steps two cells are from each other.
func apart(a, b sim.Position) int32 { return max(a.X-b.X, b.X-a.X, a.Y-b.Y, b.Y-a.Y) }

func (v *villager) learn(d *deed, k known) {
	if v.knows == nil {
		v.knows = map[*deed]known{}
	}
	v.knows[d] = k
}

// react is what a witness says and does about a deed. Of several, the first does
// the talking and goes to tell others, the next two add a word, and the rest only
// stop and look.
func (v *villager) react(g ground, d *deed, nth int) {
	tick, owed := g.view.tick, -v.judge(d.by).worth
	paying := d.worth > 0 && owed+d.worth >= minor // for what they took
	v.remark(d.by, tick)
	if nth > 0 {
		theft := d.worth <= -minor && owed >= minor
		if theft {
			v.news, v.calling, v.warning = d, tick+callFor, tick+callFor
		}
		if nth <= 2 {
			switch {
			case theft:
				v.speak(tick, "%s", [...]string{"Thief!", "Put it back!"}[nth-1])
			case d.worth >= minor && !paying:
				v.speak(tick, "%s", [...]string{"Thank you!", "How kind!"}[nth-1])
			}
		}
		return
	}
	switch {
	case d.worth > 0 && owed >= minor:
		v.speak(tick, "That is a start. You still owe us %d food.", max(1, owed/EnergyScale))
	case paying:
		v.speak(tick, "That makes up for it. Do not do it again.")
	case d.worth >= minor && v.crew.days < 1:
		v.speak(tick, "Thank you! We had almost nothing left.")
	case d.worth >= minor:
		v.speak(tick, "Thank you for the %s!", d.what)
	case d.worth > -minor:
		// Too little to talk about.
	case owed < minor:
		v.speak(tick, "Take it. You have earned it.")
	default:
		switch {
		case v.crew.days < 1:
			v.speak(tick, "Thief! We have hardly any food left!")
		case owed >= major:
			v.speak(tick, "Thief! Get away from our store!")
		default:
			v.speak(tick, "Hey! The %s is ours!", d.what)
		}
		v.news, v.calling, v.warning = d, tick+callFor, tick+warnFor
	}
}

// findOut has villagers at the store notice what went missing unseen.
func (cr *crew) findOut(g ground, at map[*villager]sim.Position) {
	for _, d := range cr.deeds {
		if d.seen || d.worth > -minor || slices.ContainsFunc(cr.all, func(v *villager) bool { _, ok := v.knows[d]; return ok }) {
			continue
		}
		for _, v := range cr.all {
			if p, ok := at[v]; ok && near(p, cr.village.store, 1) {
				v.learn(d, known{suspect: v.suspect(d)})
				v.speak(g.view.tick, "There is %s missing!", d.what)
				v.news, v.calling, v.warning = d, g.view.tick+callFor, g.view.tick+warnFor
				break
			}
		}
	}
}

// suspect is the player a villager saw near the store last, if that was not long
// before the theft or after it.
func (v *villager) suspect(d *deed) sim.PlayerID {
	var who sim.PlayerID
	last := sim.Tick(0)
	for p, seen := range v.about {
		if seen+aboutFor >= d.tick && (who == 0 || seen > last || seen == last && p < who) {
			who, last = p, seen
		}
	}
	return who
}

// talk passes on what villagers know between those who stand together.
func (cr *crew) talk(g ground, at map[*villager]sim.Position) {
	if len(cr.deeds) == 0 {
		return
	}
	for _, v := range cr.all {
		p, ok := at[v]
		if !ok || len(v.knows) == 0 {
			continue
		}
		for _, o := range cr.all {
			q, ok := at[o]
			if !ok || o == v || !near(p, q, earshot) || !g.sees(p, q) {
				continue
			}
			var latest *deed
			for _, d := range cr.deeds {
				if _, mine := v.knows[d]; !mine {
					continue
				}
				if _, theirs := o.knows[d]; !theirs {
					o.learn(d, known{from: v.name, suspect: o.suspect(d)})
					if d.worth <= -minor || d.worth >= minor {
						latest = d
					}
				}
			}
			// What they are calling out may still be on their lips.
			if latest != nil && v.says == "" {
				v.speak(g.view.tick, "%s, %s.", o.name, latest.tell())
			}
		}
	}
}

// tell is a deed as villagers speak of it.
func (d *deed) tell() string {
	switch {
	case !d.seen:
		return "there is " + d.what + " missing"
	case d.worth < 0:
		return playerName(d.by) + " took " + d.what
	}
	return playerName(d.by) + " gave us " + d.what
}

// opinion is what a villager thinks of a player: what they brought less one and a
// half times what they took, so that bringing it back is not enough, in food, as far as the villager knows, and why.
type opinion struct {
	worth  int64
	proven int64    // worth without suspicions
	good   string   // the latest reason to like them
	bad    string   // and to dislike them
	stolen sim.Tick // when they first took something
	unsure bool     // the latest reason to dislike them is only a suspicion
}

func (v *villager) judge(who sim.PlayerID) opinion {
	var o opinion
	for _, d := range v.crew.deeds {
		k, ok := v.knows[d]
		if !ok || d.seen && d.by != who || !d.seen && k.suspect != who {
			continue
		}
		worth, verb, saw, why := d.worth, "gave", "give", &o.good
		if worth < 0 {
			verb, saw, why, o.unsure = "took", "take", &o.bad, !d.seen
			worth = worth * 3 / 2
			if o.stolen == 0 {
				o.stolen = d.tick
			}
		}
		switch {
		case !d.seen && worth > 0:
			continue // a gift nobody saw earns no thanks
		case !d.seen:
			worth /= 3
			*why = "suspects you: " + d.what + " went missing"
		case k.from == "":
			*why = "saw you " + saw + " " + d.what
		default:
			*why = "heard from " + k.from + " that you " + verb + " " + d.what
		}
		o.worth += worth
		if d.seen {
			o.proven += worth
		}
	}
	return o
}

// feels is an opinion in steps from -2, an enemy, to 2, a friend.
func (o opinion) feels() int {
	switch {
	case o.worth <= -major:
		return -2
	case o.worth <= -minor:
		return -1
	case o.worth >= major:
		return 2
	case o.worth >= minor:
		return 1
	}
	return 0
}

func (v *villager) remark(who sim.PlayerID, tick sim.Tick) {
	if v.remarked == nil {
		v.remarked = map[sim.PlayerID]sim.Tick{}
	}
	v.remarked[who] = tick
	v.crew.hush = tick + hushFor
}

// meet has villagers remember who is near the store, and tell a player close by
// what they think of them, one at a time.
func (cr *crew) meet(g ground, at map[*villager]sim.Position, players map[sim.PlayerID]sim.Position) {
	tick := g.view.tick
	for who, pos := range players {
		atStore := near(pos, cr.village.store, about)
		for _, v := range cr.all {
			p, ok := at[v]
			if !ok || !near(p, pos, daySight) || !g.sees(p, pos) {
				continue
			}
			if atStore {
				if v.about == nil {
					v.about = map[sim.PlayerID]sim.Tick{}
				}
				v.about[who] = tick
			}
			last, before := v.remarked[who]
			if len(v.knows) == 0 || tick < cr.hush || v.says != "" || !near(p, pos, 4) || before && tick < last+remarkEvery {
				continue
			}
			o := v.judge(who)
			var dead []string
			for _, d := range cr.starved {
				if o.stolen > 0 && d.tick >= o.stolen && d.tick <= o.stolen+forgetAfter {
					dead = append(dead, d.name)
				}
			}
			switch f := o.feels(); {
			case f == 0:
				continue
			case f < 0 && o.unsure:
				v.speak(tick, "Things go missing when you are about.")
			case f < 0 && len(dead) == 1:
				v.speak(tick, "You stole from us, and %s starved.", dead[0])
			case f < 0 && len(dead) > 1:
				v.speak(tick, "You stole from us, and %d of us starved.", len(dead))
			case f == -2:
				v.speak(tick, "%s", v.pick("Keep away from us, thief.", "You are not welcome here.", "We go hungry because of you."))
			case f == -1:
				v.speak(tick, "%s", v.pick("I know what you took.", "Keep your hands off our store.", "I have my eye on you."))
			case f == 2:
				v.speak(tick, "%s", v.pick("Good to see you, friend!", "You are always welcome here.", "We eat because of you."))
			default:
				v.speak(tick, "%s", v.pick("Hello! Thank you for your help.", "You have been good to us."))
			}
			v.remark(who, tick)
		}
	}
}

// call has a witness stand still and call out.
func (t *turn) call() bool {
	if t.news == nil || t.g.view.tick >= t.calling || t.starving || t.danger && !t.crew.indoors[t.here] {
		return false
	}
	doing := "calling out"
	if t.says == "" {
		doing = "staring"
	}
	t.say(doing, t.news.tell())
	return true
}

// warn sends a witness to the nearest villager who has not heard.
func (t *turn) warn() bool {
	if t.news == nil || t.g.view.tick >= t.warning || t.starving {
		t.news = nil
		return false
	}
	var others []sim.Position
	for v, p := range t.crew.awake(t.g.state) {
		if _, knows := v.knows[t.news]; !knows && v != t.villager {
			others = append(others, p)
		}
	}
	at := lost
	if len(others) > 0 {
		at = t.walk(forage, func(p sim.Position) bool {
			return slices.ContainsFunc(others, func(o sim.Position) bool { return near(p, o, 1) })
		})
	}
	if at != walking && at != blocked {
		t.news = nil // nobody to tell, or no way to them
		return false
	}
	t.say("running to tell the others", t.news.tell())
	return true
}

// watchman is who stays up at night because the village knows of a theft, or nil.
func (cr *crew) watchman(tick sim.Tick) *villager {
	robbed := slices.ContainsFunc(cr.deeds, func(d *deed) bool {
		return d.worth <= -minor && tick <= d.tick+watchFor &&
			slices.ContainsFunc(cr.all, func(v *villager) bool { _, ok := v.knows[d]; return ok && !v.gone() })
	})
	if !robbed {
		return nil
	}
	for _, v := range cr.all {
		if !v.gone() && v.job != trader && v.job != keeper {
			return v
		}
	}
	return nil
}

// watch walks between the storehouse and the field through the night.
func (t *turn) watch() {
	floor := slices.Concat(t.crew.village.shop, t.crew.village.plot)
	if t.here == t.tend || !slices.Contains(floor, t.tend) {
		t.tend = floor[t.rng.IntN(len(floor))]
	}
	if t.walk(forage, func(p sim.Position) bool { return p == t.tend }) != walking {
		t.tend = floor[t.rng.IntN(len(floor))]
	}
	t.say("keeping watch", "the store was robbed")
}

// mindJSON is what a villager in a player's window makes of that player.
type mindJSON struct {
	ID sim.EntityID `json:"id"`
	// Sees is whether they see what the player does.
	Sees bool `json:"sees,omitempty"`
	// Feels goes from -2, an enemy, to 2, a friend, and Why is the reason.
	Feels int    `json:"feels,omitempty"`
	Why   string `json:"why,omitempty"`
}

// minds is what the villagers around a player make of them. The caller holds
// s.mu.
func (s *Server) minds(ses *session) []mindJSON {
	c, ok := s.state.Creatures[ses.creature]
	if !ok {
		return nil
	}
	var out []mindJSON
	g := s.ground()
	for _, v := range s.villagers {
		o, ok := s.state.Creatures[v.ses.creature]
		if !ok || s.opts.ViewRadius >= 0 && !near(c.Position, o.Position, int32(s.opts.ViewRadius)) {
			continue
		}
		m := mindJSON{ID: o.ID, Sees: !v.asleep && g.sees(o.Position, c.Position)}
		if about := v.judge(ses.player); about.feels() != 0 {
			if m.Feels, m.Why = about.feels(), about.good; m.Feels < 0 {
				m.Why = about.bad
			}
		}
		if m.Sees || m.Feels != 0 {
			out = append(out, m)
		}
	}
	return out
}
