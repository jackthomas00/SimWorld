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

// crewStore is the store of a village, which need not have villagers.
func (s *Server) crewStore(i int) sim.Structure {
	st, _ := s.ground().structure(s.villages[i].store)
	return st
}

// villageServer runs a world's villages with ten villagers each and no players.
// Only the part of the first field that keep allows is planted, and the rest
// lies waste.
func villageServer(t *testing.T, w *sim.World, keep int) *Server {
	t.Helper()
	if keep < 40 {
		places, err := findVillages(w.Config(), DefaultWorldSettings().Fertility)
		if err != nil {
			t.Fatal(err)
		}
		cp, err := w.Checkpoint()
		if err != nil {
			t.Fatal(err)
		}
		cp.State.PlantIDs = slices.DeleteFunc(cp.State.PlantIDs, func(id sim.EntityID) bool {
			waste := slices.Contains(places[0].plants[keep:], cp.State.Plants[id].Position)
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
	for _, cr := range h.s.crews {
		if len(cr.all) != 10 {
			t.Fatalf("%d villagers", len(cr.all))
		}
	}
	h.s.villages[0].plants = h.s.villages[0].plants[:keep]
	return h.s
}

// villageRun is what became of a village.
type villageRun struct {
	alive             int
	starved           int
	deaths            []string
	food, stones      []int64 // in store at the end of each day
	days              float64 // how long the food would last at the end
	wood              int64
	foodGot, stoneGot int64 // in trade
	energy            int64 // the average at the end, in percent
	lowest            int64 // the least anybody had, in percent
	out               int   // nights that ended with someone outside
	did               map[string]int
}

func (r villageRun) String() string {
	return fmt.Sprintf("%d alive, %d%% full (lowest %d%%), food for %.1f days, %d wood, bought %d food and %d stone, out %d nights, food %v, stone %v, did %v, deaths %q",
		r.alive, r.energy, r.lowest, r.days, r.wood, r.foodGot/EnergyScale, r.stoneGot, r.out, r.food, r.stones, r.did, r.deaths)
}

func runVillages(t *testing.T, s *Server, days int) []villageRun {
	t.Helper()
	cycle := int(DefaultWorldSettings().Night.Cycle)
	runs := make([]villageRun, len(s.crews))
	for i := range runs {
		runs[i].did, runs[i].lowest = map[string]int{}, 100
	}
	dead := map[string]bool{}
	for range days * cycle {
		if err := s.Tick(); err != nil {
			t.Fatal(err)
		}
		last := int(s.frameTick)%cycle == cycle-1
		for i, cr := range s.crews {
			r := &runs[i]
			for _, v := range cr.all {
				if v.gone() {
					if !dead[v.name] {
						dead[v.name] = true
						if v.ses.died == "hunger" {
							r.starved++
						}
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
				if last && !cr.indoors[c.Position] {
					r.out++
				}
			}
			if last {
				st := s.crewStore(i)
				r.food, r.stones = append(r.food, st.Food/EnergyScale), append(r.stones, st.Stone)
			}
		}
	}
	for i, cr := range s.crews {
		r := &runs[i]
		alive := cr.alive()
		r.alive, r.days, r.wood, r.foodGot, r.stoneGot = len(alive), cr.days, s.crewStore(i).Wood, cr.foodBought, cr.stoneBought
		for _, v := range alive {
			r.energy += s.state.Creatures[v.ses.creature].Energy * 100 / s.rules.Full
		}
		r.energy /= int64(max(1, r.alive))
	}
	return runs
}

// measured picks the seeds of a measurement: one, or the first six with the
// environment variable set.
func measured(variable string) []uint64 {
	if os.Getenv(variable) == "" {
		return []uint64{3}
	}
	return []uint64{1, 2, 3, 4, 5, 6}
}

// Ten villagers live off their field for ten days with nobody looking after
// them, and half a field is not enough for them. VILLAGE=1 tries six seeds.
func TestAVillageFeedsItself(t *testing.T) {
	fields, days := []int{40, 20}, 10
	if testing.Short() {
		fields, days = fields[:1], 2
	}
	for _, seed := range measured("VILLAGE") {
		for _, keep := range fields {
			t.Run(fmt.Sprintf("%d with %d plants", seed, keep), func(t *testing.T) {
				t.Parallel()
				st := DefaultWorldSettings()
				// Stone for all the tools they need: this is about the field.
				st.Villages, st.StoreStone = 1, 1000
				w, err := NewWorld(seed, 64, st)
				if err != nil {
					t.Fatal(err)
				}
				r := runVillages(t, villageServer(t, w, keep), days)[0]
				t.Log(r)
				if keep == 40 {
					// One may be caught by a predator out in the open.
					if r.alive < 9 || r.lowest < 30 || r.days < 1.5 {
						t.Error("the village does not do well")
					}
				} else if r.starved == 0 && r.days > 0.3 { // when the first one starves varies
					t.Error("half a field is enough")
				}
				if r.out > days {
					t.Errorf("out on %d nights", r.out)
				}
			})
		}
	}
}

// Two villages swap food for stone, and both do worse without a road. TRADE=1
// tries six seeds.
func TestVillagesNeedEachOther(t *testing.T) {
	days, roads := 10, []bool{true, false}
	if testing.Short() {
		days, roads = 2, roads[:1]
	}
	for _, seed := range measured("TRADE") {
		for _, road := range roads {
			t.Run(fmt.Sprintf("%d road %v", seed, road), func(t *testing.T) {
				t.Parallel()
				w, err := DefaultWorld(seed, 96)
				if err != nil {
					t.Fatal(err)
				}
				s := villageServer(t, w, 40)
				if len(s.crews) != 2 {
					t.Fatalf("%d villages", len(s.crews))
				}
				if !road {
					s.crews[0].other, s.crews[1].other = nil, nil
				}
				t.Logf("%v %v", s.villages[0].zone, s.villages[1].zone)
				runs := runVillages(t, s, days)
				for i, r := range runs {
					t.Logf("%s, %d steps: %v", s.villages[i].name, s.crews[i].road, r)
				}
				farms, rocks := runs[0], runs[1]
				if !road {
					if farms.days >= 1 || rocks.days >= 1 || farms.stoneGot+rocks.foodGot > 0 { // the stores run down, and with a road they do not
						t.Error("a village does well on its own")
					}
					return
				}
				if farms.stoneGot == 0 || rocks.foodGot == 0 {
					t.Error("no trade")
				}
				// Traders sell until their own village is down to about a day of food.
				if farms.starved+rocks.starved > 0 || farms.days < 0.5 || rocks.days < 0.5 {
					t.Error("the villages do not do well together")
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
	g := ground{view: newTickView(pr, w.Config(), state, sim.StateHash{}), state: state, rules: pr, villages: villages{plan}}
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
