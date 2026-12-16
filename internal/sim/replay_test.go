package sim

import (
	"errors"
	"math/rand/v2"
	"testing"
)

// sessionWorld is a 24x24 default ecosystem. People start with 30 energy
// there, so they starve or are eaten during a short session.
func sessionWorld(t *testing.T) *World {
	t.Helper()
	e := DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * 24 * 24 / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants)
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = 24, 24, 24, 24
	config.Seed = 11

	w, err := NewPopulatedWorld("session", config, e.Initial, WithRules(e.Rules), WithBehavior(e.Behavior))
	if err != nil {
		t.Fatalf("NewPopulatedWorld: %v", err)
	}
	return w
}

type session struct {
	records     []TickRecord
	checkpoints map[Tick]Checkpoint
	joins       int // accepted
	deaths      int // people who died
	hunted      int // herbivores people ate
	moves       int // accepted player moves
}

// playSession drives three players the way a game server would: a player
// with no person joins, a player with one walks and eats, herbivores before
// plants, and player 3 leaves every 25 ticks. Some inputs are invalid on purpose.
// Every tick is recorded, and a checkpoint is kept at each tick in keep.
func playSession(t *testing.T, w *World, ticks int, keep ...Tick) session {
	t.Helper()
	rng := rand.New(rand.NewPCG(7, 8))
	s := session{checkpoints: map[Tick]Checkpoint{}}
	wanted := map[Tick]bool{}
	for _, k := range keep {
		wanted[k] = true
	}

	for range ticks {
		if wanted[w.Tick()] {
			cp, err := w.Checkpoint()
			if err != nil {
				t.Fatal(err)
			}
			s.checkpoints[w.Tick()] = cp
		}
		state := w.State()
		owned := controllers(state)

		var in TickInputs
		for player := PlayerID(1); player <= 3; player++ {
			id, ok := owned[player]
			if !ok {
				in.Joins = append(in.Joins, Join{Player: player})
				continue
			}
			if player == 3 && state.Tick%25 == 0 {
				in.Releases = append(in.Releases, Release{Player: player})
				continue
			}
			c := state.Creatures[id]
			o := neighborOffsets[rng.IntN(len(neighborOffsets))]
			in.Move = append(in.Move, PlayerMove{Player: player, Intent: MoveIntent{ActorID: id, To: pos(c.Position.X+o[0], c.Position.Y+o[1])}})
			fed := false
			for _, hid := range state.CreatureIDs {
				if h := state.Creatures[hid]; h.Kind == KindHerbivore && withinReach(c.Position, h.Position) {
					in.Feed = append(in.Feed, PlayerFeed{Player: player, Intent: FeedIntent{ActorID: id, TargetID: hid}})
					fed = true
					break
				}
			}
			for _, pid := range state.PlantIDs {
				if fed {
					break
				}
				if p := state.Plants[pid]; p.IsAlive() && withinReach(c.Position, p.Position) {
					in.Feed = append(in.Feed, PlayerFeed{Player: player, Intent: FeedIntent{ActorID: id, TargetID: pid, Amount: 3}})
					break
				}
			}
			// Invalid on purpose: another player's creature, and a zero player.
			in.Move = append(in.Move, PlayerMove{Player: player%3 + 1, Intent: MoveIntent{ActorID: id, To: c.Position}})
		}
		in.Joins = append(in.Joins, Join{Player: NoPlayer})

		rec, report, err := w.StepRecorded(in)
		if err != nil {
			t.Fatalf("tick %d: %v", state.Tick, err)
		}
		s.records = append(s.records, rec)
		for _, o := range report.Joins {
			if o.Accepted() {
				s.joins++
			}
		}
		for _, o := range report.Move {
			if o.Accepted() {
				s.moves++
			}
		}
		for _, o := range report.Feed {
			if o.Succeeded() && o.Input.Intent.Amount == 0 {
				s.hunted++
			}
		}
		released := map[PlayerID]bool{}
		for _, o := range report.Releases {
			if o.Accepted() {
				released[o.Input.Player] = true
			}
		}
		for player, id := range owned {
			if _, alive := w.Creature(id); !alive && !released[player] {
				s.deaths++
			}
		}
	}
	return s
}

func restoreForTest(t *testing.T, cp Checkpoint) *World {
	t.Helper()
	w, err := Restore(cp)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	return w
}

// The exit test of G1 and of G2's people: a scripted session with joins,
// hunting, deaths, respawns and leaving replays from a checkpoint plus its records to the same hash at
// every tick, from the start and from a checkpoint taken mid-session.
func TestReplayReproducesSession(t *testing.T) {
	w := sessionWorld(t)
	s := playSession(t, w, 120, 0, 60)
	if s.deaths == 0 || s.joins <= 3 || s.moves == 0 || s.hunted == 0 {
		t.Fatalf("session too tame to test replay: %d deaths, %d accepted joins, %d accepted moves, %d herbivores eaten", s.deaths, s.joins, s.moves, s.hunted)
	}
	for i, rec := range s.records {
		if rec.Tick != Tick(i) {
			t.Fatalf("record %d is for tick %d", i, rec.Tick)
		}
	}

	for _, from := range []Tick{0, 60} {
		replay := restoreForTest(t, s.checkpoints[from])
		n, err := Replay(replay, s.records)
		if err != nil {
			t.Fatalf("replay from tick %d: %v", from, err)
		}
		if want := 120 - int(from); n != want {
			t.Fatalf("replay from tick %d replayed %d ticks, want %d", from, n, want)
		}
		if replay.StateHash() != w.StateHash() {
			t.Fatalf("replay from tick %d ended at a different state", from)
		}
	}
}

func TestReplayDetectsBadLogs(t *testing.T) {
	w := sessionWorld(t)
	s := playSession(t, w, 60, 0)
	clone := func() []TickRecord { return append([]TickRecord(nil), s.records...) }

	tests := []struct {
		name    string
		records func() []TickRecord
		want    error
		matched int
	}{
		{"tampered hash", func() []TickRecord {
			r := clone()
			r[30].Hash[0] ^= 1
			return r
		}, ErrReplayDiverged, 30},
		// A join for a new player adds a person, which changes state.
		{"tampered inputs", func() []TickRecord {
			r := clone()
			r[30].Inputs.Joins = append(append([]Join(nil), r[30].Inputs.Joins...), Join{Player: 99})
			return r
		}, ErrReplayDiverged, 30},
		{"missing record", func() []TickRecord {
			r := clone()
			return append(r[:30:30], r[31:]...)
		}, ErrLogGap, 30},
		{"duplicate record", func() []TickRecord {
			r := clone()
			return append(r[:31:31], r[30:]...)
		}, ErrLogGap, 31},
		{"log starts late", func() []TickRecord { return clone()[5:] }, ErrLogGap, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replay := restoreForTest(t, s.checkpoints[0])
			n, err := Replay(replay, tt.records())
			if !errors.Is(err, tt.want) {
				t.Fatalf("Replay error = %v, want %v", err, tt.want)
			}
			if n != tt.matched {
				t.Fatalf("Replay matched %d ticks, want %d", n, tt.matched)
			}
		})
	}
}

func TestStepRecordedFailedTickHasNoRecord(t *testing.T) {
	rules := DefaultRules()
	rules.Movement.EnergyCost = -1
	w, _ := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))}, WithRules(rules))

	rec, report, err := w.StepRecorded(TickInputs{Joins: []Join{{Player: 1}}})
	if err == nil {
		t.Fatal("StepRecorded succeeded, want a movement failure")
	}
	if rec.Tick != 0 || rec.Hash != (StateHash{}) || len(rec.Inputs.Joins) != 0 || len(report.Joins) != 0 {
		t.Fatalf("failed tick returned a record %+v or report %+v", rec, report)
	}
}

// A record stores inputs in canonical order, so the same inputs submitted in
// any order produce the same record.
func TestStepRecordedStoresCanonicalInputs(t *testing.T) {
	a, _ := inputWorld(t, []Creature{herbivoreAt(pos(1, 1)), herbivoreAt(pos(5, 5))})
	b, _ := inputWorld(t, []Creature{herbivoreAt(pos(1, 1)), herbivoreAt(pos(5, 5))})

	ra, _, err := a.StepRecorded(TickInputs{Joins: []Join{{Player: 2}, {Player: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	rb, _, err := b.StepRecorded(TickInputs{Joins: []Join{{Player: 1}, {Player: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	if ra.Hash != rb.Hash || ra.Inputs.Joins[0].Player != 1 || rb.Inputs.Joins[0].Player != 1 {
		t.Fatalf("records differ: %+v vs %+v", ra, rb)
	}
}
