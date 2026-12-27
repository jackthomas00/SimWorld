package game

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// rob has every villager know that the player took food.
func (h *thief) rob(food int64) {
	d := &deed{by: h.ses.player, tick: h.s.frameTick, worth: -food, what: "food", seen: true}
	h.cr.deeds = append(h.cr.deeds, d)
	for _, v := range h.cr.all {
		v.learn(d, known{})
	}
}

// carry gives the player's person things out of nowhere.
func (h *thief) carry(change func(*sim.Creature)) {
	h.t.Helper()
	cp, err := h.s.world.Checkpoint()
	if err != nil {
		h.t.Fatal(err)
	}
	c := cp.State.Creatures[h.ses.creature]
	change(&c)
	cp.State.Creatures[h.ses.creature] = c
	w, err := sim.Restore(cp)
	if err != nil {
		h.t.Fatal(err)
	}
	h.s.world, h.s.state = w, w.State()
}

// ask sends one store request and returns what became of it.
func (h *thief) ask(r storeRequest) outcomeJSON {
	h.t.Helper()
	r.Target = h.cr.store.ID
	h.ses.store = &r
	h.tick(1)
	for _, o := range h.ses.outcomes {
		if o.Input == "store" {
			return o
		}
	}
	h.t.Fatal("no answer from the store")
	return outcomeJSON{}
}

// Bringing back just what was taken earns no thanks and does not settle it.
func TestReturningLootIsNoGift(t *testing.T) {
	h := newThief(t)
	pos := sim.Position{X: h.cr.village.store.X + 1, Y: h.cr.village.store.Y}
	v := h.cr.all[0]
	do := func(food int64) string {
		h.cr.witness(h.s.ground(), map[*villager]sim.Position{v: pos}, h.ses.player, pos, sim.StoreIntent{Food: food * EnergyScale})
		return v.says
	}
	do(-20)
	if says := do(20); strings.Contains(says, "Thank") || !strings.Contains(says, "still owe us 10") || v.judge(h.ses.player).feels() != -1 {
		t.Errorf("%q and %d for bringing back the same", says, v.judge(h.ses.player).feels())
	}
	if says := do(10); !strings.Contains(says, "makes up for it") || v.judge(h.ses.player).feels() != 0 {
		t.Errorf("%q and %d for the rest", says, v.judge(h.ses.player).feels())
	}
	if says := do(10); !strings.HasPrefix(says, "Thank you") {
		t.Errorf("%q for a gift after that", says)
	}
}

// A sale moves goods both ways at the village's price and is held against nobody.
func TestTradeAtTheStore(t *testing.T) {
	h := newThief(t)
	h.toStore()
	h.carry(func(c *sim.Creature) { c.Stone, c.Food = 2, 0 })
	price, before := h.s.crews[0].price(), len(h.cr.deeds)
	if o := h.ask(storeRequest{Stone: 2, Swap: true}); !o.Accepted {
		t.Fatalf("sale refused: %s", o.Result)
	}
	c := h.s.state.Creatures[h.ses.creature]
	if c.Stone != 0 || c.Food < price || len(h.cr.deeds) != before { // the price may have moved a little
		t.Errorf("%d stone and %d food after selling 2 at %d, and %d deeds", c.Stone, c.Food, price, len(h.cr.deeds)-before)
	}
	if o := h.ask(storeRequest{Wood: -1, Swap: true}); !o.Accepted {
		t.Errorf("wood not sold: %s", o.Result)
	}
	if got := h.s.state.Creatures[h.ses.creature]; got.Wood != 1 || got.Food >= c.Food {
		t.Errorf("%d wood for %d food", got.Wood, c.Food-got.Food)
	}
	if o := h.ask(storeRequest{Wood: -1, Food: 5, Swap: true}); o.Accepted {
		t.Error("a player named their own price")
	}
}

// The keeper asks less of those they like, and nobody gains by buying a load and
// selling it back.
func TestFriendsPayLess(t *testing.T) {
	h := newThief(t)
	h.toStore()
	h.tick(30)
	k := h.cr.minding(h.s.state)
	if k == nil {
		t.Fatal("no keeper")
	}
	last := h.s.stockFor(h.ses)[0].Asks
	for _, gift := range []int64{10, 20} { // liked, and then trusted
		d := &deed{by: h.ses.player, tick: h.s.frameTick, worth: gift * EnergyScale, what: "food", seen: true}
		h.cr.deeds = append(h.cr.deeds, d)
		k.learn(d, known{})
		now := h.s.stockFor(h.ses)[0]
		if now.Asks.Stone >= last.Stone || now.Asks.Wood >= last.Wood || now.Asks.Stone >= now.Usual.Stone {
			t.Errorf("after %d food they ask %+v, before %+v", gift, now.Asks, last)
		}
		last = now.Asks
	}
	h.carry(func(c *sim.Creature) { c.Food = h.s.rules.FoodCarry })
	want := h.s.stockFor(h.ses)[0].Asks.Stone
	if o := h.ask(storeRequest{Stone: -1, Swap: true}); !o.Accepted {
		t.Fatalf("refused: %s", o.Result)
	}
	paid := h.s.rules.FoodCarry - h.s.state.Creatures[h.ses.creature].Food
	if paid < want*9/10 || paid > want*11/10 { // the store may have changed since
		t.Errorf("paid %d for a stone at %d", paid, want)
	}

	cr := *h.cr
	r := h.s.rules
	for stone := int64(10); stone < 500; stone += 7 {
		for food := int64(50); food < 1500; food += 90 {
			cr.store.Stone, cr.store.Food = stone, food*EnergyScale
			need := float64(dailyFood(r) * int64(cr.people))
			cr.days = float64(cr.store.Food) / need
			spent, n := int64(0), int64(0)
			for ; n < r.StoneCarry; n++ {
				p := cr.asks(110).Stone
				if spent+p > r.FoodCarry {
					break
				}
				spent, cr.store.Stone, cr.store.Food = spent+p, cr.store.Stone-1, cr.store.Food+p
				cr.days = float64(cr.store.Food) / need
			}
			if got := n * cr.pays(r).Stone; got > spent {
				t.Fatalf("with %d stone and %d food in store: bought %d for %d and sold them for %d", stone, food, n, spent, got)
			}
		}
	}
}

// Players trade with the storekeeper, so by night, or with nobody there, the shop
// is shut. The chest is still there for whoever reaches into it.
func TestNoKeeperNoTrade(t *testing.T) {
	h := newThief(t)
	h.toStore()
	h.tick(30)
	k := h.cr.minding(h.s.state)
	if k == nil || k.job != keeper || h.at(k.ses) != h.cr.village.counter || h.s.stock()[0].Keeper != k.ses.creature {
		t.Fatalf("the keeper is not at the counter: %+v", k)
	}
	h.carry(func(c *sim.Creature) { c.Stone = 1 })
	k.job = farmer
	if o := h.ask(storeRequest{Stone: 1, Swap: true}); o.Accepted || o.Result != refusedShut {
		t.Errorf("trading with nobody: %+v", o)
	}
	if o := h.ask(storeRequest{Wood: -1}); !o.Accepted {
		t.Errorf("taking: %+v", o)
	}
	k.job = keeper
	if o := h.ask(storeRequest{Stone: 1, Swap: true}); !o.Accepted {
		t.Errorf("trading with the keeper: %+v", o)
	}
	k.learn(func() *deed {
		d := &deed{by: h.ses.player, tick: h.s.frameTick, worth: -2 * minor, what: "10 food", seen: true}
		h.cr.deeds = append(h.cr.deeds, d)
		return d
	}(), known{})
	h.carry(func(c *sim.Creature) { c.Wood = 1 })
	if o := h.ask(storeRequest{Wood: 1, Swap: true}); o.Accepted || o.Result != refusedTrade {
		t.Errorf("the keeper buys from a thief: %+v", o)
	}
}

// Whom half the village knows for a thief is stopped at the store, does not get in
// at the doors, except by day with something to give, and is let in again once it
// is paid.
func TestAThiefIsShutOut(t *testing.T) {
	h := newThief(t)
	h.toStore()
	h.rob(h.s.rules.FoodCarry)
	if o := h.ask(storeRequest{Food: -100}); o.Accepted || o.Result != refusedTake {
		t.Errorf("taking more: %+v", o)
	}
	if o := h.ask(storeRequest{Wood: -1, Swap: true}); o.Accepted || o.Result != refusedTrade {
		t.Errorf("trading: %+v", o)
	}

	v, g := h.cr.village, h.s.ground()
	var shop, house sim.Position // doors
	for p, kind := range v.built {
		if kind != sim.StructureDoor {
			continue
		}
		if slices.ContainsFunc(v.shop, func(q sim.Position) bool { return near(p, q, 1) }) {
			shop = p
		} else if slices.ContainsFunc(v.floors, func(q sim.Position) bool { return near(p, q, 1) }) {
			house = p
		}
	}
	street := func(d sim.Position) sim.Position {
		for _, n := range neighbors[:4] {
			if p := (sim.Position{X: d.X + n[0], Y: d.Y + n[1]}); !v.inside(p) && !g.blocked(p) {
				return p
			}
		}
		t.Fatal("no way out of a door")
		return d
	}
	empty, loaded := sim.Creature{}, sim.Creature{Wood: 1}
	if h.cr.letsIn(g, empty, street(shop), shop) || h.cr.letsIn(g, loaded, street(house), house) {
		t.Error("the doors are open to a thief")
	}
	if !h.cr.letsIn(g, loaded, street(shop), shop) {
		t.Error("a thief cannot bring anything back")
	}
	if !h.cr.letsIn(g, empty, v.shop[0], shop) || !h.cr.letsIn(g, empty, shop, street(shop)) {
		t.Error("a thief cannot leave")
	}
	if at := h.s.spawnCell(g, h.ses, map[sim.Position]bool{}); at != nil {
		t.Errorf("the village takes a thief in at %v", at)
	}

	h.carry(func(c *sim.Creature) { c.Food = h.s.rules.FoodCarry })
	h.ask(storeRequest{Food: h.s.rules.FoodCarry})
	if _, shut := h.cr.owes(h.ses.player); !shut {
		t.Error("bringing back the same opens the doors")
	}
	h.carry(func(c *sim.Creature) { c.Food = h.s.rules.FoodCarry })
	h.ask(storeRequest{Food: h.s.rules.FoodCarry})
	if debt, shut := h.cr.owes(h.ses.player); shut {
		t.Errorf("still shut out, owing %d", debt)
	}
}

// The way back on foot: out of the storehouse, turned away at its door with empty
// hands, and let in with something to give.
func TestAThiefWalksBackIn(t *testing.T) {
	h := newThief(t)
	h.toStore()
	h.rob(h.s.rules.FoodCarry)
	v := h.cr.village
	for i := 0; v.inside(h.at(h.ses)) || v.built[h.at(h.ses)] == sim.StructureDoor; i++ {
		next, _, ok := h.s.ground().route(h.at(h.ses), 100, func(p sim.Position) bool {
			return !v.inside(p) && v.built[p] != sim.StructureDoor
		})
		if !ok || i > 200 {
			t.Fatal("cannot leave")
		}
		h.ses.move = &next
		h.tick(1)
	}
	in := func(ticks int) bool {
		for range ticks {
			if next, steps, ok := h.s.ground().route(h.at(h.ses), 100, func(p sim.Position) bool { return near(p, v.store, 1) && p != v.store }); ok && steps > 0 {
				h.ses.move = &next
			}
			h.tick(1)
			if h.s.state.Creatures[h.ses.creature].ID == 0 {
				t.Fatal("died on the way")
			}
			if v.inside(h.at(h.ses)) {
				return true
			}
		}
		return false
	}
	if in(20) {
		t.Fatal("a thief with empty hands walked in")
	}
	h.carry(func(c *sim.Creature) { c.Stone = 10 })
	if !in(40) {
		t.Fatal("a thief with stone to give is kept out")
	}
	h.toStore()
	h.ask(storeRequest{Stone: 10})
	if debt, shut := h.cr.owes(h.ses.player); shut {
		t.Errorf("still shut out after 10 stone, owing %d", debt)
	}
}
