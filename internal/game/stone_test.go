package game

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// stepsTo returns how many steps every cell is from the nearest goal, walking
// as people do: around water and structures, and not through closed corners.
// Cells with no way there are -1. Goals may be filled: one is reached by
// standing next to it, and is itself 0.
func (g ground) stepsTo(goals []sim.Position) []int {
	steps := make([]int, int(g.view.width)*int(g.view.height))
	for i := range steps {
		steps[i] = -1
	}
	queue := slices.Clone(goals)
	for _, p := range goals {
		steps[cellOf(p, g.view.width)] = 0
	}
	for ; len(queue) > 0; queue = queue[1:] {
		p := queue[0]
		for dy := int32(-1); dy <= 1; dy++ {
			for dx := int32(-1); dx <= 1; dx++ {
				q := sim.Position{X: p.X + dx, Y: p.Y + dy}
				if !q.InBounds(g.view.width, g.view.height) || g.blocked(q) || g.cornerClosed(p, q) || steps[cellOf(q, g.view.width)] >= 0 {
					continue
				}
				steps[cellOf(q, g.view.width)] = steps[cellOf(p, g.view.width)] + 1
				queue = append(queue, q)
			}
		}
	}
	return steps
}

// TestStoneTrips is a tuning tool, not a test: with STONE=1 it prints how far
// meadows are from stone, and how often scripted players die fetching it. Each
// starts on a fertile cell, walks the shortest way to the nearest outcrop,
// fills up, walks back and starts again from the next meadow they are put in.
// They leave with the stomach they have, run from predators within 4 cells,
// and react 2 ticks late. "By day" trips start after dawn; the others at any
// time.
//
//	STONE=1 go test ./internal/game -run TestStoneTrips -v
func TestStoneTrips(t *testing.T) {
	if os.Getenv("STONE") == "" {
		t.Skip("set STONE=1")
	}
	const size, ticks, each, late = 64, 9000, 4, 2
	s := DefaultWorldSettings()
	type result struct {
		far                          []int // steps from each fertile cell to stone
		trips, deaths, night, length int
	}
	for _, byDay := range []bool{true, false} {
		results := make([]result, 12)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := &results[i]
				w, err := NewWorld(uint64(i+1), size, s)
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
				values, _ := sim.Fertility(cp.Config, s.Fertility)
				rocky, _ := sim.Rock(cp.Config, s.Fertility.Rock)
				wet := sim.WaterAt(cp.Config)
				fertile := func(p sim.Position) bool {
					c := cellOf(p, size)
					return values[c] >= s.Fertility.Threshold && !rocky[c] && !wet(p)
				}
				type trip struct {
					ses     *session
					out     bool // on a trip
					home    sim.Position
					started sim.Tick
					held    []holdRequest
				}
				players := map[sim.PlayerID]*trip{}
				for id := sim.PlayerID(1); id <= each; id++ {
					players[id] = &trip{ses: &session{player: id}}
				}
				runner := player{runs: 4}
				var standing []sim.EntityID // when the two maps were drawn
				var toStone, toMeadow []int
				for range ticks {
					state := w.State()
					g := ground{view: newTickView(rules, cp.Config, state, sim.StateHash{}), state: state, rules: rules}
					if toStone == nil || !slices.Equal(standing, state.StructureIDs) {
						standing = state.StructureIDs
						var outcrops, meadow []sim.Position
						for _, st := range state.Structures {
							if st.Kind == sim.StructureOutcrop {
								outcrops = append(outcrops, st.Position)
							}
						}
						for c := range int32(size * size) {
							if p := (sim.Position{X: c % size, Y: c / size}); fertile(p) && !g.blocked(p) {
								meadow = append(meadow, p)
							}
						}
						toStone, toMeadow = g.stepsTo(outcrops), g.stepsTo(meadow)
						if state.Tick == 0 {
							for _, p := range meadow {
								r.far = append(r.far, toStone[cellOf(p, size)])
							}
						}
					}
					var in sim.TickInputs
					for id := sim.PlayerID(1); id <= each; id++ {
						p := players[id]
						me, ok := state.Creatures[p.ses.creature]
						if !ok {
							in.Joins = append(in.Joins, sim.Join{Player: id})
							*p = trip{ses: &session{player: id}}
							continue
						}
						morning := uint64(state.Tick)%uint64(s.Night.Cycle) < uint64(s.Night.Cycle/4)
						if !p.out && fertile(me.Position) && me.Stone == 0 && (!byDay || morning) {
							p.out, p.home, p.started = true, me.Position, state.Tick
						}
						var want holdRequest
						switch full := me.Stone >= rules.StoneCarry; {
						case p.out && full && fertile(me.Position):
							r.trips++
							r.length += int(state.Tick - p.started)
							in.Releases = append(in.Releases, sim.Release{Player: id})
							*p = trip{ses: &session{player: id}}
							continue
						default:
							goal := toMeadow
							if p.out && !full {
								goal = toStone
							}
							if run := runner.keys(g, me); run.DX != 0 || run.DY != 0 {
								want = run
							} else if p.out && !full && g.material(me.Position, sim.Creature{Wood: rules.Carry, Stone: me.Stone}) != nil {
								f := g.material(me.Position, sim.Creature{Wood: rules.Carry, Stone: me.Stone})
								q := state.Structures[f.Target].Position
								want = holdRequest{Press: &pressRequest{Kind: pressGather, X: q.X, Y: q.Y}}
							} else if p.out || !fertile(me.Position) {
								best := goal[cellOf(me.Position, size)]
								for dy := int32(-1); dy <= 1; dy++ {
									for dx := int32(-1); dx <= 1; dx++ {
										if q, ok := g.step(me.Position, dx, dy); ok && goal[cellOf(q, size)] >= 0 && goal[cellOf(q, size)] < best {
											best, want = goal[cellOf(q, size)], holdRequest{DX: dx, DY: dy}
										}
									}
								}
							} else {
								want.Use = true
							}
						}
						p.held = append(p.held, want)
						if n := len(p.held) - 1 - late; n >= 0 {
							p.ses.hold.now = p.held[n]
						}
						p.ses.move, p.ses.feed, p.ses.gather, p.ses.build, p.ses.plant = nil, nil, nil, nil, nil
						g.act(p.ses)
						if p.ses.move != nil {
							in.Move = append(in.Move, sim.PlayerMove{Player: id, Intent: sim.MoveIntent{ActorID: me.ID, To: *p.ses.move}})
						}
						if p.ses.gather != nil {
							in.Gather = append(in.Gather, sim.PlayerGather{Player: id, Intent: sim.GatherIntent{ActorID: me.ID, TargetID: p.ses.gather.Target}})
						}
						if p.ses.feed != nil {
							in.Feed = append(in.Feed, sim.PlayerFeed{Player: id, Intent: sim.FeedIntent{ActorID: me.ID, TargetID: p.ses.feed.Target, Amount: p.ses.feed.Amount}})
						}
					}
					report, err := w.StepWith(in)
					if err != nil {
						t.Error(err)
						return
					}
					for _, o := range report.Joins {
						if o.Accepted() {
							players[o.Input.Player].ses.creature = o.Creature
						}
					}
					after := w.State()
					for _, p := range players {
						if _, ok := after.Creatures[p.ses.creature]; p.ses.creature != 0 && !ok {
							if p.out {
								r.deaths++
								if s.Night.Dark(state.Tick) {
									r.night++
								}
							}
							*p = trip{ses: &session{player: p.ses.player}}
						}
					}
				}
			}()
		}
		wg.Wait()
		var all result
		for i, r := range results {
			slices.Sort(r.far)
			if byDay && len(r.far) > 0 {
				fmt.Printf("seed %2d: from a meadow to stone, %2d steps at best, %2d in the middle, %2d at worst\n", i+1, r.far[0], r.far[len(r.far)/2], r.far[len(r.far)-1])
			}
			all.far = append(all.far, r.far...)
			all.trips += r.trips
			all.deaths += r.deaths
			all.night += r.night
			all.length += r.length
		}
		slices.Sort(all.far)
		fmt.Printf("starting by day only: %v. %d trips of %.0f ticks on average, %d deaths on the way (%.1f%% of trips), %d of them at night; steps to stone: median %d, 90th percentile %d\n",
			byDay, all.trips, float64(all.length)/float64(max(all.trips, 1)), all.deaths, 100*float64(all.deaths)/float64(max(all.trips+all.deaths, 1)), all.night,
			all.far[len(all.far)/2], all.far[len(all.far)*9/10])
	}
}
