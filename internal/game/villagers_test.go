package game

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// villageServer runs a village with ten villagers and no players. Only the part
// of the field that keep allows is planted, and the rest lies waste.
func villageServer(t *testing.T, w *sim.World, keep int) *Server {
	t.Helper()
	if keep < 40 {
		plan, err := findVillage(w.Config(), DefaultWorldSettings().Fertility)
		if err != nil {
			t.Fatal(err)
		}
		cp, err := w.Checkpoint()
		if err != nil {
			t.Fatal(err)
		}
		cp.State.PlantIDs = slices.DeleteFunc(cp.State.PlantIDs, func(id sim.EntityID) bool {
			waste := slices.Contains(plan.plants[keep:], cp.State.Plants[id].Position)
			if waste {
				delete(cp.State.Plants, id)
			}
			return waste
		})
		if w, err = sim.Restore(cp); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarness(t, w, Options{Villagers: 10, CheckpointEvery: 1 << 30, SyncEvery: 1 << 30})
	if len(h.s.villagers) != 10 {
		t.Fatalf("%d villagers", len(h.s.villagers))
	}
	h.s.village.plants = h.s.village.plants[:keep]
	return h.s
}

// villageRun is what became of a village.
type villageRun struct {
	alive       int
	deaths      []string
	food        []int64 // in store at the end of each day, in game units
	days        float64 // how long the food would last at the end
	wood, stone int64
	energy      int64 // the average at the end, in percent
	out         int   // nights that ended with someone outside
	did         map[string]int
	lowest      int64 // the least anybody had, in percent
}

func runVillage(t *testing.T, s *Server, days int) villageRun {
	t.Helper()
	cycle := int(DefaultWorldSettings().Night.Cycle)
	r := villageRun{did: map[string]int{}, lowest: 100}
	dead := map[string]bool{}
	for range days * cycle {
		if err := s.Tick(); err != nil {
			t.Fatal(err)
		}
		last := int(s.frameTick)%cycle == cycle-1
		for _, v := range s.villagers {
			if v.gone() {
				if !dead[v.name] {
					dead[v.name] = true
					r.deaths = append(r.deaths, fmt.Sprintf("%s the %s of %s on day %d while %s", v.name, v.job, v.ses.died, int(s.frameTick)/cycle+1, v.doing))
				}
				continue
			}
			r.did[strings.Fields(v.doing + " joining")[0]]++
			c, ok := s.state.Creatures[v.ses.creature]
			if !ok {
				continue
			}
			r.lowest = min(r.lowest, c.Energy*100/s.rules.Full)
			if last && !s.crew.indoors[c.Position] {
				r.out++
			}
		}
		if last {
			r.food = append(r.food, s.state.Structures[s.storeID()].Food)
		}
	}
	st := s.state.Structures[s.storeID()]
	r.alive, r.days, r.wood, r.stone = 10-len(dead), s.crew.days, st.Wood, st.Stone
	for _, v := range s.villagers {
		r.energy += s.state.Creatures[v.ses.creature].Energy * 100 / s.rules.Full
	}
	r.energy /= int64(max(1, r.alive))
	return r
}

// Ten villagers live off their field for ten days with nobody looking after
// them, and half a field is not enough for them. VILLAGE=1 tries eight seeds.
func TestAVillageFeedsItself(t *testing.T) {
	seeds, fields, days := []uint64{3}, []int{40, 20}, 10
	switch {
	case testing.Short():
		fields, days = fields[:1], 2
	case os.Getenv("VILLAGE") != "":
		seeds = nil
		for seed := uint64(1); seed <= 8; seed++ {
			seeds = append(seeds, seed)
		}
	}
	for _, seed := range seeds {
		for _, keep := range fields {
			t.Run(fmt.Sprintf("%d with %d plants", seed, keep), func(t *testing.T) {
				t.Parallel()
				w, _ := villageWorld(t, seed)
				r := runVillage(t, villageServer(t, w, keep), days)
				t.Logf("%d alive, %d%% full (lowest %d%%), food for %.1f days, %d wood, %d stone, out %d nights, food %v, did %v, deaths %q",
					r.alive, r.energy, r.lowest, r.days, r.wood, r.stone, r.out, r.food, r.did, r.deaths)
				if keep == 40 {
					// One may be caught by a predator out in the open.
					if r.alive < 9 || r.lowest < 30 || r.days < 1.5 || r.wood < 50 {
						t.Error("the village does not do well")
					}
				} else if r.days > 0.3 { // when the first one starves varies, from day 9 on
					t.Error("half a field still fills the store")
				}
				if r.out > days {
					t.Errorf("out on %d nights", r.out)
				}
			})
		}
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
			told = c.Name == v.name && c.Job == string(v.job) && c.Doing == v.doing && c.Why == v.why && c.Doing != ""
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
