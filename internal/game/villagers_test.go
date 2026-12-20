package game

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// villageServer runs a village with one villager and no players. Nothing is
// written to disk but the log.
func villageServer(t *testing.T, w *sim.World) (*Server, *villager) {
	t.Helper()
	h := newHarness(t, w, Options{Villagers: 1, CheckpointEvery: 1 << 30, SyncEvery: 1 << 30})
	if len(h.s.villagers) != 1 {
		t.Fatalf("%d villagers", len(h.s.villagers))
	}
	h.tick(1)
	if h.s.villagers[0].ses.creature == 0 {
		t.Fatal("the villager has no person")
	}
	return h.s, h.s.villagers[0]
}

// One villager lives for ten days with nobody looking after them, spends the
// nights behind walls and mostly in bed, and keeps the field going. VILLAGERS=1
// tries more seeds.
func TestAVillagerLives(t *testing.T) {
	seeds, days := []uint64{3, 5}, 10 // in 5 an animal rests in front of the field's door
	switch {
	case testing.Short():
		seeds, days = seeds[:1], 2
	case os.Getenv("VILLAGERS") != "":
		seeds = nil
		for seed := uint64(1); seed <= 12; seed++ {
			seeds = append(seeds, seed)
		}
	}
	night := DefaultWorldSettings().Night
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			w, plan := villageWorld(t, seed)
			s, v := villageServer(t, w)
			did := map[string]int{}
			least, hurt, abed, out := int64(1<<62), 0, 0, 0
			for range days * int(night.Cycle) {
				if err := s.Tick(); err != nil {
					t.Fatal(err)
				}
				if v.gone() {
					t.Fatalf("died of %s at tick %d, while %s (%s)", v.ses.died, s.frameTick, v.doing, v.why)
				}
				c := s.state.Creatures[v.ses.creature]
				least = min(least, c.Energy)
				if c.Health < s.rules.Health {
					hurt++
				}
				did[v.doing]++
				if uint64(s.frameTick)%uint64(night.Cycle) == uint64(night.Cycle)-1 {
					if c.Position == v.bed {
						abed++
					}
					if !v.indoors[c.Position] {
						out++
					}
				}
			}
			plants := 0
			for _, p := range s.state.Plants {
				if plan.covers(p.Position) {
					plants++
				}
			}
			t.Logf("least energy %d%%, hurt %d ticks, %d of %d nights end in bed, %d plants in the village, did %v",
				least*100/s.rules.Full, hurt, abed, days, plants, did)
			if abed < days/2 || out > 0 {
				t.Errorf("at the end of %d nights in bed %d times and outside %d times", days, abed, out)
			}
			if least < s.rules.Full/4 {
				t.Errorf("went down to %d of %d energy", least, s.rules.Full)
			}
			if plants < len(plan.plants)*8/10 {
				t.Errorf("%d plants are left", plants)
			}
			if did["eating"] == 0 {
				t.Errorf("did only %v", did)
			}
		})
	}
}

// A villager whose field is mostly gone plants it again.
func TestAVillagerReplantsTheField(t *testing.T) {
	w, plan := villageWorld(t, 3)
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	var left []sim.EntityID
	n := 0
	for _, id := range cp.State.PlantIDs {
		if plan.covers(cp.State.Plants[id].Position) {
			if n++; n > 8 {
				delete(cp.State.Plants, id)
				continue
			}
		}
		left = append(left, id)
	}
	cp.State.PlantIDs = left
	if w, err = sim.Restore(cp); err != nil {
		t.Fatal(err)
	}
	s, v := villageServer(t, w)
	planted := 0
	for range 2 * DefaultWorldSettings().Night.Cycle {
		if err := s.Tick(); err != nil {
			t.Fatal(err)
		}
		if v.doing == "planting" {
			planted++
		}
	}
	standing := map[sim.Position]bool{}
	for _, p := range s.state.Plants {
		standing[p.Position] = true
	}
	filled := 0
	for _, p := range plan.plants {
		if standing[p] {
			filled++
		}
	}
	if v.gone() || planted < 5 || filled < len(plan.plants)*8/10 {
		t.Fatalf("gone %v, planted %d, %d of %d places filled", v.gone(), planted, filled, len(plan.plants))
	}
}

// A route goes through a door and round water and walls, never through them.
func TestRouteUsesDoors(t *testing.T) {
	w, plan := villageWorld(t, 3)
	state := w.State()
	pr := newPlayRules(sim.DefaultRules(), sim.DefaultBehaviorRules())
	g := ground{view: newTickView(pr, w.Config(), state, sim.StateHash{}), state: state, rules: pr, village: plan}
	at, goal, doors := plan.beds[0], plan.plot[0], 0
	for range 100 {
		next, steps, ok := g.route(at, 100, func(p sim.Position) bool { return p == goal })
		if !ok {
			t.Fatalf("no way from %v to %v", at, goal)
		}
		if steps == 0 {
			break
		}
		if !near(at, next, 1) || !g.canPass(at, next) {
			t.Fatalf("a step from %v to %v", at, next)
		}
		if at = next; plan.built[at] == sim.StructureDoor {
			doors++
		}
	}
	if at != goal || doors != 2 {
		t.Fatalf("ended at %v through %d doors", at, doors)
	}
	if _, _, ok := g.route(at, 3, func(p sim.Position) bool { return p == plan.beds[0] }); ok {
		t.Fatal("found a way longer than the limit")
	}
}

// Nobody stands in for a villager who dies, and nobody can play one.
func TestVillagersAreNotPlayers(t *testing.T) {
	w, _ := villageWorld(t, 3)
	h := newHarness(t, w, Options{Villagers: 1, RespawnTicks: -1, IdleTicks: 5})
	h.tick(20)
	v := h.s.villagers[0]
	if v.gone() || v.ses.creature == 0 {
		t.Fatal("an idle villager was sent away")
	}
	if res := h.post("/game/input", "", `{"move":{"x":1,"y":1}}`); res.StatusCode != 401 {
		t.Fatalf("input without a token: status %d", res.StatusCode)
	}

	// What clients are told about them.
	event := string(newViewer(-1, true).event(h.s.view, 0))
	var got struct {
		Creatures []struct {
			Controller            sim.PlayerID
			Name, Job, Doing, Why string
		}
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(event, "event: tick\ndata: ")), &got); err != nil {
		t.Fatal(err)
	}
	told := false
	for _, c := range got.Creatures {
		if c.Controller == firstVillager {
			told = c.Name == v.name && c.Job == v.job && c.Doing == v.doing && c.Why == v.why && c.Doing != ""
		}
	}
	if !told {
		t.Fatalf("clients are not told what %s is doing", v.name)
	}

	v.ses.creature = 0 // as applyReport leaves a session whose person died
	h.s.mu.Lock()
	in := h.s.collectInputs()
	h.s.mu.Unlock()
	if len(in.Joins) != 0 {
		t.Fatalf("a dead villager joins again: %+v", in.Joins)
	}
}
