package game

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// thief is a player in the first village, and the villagers around them.
type thief struct {
	*harness
	ses *session
	cr  *crew
}

func newThief(t *testing.T) *thief {
	t.Helper()
	w, err := DefaultWorld(3, 96)
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, w, Options{Villagers: 10, IdleTicks: 1 << 30, CheckpointEvery: 1 << 30, SyncEvery: 1 << 30})
	j := h.join()
	h.tick(2)
	return &thief{h, h.s.sessions[j.Token], h.s.crews[0]}
}

// at is where somebody is.
func (h *thief) at(ses *session) sim.Position {
	return h.s.state.Creatures[ses.creature].Position
}

// toStore walks the player to the village's store.
func (h *thief) toStore() {
	h.t.Helper()
	for range 200 {
		g := h.s.ground()
		next, steps, ok := g.route(h.at(h.ses), 1<<30, func(p sim.Position) bool {
			return p != h.cr.village.store && near(p, h.cr.village.store, 1)
		})
		if !ok {
			h.t.Fatal("no way to the store")
		}
		if steps == 0 {
			return
		}
		h.ses.move = &next
		h.tick(1)
	}
	h.t.Fatal("never got to the store")
}

// use puts food into the store, or takes it out, and returns who saw it.
func (h *thief) use(food int64) string {
	h.t.Helper()
	h.ses.store = &storeRequest{Target: h.cr.store.ID, Food: food}
	h.tick(1)
	for _, o := range h.ses.outcomes {
		if o.Input == "store" {
			if !o.Accepted {
				h.t.Fatalf("store: %s", o.Result)
			}
			return o.Seen
		}
	}
	h.t.Fatal("the store was not used")
	return ""
}

func TestVillagersSee(t *testing.T) {
	w, plan := villageWorld(t, 3)
	state := w.State()
	pr := newPlayRules(sim.DefaultRules(), sim.DefaultBehaviorRules())
	g := ground{view: newTickView(pr, w.Config(), state, sim.StateHash{}), state: state, rules: pr, villages: villages{plan}}
	for _, a := range plan.plot {
		for _, b := range append(plan.beds, plan.plot...) {
			if g.sees(a, b) != g.sees(b, a) {
				t.Fatalf("%v and %v do not see each other alike", a, b)
			}
		}
		for _, bed := range plan.beds {
			if g.sees(bed, a) {
				t.Fatalf("%v is seen from the bed at %v, through walls", a, bed)
			}
		}
	}
	from, to := at(plan.zone.X+3, plan.store.Y), at(plan.zone.X+9, plan.store.Y)
	if !g.sees(from, to) {
		t.Error("nobody sees along the open middle of the field")
	}
	if g.rules.Night = (sim.NightRules{Cycle: 2, Length: 2, PredatorSense: 1}); g.sees(from, to) {
		t.Error("they see as far at night")
	}
}

// A theft that is seen makes the witness call out, and the news spreads. Bringing
// back more than was taken makes up for it.
func TestAThiefIsSeen(t *testing.T) {
	h := newThief(t)
	h.toStore()
	load := h.s.rules.FoodCarry
	seen := ""
	for i := 0; i < 600 && seen == ""; i++ {
		watched := false
		for _, m := range h.s.minds(h.ses) {
			watched = watched || m.Sees
		}
		if !watched {
			h.tick(1)
			continue
		}
		h.toStore()
		h.cr.deeds = nil
		seen = h.use(-(load - h.s.state.Creatures[h.ses.creature].Food))
	}
	if seen == "" {
		t.Fatal("nobody ever looked")
	}
	var witness *villager
	for _, v := range h.cr.all {
		if strings.HasPrefix(seen, v.name) {
			witness = v
		}
	}
	if o := witness.judge(h.ses.player); o.feels() >= 0 || !strings.Contains(o.bad, "saw you take") {
		t.Fatalf("%s thinks %+v", witness.name, o)
	}
	if witness.says == "" {
		t.Errorf("%s says nothing", witness.name)
	}
	know := func() (n int) {
		for _, v := range h.cr.all {
			if v.judge(h.ses.player).feels() < 0 {
				n++
			}
		}
		return n
	}
	for _, v := range h.cr.all { // by day the whole field sees it: leave one
		if v != witness {
			v.knows, v.news = nil, nil
		}
	}
	before := know()
	h.tick(400)
	if after := know(); after <= before {
		t.Errorf("%d knew at once and %d after 400 ticks", before, after)
	}
	if other := h.s.crews[1].all[0].judge(h.ses.player); other.feels() != 0 {
		t.Errorf("the other village thinks %+v", other)
	}
	h.cr.deeds = append(h.cr.deeds, &deed{by: h.ses.player, tick: h.s.frameTick, worth: 3 * load, what: "60 food", seen: true})
	witness.learn(h.cr.deeds[len(h.cr.deeds)-1], known{})
	if f := witness.judge(h.ses.player).feels(); f <= 0 {
		t.Errorf("after a gift %s feels %d", witness.name, f)
	}
	h.tick(forgetAfter / 10)
	h.s.state.Tick, h.s.view.tick = h.s.state.Tick+forgetAfter, h.s.view.tick+forgetAfter
	h.cr.recall(h.s.view.tick)
	if len(h.cr.deeds) != 0 || len(witness.knows) != 0 {
		t.Error("old deeds are not forgotten")
	}
}

// What nobody sees is found out later, and falls on whoever was about.
func TestAThiefIsSuspected(t *testing.T) {
	h := newThief(t)
	h.toStore()
	for _, v := range h.cr.all { // as at night
		v.asleep, v.about = true, nil
	}
	d := &deed{by: h.ses.player, tick: h.s.frameTick, worth: -h.s.rules.FoodCarry, what: "20 food"}
	h.cr.deeds = append(h.cr.deeds, d)
	v := h.cr.all[0]
	v.about = map[sim.PlayerID]sim.Tick{h.ses.player: h.s.frameTick}
	g := h.s.ground()
	h.cr.findOut(g, map[*villager]sim.Position{v: {X: h.cr.village.store.X + 1, Y: h.cr.village.store.Y}})
	if o := v.judge(h.ses.player); o.feels() != -1 || !o.unsure {
		t.Errorf("%s, who saw the player about, thinks %+v", v.name, o)
	}
	if v.news != d || !strings.Contains(v.says, "missing") {
		t.Errorf("%s says %q", v.name, v.says)
	}
	stranger := h.cr.all[1]
	stranger.learn(d, known{from: v.name, suspect: stranger.suspect(d)})
	if o := stranger.judge(h.ses.player); o.feels() != 0 {
		t.Errorf("%s, who saw nobody, thinks %+v", stranger.name, o)
	}
}

// Deeds are counted at the village's price, so a fair swap is no theft.
func TestAFairSwapIsNoTheft(t *testing.T) {
	h := newThief(t)
	pos := sim.Position{X: h.cr.village.store.X + 1, Y: h.cr.village.store.Y}
	v := h.cr.all[0]
	price := h.cr.price()
	seen := h.cr.witness(h.s.ground(), map[*villager]sim.Position{v: pos}, h.ses.player, pos, sim.StoreIntent{Stone: 2, Food: -2 * price})
	if seen != v.name {
		t.Fatalf("seen by %q", seen)
	}
	if o := v.judge(h.ses.player); o.worth != 0 {
		t.Errorf("a swap at %d is worth %+v", price, o)
	}
	if v.news != nil {
		t.Error("a swap is news")
	}
	if fmt.Sprint(v.judge(h.ses.player).feels()) != "0" {
		t.Error("a swap changes what they feel")
	}
}

// Nobody watches the store at night until it has been robbed. After that someone
// walks between the field and the store, and sees a thief there part of the time.
func TestARobbedVillageKeepsWatch(t *testing.T) {
	for _, robbed := range []bool{false, true} {
		h := newThief(t)
		if robbed {
			d := &deed{by: h.ses.player, tick: h.s.frameTick, worth: -h.s.rules.FoodCarry, what: "20 food", seen: true}
			h.cr.deeds = append(h.cr.deeds, d)
			h.cr.all[0].learn(d, known{})
		}
		night := h.s.rules.Night
		dark, seen := 0, 0
		beside := sim.Position{X: h.cr.village.store.X + 1, Y: h.cr.village.store.Y}
		for int(h.s.frameTick) < int(night.Cycle)-1 {
			h.tick(1)
			if !night.Dark(h.s.frameTick) {
				continue
			}
			dark++
			for _, p := range h.cr.awake(h.s.state) {
				if h.s.ground().sees(p, beside) {
					seen++
					break
				}
			}
		}
		t.Logf("robbed %v: the store is watched for %d of %d ticks of the night", robbed, seen, dark)
		if !robbed && seen > dark/10 || robbed && (seen < dark/10 || seen > dark*9/10) {
			t.Error("not as it should be")
		}
	}
}

// Whoever brings something is thanked, and a thief who brings a little is told
// what they still owe.
func TestAGiftIsNoticed(t *testing.T) {
	h := newThief(t)
	pos := sim.Position{X: h.cr.village.store.X + 1, Y: h.cr.village.store.Y}
	v := h.cr.all[0]
	at := map[*villager]sim.Position{v: pos}
	give := func(food int64) string {
		h.cr.witness(h.s.ground(), at, h.ses.player, pos, sim.StoreIntent{Food: food})
		return v.says
	}
	if says := give(20 * EnergyScale); !strings.HasPrefix(says, "Thank you") || v.judge(h.ses.player).feels() != 1 {
		t.Errorf("%q for a gift", says)
	}
	if says := give(-10 * EnergyScale); !strings.Contains(says, "earned it") || v.news != nil {
		t.Errorf("%q for taking back half", says)
	}
	if says := give(-40 * EnergyScale); !strings.Contains(says, "Thief") && !strings.Contains(says, "ours") {
		t.Errorf("%q for a theft", says)
	}
	if says := give(10 * EnergyScale); !strings.Contains(says, "still owe us 45 food") {
		t.Errorf("%q for bringing back some", says)
	}
}
