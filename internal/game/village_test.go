package game

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// villageWorld is a small world with one village.
func villageWorld(t *testing.T, seed uint64) (*sim.World, *village) {
	t.Helper()
	return villageWorldOf(t, seed, 64)
}

func villageWorldOf(t *testing.T, seed uint64, size int32) (*sim.World, *village) {
	t.Helper()
	s := DefaultWorldSettings()
	s.Villages = 1
	w, err := NewWorld(seed, size, s)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := villagesOf(w.Config(), DefaultWorldSettings().Fertility, w.State())
	if err != nil || len(vs) != 1 {
		t.Fatalf("seed %d: villages %v, %v", seed, vs, err)
	}
	return w, vs[0]
}

// Every seed has a village, on dry ground, with its houses and plot closed to
// animals and its street open. Most are by the water and on a meadow.
func TestEveryWorldHasAVillage(t *testing.T) {
	const seeds, size = 40, 96
	byWater, meadow := 0, 0
	for seed := uint64(1); seed <= seeds; seed++ {
		w, v := villageWorldOf(t, seed, size)
		state := w.State()
		rooms := sim.NewRooms(w.Config(), state)
		wet := sim.WaterAt(w.Config())
		for _, cells := range [][]sim.Position{v.beds, v.floors, v.plot, v.shop} {
			for _, p := range cells {
				if rooms.At(p) == nil {
					t.Fatalf("seed %d: %v is in no room", seed, p)
				}
			}
		}
		if rooms.At(at(v.zone.X, v.zone.Y+4)) != nil {
			t.Fatalf("seed %d: the street is closed", seed)
		}
		for _, c := range state.Creatures {
			if v.zone.contains(c.Position) {
				t.Fatalf("seed %d: %v starts in the village", seed, c.Kind)
			}
		}
		near := false
		for y := v.zone.Y - 6; y < v.zone.Y+v.zone.Height+6; y++ {
			for x := v.zone.X - 6; x < v.zone.X+v.zone.Width+6; x++ {
				p := at(x, y)
				near = near || wet(p)
				if wet(p) && x >= v.zone.X-1 && y >= v.zone.Y-1 && x <= v.zone.X+v.zone.Width && y <= v.zone.Y+v.zone.Height {
					t.Fatalf("seed %d: water at %v, against the village", seed, p)
				}
			}
		}
		if near {
			byWater++
		}
		values, err := sim.Fertility(w.Config(), DefaultWorldSettings().Fertility)
		if err != nil {
			t.Fatal(err)
		}
		fertile := 0
		for y := v.zone.Y; y < v.zone.Y+v.zone.Height; y++ {
			for x := v.zone.X; x < v.zone.X+v.zone.Width; x++ {
				if values[y*size+x] >= DefaultWorldSettings().Fertility.Threshold {
					fertile++
				}
			}
		}
		if fertile*10 >= 9*int(v.zone.Width*v.zone.Height) {
			meadow++
		}
	}
	t.Logf("of %d villages, %d are within 6 steps of water and %d are nine tenths meadow", seeds, byWater, meadow)
	if byWater < seeds*3/4 || meadow < seeds/2 {
		t.Errorf("of %d villages, %d are by the water and %d on a meadow", seeds, byWater, meadow)
	}
}

// A seed always gives the same world, village included, and a world too small
// for one, or made without, has none.
func TestVillagesComeFromTheSeed(t *testing.T) {
	a, _ := villageWorld(t, 3)
	b, _ := villageWorld(t, 3)
	if a.StateHash() != b.StateHash() {
		t.Error("the same seed gave two worlds")
	}
	s := DefaultWorldSettings()
	s.Trees, s.Outcrops = 0, 0 // there is no ground for them either
	if w, err := NewWorld(3, 12, s); err != nil {
		t.Error(err)
	} else if v, err := villagesOf(w.Config(), s.Fertility, w.State()); v != nil || err != nil {
		t.Errorf("a 12x12 world has a village: %v, %v", v, err)
	}
	s = DefaultWorldSettings()
	s.Villages = 0
	w, err := NewWorld(3, 64, s)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := villagesOf(w.Config(), s.Fertility, w.State()); v != nil || err != nil {
		t.Errorf("a world made without a village has one: %v, %v", v, err)
	}
}

func standsIn(v *village, state sim.WorldState) map[sim.Position]sim.Structure {
	out := map[sim.Position]sim.Structure{}
	for _, st := range state.Structures {
		if (villages{v}).owns(st.Position) {
			out[st.Position] = st
		}
	}
	return out
}

// Nobody takes the village apart or builds in it, whether they name the target
// themselves or press on it, and they hear why. Outside it they may do both,
// and anyone may plant in the plot.
func TestTheVillageIsProtected(t *testing.T) {
	w, v := villageWorld(t, 3)
	h := newHarness(t, w, Options{})
	before := standsIn(v, w.State())
	if len(before) != len(v.built) {
		t.Fatalf("%d of %d structures stand", len(before), len(v.built))
	}
	j := h.join()
	h.tick(1)
	me, _ := w.Creature(h.creatureOf(j.Token))
	if me.Position != v.beds[0] {
		t.Fatalf("a new player starts at %v, want %v", me.Position, v.beds[0])
	}
	said := func(input string) string {
		h.s.mu.Lock()
		defer h.s.mu.Unlock()
		for _, o := range h.s.sessions[j.Token].outcomes {
			if o.Input == input && !o.Accepted {
				return o.Result
			}
		}
		return ""
	}
	post := func(body string) {
		t.Helper()
		if res := h.post("/game/input", j.Token, body); res.StatusCode != http.StatusAccepted {
			t.Fatalf("%s: status %d", body, res.StatusCode)
		}
		h.tick(1)
	}
	for _, st := range before {
		if near(st.Position, me.Position, 1) {
			post(fmt.Sprintf(`{"gather":{"target":%d}}`, st.ID))
			if got := said("gather"); got != refusedVillageGather {
				t.Errorf("gathering from %v: %q", st.Position, got)
			}
			post(fmt.Sprintf(`{"hold":{"press":{"kind":"gather","x":%d,"y":%d},"seq":%d}}`, st.Position.X, st.Position.Y, st.ID))
		}
	}
	for _, kind := range []string{"", `,"door":true`, `,"bed":true`} {
		post(fmt.Sprintf(`{"build":{"x":%d,"y":%d%s}}`, me.Position.X+1, me.Position.Y, kind))
		if got := said("build"); got != refusedVillageBuild {
			t.Errorf("building %q: %q", kind, got)
		}
	}
	h.tick(5)
	if after := standsIn(v, w.State()); !reflect.DeepEqual(after, before) {
		t.Fatal("the village changed")
	}
	for _, rec := range loadLog(t, h.dir).Records {
		if len(rec.Inputs.Gather)+len(rec.Inputs.Build) > 0 {
			t.Fatalf("tick %d: the engine was sent %+v", rec.Tick, rec.Inputs)
		}
	}

	// The filter is about the place, not the player.
	ses := &session{gather: &gatherRequest{Target: 1}, build: &buildRequest{X: v.zone.X - 1, Y: v.zone.Y}}
	for _, st := range w.State().Structures {
		if st.Kind == sim.StructureTree {
			ses.gather.Target = st.ID
		}
	}
	h.s.keepVillage(ses)
	if ses.gather == nil || ses.build == nil || ses.refused != nil {
		t.Errorf("refused work outside the village: %+v", ses.refused)
	}
}

// A new player who only stands there lives through their first night, whatever
// prowls outside. This is what the village is for.
func TestTheFirstNightIsSafe(t *testing.T) {
	seeds := uint64(6)
	if testing.Short() {
		seeds = 1
	}
	day := DefaultWorldSettings().Night.Cycle
	for seed := uint64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			w, v := villageWorld(t, seed)
			h := newHarness(t, w, Options{IdleTicks: 1 << 30, CheckpointEvery: 1 << 30, SyncEvery: 1 << 30})
			var tokens []string
			for range 10 {
				tokens = append(tokens, h.join().Token)
			}
			h.tick(1)
			first := map[string]sim.EntityID{}
			for _, token := range tokens {
				first[token] = h.creatureOf(token)
				if c, _ := w.Creature(first[token]); !v.zone.contains(c.Position) {
					t.Fatalf("a new player starts at %v, outside the village", c.Position)
				}
			}
			h.tick(int(day))
			for _, token := range tokens {
				c, ok := w.Creature(first[token])
				if !ok || c.Health != DefaultWorldSettings().PersonHealth {
					t.Errorf("after the first night: %+v (alive %v)", c, ok)
				}
			}
		})
	}
}

// The second village has rocks at hand and lies within reach of the first. Some
// worlds have no place for it.
func TestMostWorldsHaveTwoVillages(t *testing.T) {
	two := 0
	for seed := uint64(1); seed <= 20; seed++ {
		w, err := DefaultWorld(seed, 96)
		if err != nil {
			t.Fatal(err)
		}
		vs, err := villagesOf(w.Config(), DefaultWorldSettings().Fertility, w.State())
		if err != nil || len(vs) == 0 {
			t.Fatalf("seed %d: %v, %v", seed, vs, err)
		}
		if len(vs) == 2 {
			two++
			stores := 0
			for _, st := range w.StructureList() {
				if st.Kind == sim.StructureStore && st.Food > 0 && st.Stone > 0 {
					stores++
				}
			}
			if stores != 2 {
				t.Errorf("seed %d: %d filled stores", seed, stores)
			}
		}
	}
	t.Logf("%d of 20 worlds have two villages", two)
	if two < 18 {
		t.Error("too few")
	}
}

// A player makes a tool from what they carry, and the view shows its uses.
func TestPlayersMakeTools(t *testing.T) {
	w, _ := villageWorld(t, 3)
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)
	mine := h.creatureOf(j.Token)
	h.s.mu.Lock()
	cp, err := w.Checkpoint()
	h.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	c := cp.State.Creatures[mine]
	c.Wood, c.Stone = 1, 2
	cp.State.Creatures[mine] = c
	if w, err = sim.Restore(cp); err != nil {
		t.Fatal(err)
	}
	if _, err := w.StepWith(sim.TickInputs{Make: []sim.PlayerMake{{Player: j.Player, Intent: sim.MakeIntent{ActorID: mine}}}}); err != nil {
		t.Fatal(err)
	}
	if c, _ := w.Creature(mine); c.Tool != DefaultWorldSettings().Work.ToolUses || c.Wood+c.Stone != 0 {
		t.Errorf("after making a tool: %+v", c)
	}
	if res := h.post("/game/input", j.Token, `{"make":true}`); res.StatusCode != http.StatusAccepted {
		t.Errorf("status %d", res.StatusCode)
	}
}

// A player next to the store takes food out and puts it back, and hears why when
// they cannot.
func TestPlayersUseTheStore(t *testing.T) {
	w, v := villageWorld(t, 3)
	h := newHarness(t, w, Options{})
	j := h.join()
	h.tick(1)
	mine := h.creatureOf(j.Token)
	store := h.s.crewStore(0).ID
	before := w.State().Structures[store].Food
	post := func(body string) (int, villageJSON) {
		res := h.post("/game/input", j.Token, body)
		h.tick(1)
		h.s.mu.Lock()
		defer h.s.mu.Unlock()
		return res.StatusCode, h.s.stock()[0]
	}
	said := func() string {
		h.s.mu.Lock()
		defer h.s.mu.Unlock()
		for _, o := range h.s.sessions[j.Token].outcomes {
			if o.Input == "store" {
				return o.Result
			}
		}
		return ""
	}
	if code, _ := post(fmt.Sprintf(`{"store":{"target":%d,"food":-300}}`, store)); code != http.StatusAccepted || said() != sim.WorkRejectedOutOfReach.String() {
		t.Fatalf("from bed: status %d, %q", code, said())
	}
	for range 100 {
		h.s.mu.Lock()
		g := h.s.ground()
		next, steps, ok := g.route(h.s.state.Creatures[mine].Position, 100, func(p sim.Position) bool {
			return p != v.store && near(p, v.store, 1) && !g.has(p, viewCreature)
		})
		h.s.mu.Unlock()
		if !ok {
			t.Fatal("no way to the store")
		}
		if steps == 0 {
			break
		}
		post(fmt.Sprintf(`{"move":{"x":%d,"y":%d}}`, next.X, next.Y))
	}
	if _, stock := post(fmt.Sprintf(`{"store":{"target":%d,"food":-300}}`, store)); stock.Food != before-300 {
		t.Fatalf("the store holds %d after taking 300 of %d: %s", stock.Food, before, said())
	}
	if c, _ := w.Creature(mine); c.Food != 300 {
		t.Fatalf("carries %d food", c.Food)
	}
	if _, stock := post(fmt.Sprintf(`{"store":{"target":%d,"food":100}}`, store)); stock.Food != before-200 {
		t.Fatalf("the store holds %d after 100 came back", stock.Food)
	}
}
