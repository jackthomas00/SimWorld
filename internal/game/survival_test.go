package game

import (
	"fmt"
	"os"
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
	if me.Energy >= g.rules.Full*3/4 {
		return holdRequest{}
	}
	toward := func(q sim.Position) holdRequest {
		return holdRequest{DX: sign(q.X - me.Position.X), DY: sign(q.Y - me.Position.Y), Eat: true}
	}
	if p.hunts {
		if q, d := nearest(kind(sim.KindHerbivore)); d <= DefaultViewRadius {
			return toward(q)
		}
	}
	if p.eats {
		q, d := nearest(func(e viewEntity) bool { return e.kind == viewPlant && g.state.Plants[e.id].Energy >= g.rules.Bite })
		if d <= 1 {
			return holdRequest{Eat: true}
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
	const size, ticks, each = 64, 2000, 4
	oneBite := DefaultWorldSettings()
	oneBite.PersonHealth, oneBite.BiteEvery, oneBite.PersonBite = 1, 1, 30
	settings := []struct {
		name string
		s    WorldSettings
	}{{"one bite kills", oneBite}, {"hearts", DefaultWorldSettings()}}
	players := []player{
		{name: "stands still"},
		{name: "eats, ignores predators", eats: true},
		{name: "eats, runs when one is next to them", eats: true, runs: 1, late: 2},
		{name: "eats, runs at 4 cells", eats: true, runs: 4, late: 2},
		{name: "hunts, runs at 4 cells", eats: true, hunts: true, runs: 4, late: 2},
	}
	for _, p := range players {
		for _, set := range settings {
			lived, deaths, eaten, bites, prey, predators, herbivores, samples := 0, 0, 0, 0, 0, 0, 0, 0
			for seed := uint64(1); seed <= 12; seed++ {
				w, err := NewWorld(seed, size, set.s)
				if err != nil {
					t.Fatal(err)
				}
				cp, err := w.Checkpoint()
				if err != nil {
					t.Fatal(err)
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
						lived++
						history[id] = append(history[id], p.keys(g, me))
						if n := len(history[id]) - 1 - p.late; n >= 0 {
							ses.hold.now = history[id][n]
						}
						ses.move, ses.feed = nil, nil
						g.act(ses)
						if ses.move != nil {
							in.Move = append(in.Move, sim.PlayerMove{Player: id, Intent: sim.MoveIntent{ActorID: me.ID, To: *ses.move}})
						}
						if ses.feed != nil {
							in.Feed = append(in.Feed, sim.PlayerFeed{Player: id, Intent: sim.FeedIntent{ActorID: me.ID, TargetID: ses.feed.Target, Amount: ses.feed.Amount}})
							if !g.plant(ses.feed.Target) {
								prey++
							}
						}
					}
					report, err := w.StepWith(in)
					if err != nil {
						t.Fatal(err)
					}
					for _, o := range report.Joins {
						if o.Accepted() {
							sessions[o.Input.Player].creature = o.Creature
						}
					}
					for _, b := range report.Bites {
						bites++
						if b.Killed {
							eaten++
						}
					}
					after := w.State()
					for _, ses := range sessions {
						if _, ok := after.Creatures[ses.creature]; ses.creature != 0 && !ok {
							deaths++
							ses.creature = 0
						}
					}
					if after.Tick%100 == 0 {
						samples++
						for _, c := range after.Creatures {
							switch c.Kind {
							case sim.KindPredator:
								predators++
							case sim.KindHerbivore:
								herbivores++
							}
						}
					}
				}
			}
			fmt.Printf("%-36s %-15s lives %5.0f ticks, %3.0f%% eaten, %4.1f bites and %4.1f strikes at prey per 1000 ticks, %3d predators, %3d herbivores\n",
				p.name, set.name, float64(lived)/float64(max(deaths, 1)), 100*float64(eaten)/float64(max(deaths, 1)),
				1000*float64(bites)/float64(lived), 1000*float64(prey)/float64(lived), predators/samples, herbivores/samples)
		}
	}
}
