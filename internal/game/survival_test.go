package game

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// player is a scripted player that holds keys as a client does. It stands
// still when it has nothing to do.
type player struct {
	name string
	// runs is the distance at which it runs from a predator, and 0 means
	// never. hunts and eats say what it goes for.
	runs        int32
	hunts, eats bool
	// shelters is whether it gathers wood by day and walls itself in from
	// shortly before nightfall until morning.
	shelters bool
	// late is how many ticks behind the world its eyes and hands are.
	late int
}

func dist(a, b sim.Position) int32 { return max(a.X-b.X, b.X-a.X, a.Y-b.Y, b.Y-a.Y) }

func sign(n int32) int32 {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// keys picks what p holds down, seeing only its window.
func (p player) keys(g ground, me sim.Creature) holdRequest {
	nearest := func(want func(viewEntity) bool) (sim.Position, int32) {
		at, best := sim.Position{}, int32(DefaultViewRadius+1)
		for d := int32(0); d <= DefaultViewRadius && best > DefaultViewRadius; d++ {
			for y := me.Position.Y - d; y <= me.Position.Y+d; y++ {
				for x := me.Position.X - d; x <= me.Position.X+d; x++ {
					q := sim.Position{X: x, Y: y}
					if dist(q, me.Position) != d {
						continue
					}
					for _, e := range g.in(q) {
						if want(e) && d < best {
							at, best = q, d
						}
					}
				}
			}
		}
		return at, best
	}
	kind := func(k sim.EntityKind) func(viewEntity) bool {
		return func(e viewEntity) bool { return e.kind == viewCreature && g.state.Creatures[e.id].Kind == k }
	}
	walls := func(press string, want bool) (holdRequest, bool) {
		for _, d := range [][2]int32{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
			q := sim.Position{X: me.Position.X + d[0], Y: me.Position.Y + d[1]}
			if q.InBounds(g.view.width, g.view.height) && !g.view.water(q) && g.has(q, viewStructure) == want && !(want && g.natural(q)) && (want || !g.has(q, viewCreature)) {
				return holdRequest{Press: &pressRequest{Kind: press, X: q.X, Y: q.Y}}, true
			}
		}
		return holdRequest{}, false
	}
	night := g.rules.Night
	if phase := int32(uint64(g.view.tick) % uint64(max(1, night.Cycle))); p.shelters && night.On() {
		if phase >= night.Cycle-night.Length-50 {
			if _, open := walls(pressBuild, false); !open || me.Wood >= g.rules.WallWood {
				h, _ := walls(pressBuild, false)
				return h
			}
		} else if _, open := walls(pressBuild, false); !open {
			h, _ := walls(pressGather, true)
			return h
		}
	}
	if p.runs > 0 {
		if from, d := nearest(kind(sim.KindPredator)); d <= p.runs {
			// The open step that gets farthest away.
			var out holdRequest
			best := d
			for dy := int32(-1); dy <= 1; dy++ {
				for dx := int32(-1); dx <= 1; dx++ {
					if to, ok := g.step(me.Position, dx, dy); ok && dist(to, from) > best {
						best, out = dist(to, from), holdRequest{DX: dx, DY: dy}
					}
				}
			}
			return out
		}
	}
	if p.shelters && me.Wood < 8 {
		if q, d := nearest(func(e viewEntity) bool {
			return e.kind == viewStructure && g.state.Structures[e.id].Kind == sim.StructureTree
		}); d <= DefaultViewRadius {
			h := holdRequest{DX: sign(q.X - me.Position.X), DY: sign(q.Y - me.Position.Y)}
			if d <= 1 {
				h = holdRequest{Press: &pressRequest{Kind: pressGather, X: q.X, Y: q.Y}}
			}
			return h
		}
	}
	if me.Energy >= g.rules.Full*3/4 {
		return holdRequest{}
	}
	toward := func(q sim.Position) holdRequest {
		return holdRequest{DX: sign(q.X - me.Position.X), DY: sign(q.Y - me.Position.Y), Use: true}
	}
	if p.hunts {
		if q, d := nearest(kind(sim.KindHerbivore)); d <= DefaultViewRadius {
			return toward(q)
		}
	}
	if p.eats {
		q, d := nearest(func(e viewEntity) bool { return e.kind == viewPlant && g.state.Plants[e.id].Energy >= g.rules.Bite })
		if d <= 1 {
			return holdRequest{Use: true}
		}
		if d <= DefaultViewRadius {
			return toward(q)
		}
		return holdRequest{DX: 1}
	}
	return holdRequest{}
}

// TestSurvival is a tuning tool, not a test: with SURVIVAL=1 it plays four
// scripted players at a time on the game world and prints how long they live
// and what kills them.
//
//	SURVIVAL=1 go test ./internal/game -run TestSurvival -v
func TestSurvival(t *testing.T) {
	if os.Getenv("SURVIVAL") == "" {
		t.Skip("set SURVIVAL=1")
	}
	const size, ticks, each = 64, 6000, 4
	noNight := DefaultWorldSettings()
	noNight.Night = sim.NightRules{}
	richFood := DefaultWorldSettings() // as before step 9 of docs/g3-plan.md
	richFood.PersonBite, richFood.RawShare, richFood.CookedShare = EnergyScale, 100, 100
	settings := []struct {
		name string
		s    WorldSettings
	}{{"default", DefaultWorldSettings()}, {"no nights", noNight}, {"rich food", richFood}}
	players := []player{
		{name: "stands still"},
		{name: "eats, ignores predators", eats: true},
		{name: "eats, runs when one is next to them", eats: true, runs: 1, late: 2},
		{name: "eats, runs at 4 cells", eats: true, runs: 4, late: 2},
		{name: "hunts, runs at 4 cells", eats: true, hunts: true, runs: 4, late: 2},
		{name: "the same, shelters at night", eats: true, hunts: true, runs: 4, late: 2, shelters: true},
	}
	for _, p := range players {
		for _, set := range settings {
			var sums [9]int
			var mu sync.Mutex
			var wg sync.WaitGroup
			play := func(seed uint64) {
				defer wg.Done()
				mine := [9]int{}
				lived, deaths, eaten, atNight, prey, predators, herbivores, samples, dark := &mine[0], &mine[1], &mine[2], &mine[3], &mine[4], &mine[5], &mine[6], &mine[7], &mine[8]
				w, err := NewWorld(seed, size, set.s)
				if err != nil {
					t.Error(err)
					return
				}
				cp, err := w.Checkpoint()
				if err != nil {
					t.Error(err)
					return
				}
				rules := newPlayRules(cp.Rules, *cp.Behavior)
				sessions := map[sim.PlayerID]*session{}
				history := map[sim.PlayerID][]holdRequest{}
				for id := sim.PlayerID(1); id <= each; id++ {
					sessions[id] = &session{player: id}
				}
				for range ticks {
					state := w.State()
					g := ground{view: newTickView(rules, w.Config(), state, sim.StateHash{}), state: state, rules: rules}
					var in sim.TickInputs
					for id := sim.PlayerID(1); id <= each; id++ {
						ses := sessions[id]
						me, ok := state.Creatures[ses.creature]
						if !ok {
							in.Joins = append(in.Joins, sim.Join{Player: id})
							*ses = session{player: id}
							history[id] = nil
							continue
						}
						*lived++
						history[id] = append(history[id], p.keys(g, me))
						if n := len(history[id]) - 1 - p.late; n >= 0 {
							ses.hold.now = history[id][n]
						}
						ses.move, ses.feed, ses.gather, ses.build, ses.plant = nil, nil, nil, nil, nil
						g.act(ses)
						if ses.move != nil {
							in.Move = append(in.Move, sim.PlayerMove{Player: id, Intent: sim.MoveIntent{ActorID: me.ID, To: *ses.move}})
						}
						if ses.gather != nil {
							in.Gather = append(in.Gather, sim.PlayerGather{Player: id, Intent: sim.GatherIntent{ActorID: me.ID, TargetID: ses.gather.Target}})
						}
						if ses.build != nil {
							in.Build = append(in.Build, sim.PlayerBuild{Player: id, Intent: ses.build.intent(me.ID)})
						}
						if ses.feed != nil {
							in.Feed = append(in.Feed, sim.PlayerFeed{Player: id, Intent: sim.FeedIntent{ActorID: me.ID, TargetID: ses.feed.Target, Amount: ses.feed.Amount}})
							if !g.plant(ses.feed.Target) {
								*prey++
							}
						}
					}
					report, err := w.StepWith(in)
					if err != nil {
						t.Error(err)
						return
					}
					for _, o := range report.Joins {
						if o.Accepted() {
							sessions[o.Input.Player].creature = o.Creature
						}
					}
					night := set.s.Night.Dark(w.State().Tick - 1)
					if night {
						*dark += len(sessions)
					}
					for _, b := range report.Bites {
						if b.Killed {
							if night {
								*atNight++
							}
							*eaten++
						}
					}
					after := w.State()
					for _, ses := range sessions {
						if _, ok := after.Creatures[ses.creature]; ses.creature != 0 && !ok {
							*deaths++
							ses.creature = 0
						}
					}
					if after.Tick%100 == 0 {
						*samples++
						for _, c := range after.Creatures {
							switch c.Kind {
							case sim.KindPredator:
								*predators++
							case sim.KindHerbivore:
								*herbivores++
							}
						}
					}
				}
				mu.Lock()
				defer mu.Unlock()
				for i, n := range mine {
					sums[i] += n
				}
			}
			for seed := uint64(1); seed <= 12; seed++ {
				wg.Add(1)
				go play(seed)
			}
			wg.Wait()
			lived, deaths, eaten, atNight, prey, predators, herbivores, samples, dark := sums[0], sums[1], sums[2], sums[3], sums[4], sums[5], sums[6], sums[7], sums[8]
			light := lived - dark
			fmt.Printf("%-36s %-10s lives %5.0f ticks, eaten %4.2f times a day and %4.2f a night (of 1200 and 300 ticks), starved %4.2f times in 1500, %4.1f strikes at prey per 1000 ticks, %3d predators, %3d herbivores\n",
				p.name, set.name, float64(lived)/float64(max(deaths, 1)),
				1200*float64(eaten-atNight)/float64(max(light, 1)), 300*float64(atNight)/float64(max(dark, 1)),
				1500*float64(deaths-eaten)/float64(lived), 1000*float64(prey)/float64(lived), predators/samples, herbivores/samples)
		}
	}
}
