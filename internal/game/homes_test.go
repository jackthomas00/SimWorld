package game

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/sim"
)

// homeWorld is an empty world with a room in its corner that holds a bed, a
// tree and an outcrop. People starve there after a while.
//
//	W W W W W
//	W B . . D
//	W . T O W
//	W W W W W
func homeWorld() (w *sim.World, bed, wall sim.EntityID) {
	rules := sim.DefaultRules()
	rules.People.Energy = 60
	rules.Environment = sim.EnvironmentRules{}
	rules.Immigration = sim.ImmigrationRules{}
	config := sim.WorldConfig{Width: 40, Height: 40, RegionWidth: 40, RegionHeight: 40, Seed: 1}
	w = sim.NewWorld("home", config, sim.WithRules(rules), sim.WithBehavior(sim.DefaultBehaviorRules()))
	for y, row := range []string{"WWWWW", "WB..D", "W.TOW", "WWWWW"} {
		for x, c := range row {
			st := sim.Structure{Position: at(int32(x), int32(y)), Wood: 3}
			switch c {
			case 'W':
				st.Kind, st.Wood = sim.StructureWall, 2
			case 'D':
				st.Kind = sim.StructureDoor
			case 'T':
				st.Kind, st.Wood = sim.StructureTree, 10
			case 'O':
				st.Kind, st.Wood, st.Stone = sim.StructureOutcrop, 0, 10
			case 'B':
				st.Kind, st.Stone = sim.StructureBed, 1
			default:
				continue
			}
			id := w.AddStructure(st)
			if c == 'B' {
				bed = id
			}
			if st.Position == at(1, 3) {
				wall = id
			}
		}
	}
	return w, bed, wall
}

func (h *harness) setBed(token string, bed sim.EntityID) {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	h.s.sessions[token].bed = bed
}

func (h *harness) bed(token string) *bedJSON {
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	return h.s.bedOf(h.s.sessions[token])
}

// nextPerson ticks until the player's person is dead and the next one is there.
func (h *harness) nextPerson(token string) sim.Creature {
	h.t.Helper()
	was := h.creatureOf(token)
	for range 200 {
		h.tick(1)
		if id := h.creatureOf(token); id != 0 && id != was {
			c, _ := h.s.world.Creature(id)
			return c
		}
	}
	h.t.Fatal("no next person")
	return sim.Creature{}
}

// The whole life of a bed, over HTTP: build one, wake up in it after dying,
// and wake up elsewhere once the room is open or the bed is gone.
func TestPlayersWakeUpInTheirBed(t *testing.T) {
	w, bed, wall := homeWorld()
	h := newHarness(t, w, Options{RespawnTicks: -1})
	do := func(token, input string, ticks int) {
		t.Helper()
		for range ticks {
			if res := h.post("/game/input", token, input); res.StatusCode != http.StatusAccepted {
				t.Fatalf("%s: status %d", input, res.StatusCode)
			}
			h.tick(1)
		}
	}
	home := func(c sim.Creature) bool { return c.Position.X < 5 && c.Position.Y < 4 }

	j := h.join()
	if h.bed(j.Token) != nil {
		t.Fatal("a new player has a bed")
	}
	h.setBed(j.Token, bed) // only to start inside
	h.tick(1)
	c, _ := w.Creature(h.creatureOf(j.Token))
	if c.Position != at(1, 1) {
		t.Fatalf("started at %v, want the bed", c.Position)
	}

	// A second bed, built by hand: theirs is the one they built last.
	ids := map[sim.StructureKind]sim.EntityID{}
	for id, st := range w.State().Structures {
		ids[st.Kind] = id
	}
	do(j.Token, fmt.Sprintf(`{"gather":{"target":%d}}`, ids[sim.StructureTree]), 4)
	do(j.Token, `{"move":{"x":2,"y":1}}`, 1)
	do(j.Token, fmt.Sprintf(`{"gather":{"target":%d}}`, ids[sim.StructureOutcrop]), 8)
	do(j.Token, `{"build":{"x":1,"y":2,"bed":true}}`, 1)
	if b := h.bed(j.Token); b == nil || *b != (bedJSON{X: 1, Y: 2, Safe: true}) {
		t.Fatalf("after building: bed %+v", b)
	}
	if c := h.nextPerson(j.Token); c.Position != at(1, 2) {
		t.Fatalf("woke up at %v, want the new bed", c.Position)
	}

	// Somebody in the bed: the next cell of the room.
	other := h.join()
	h.setBed(other.Token, h.s.sessions[j.Token].bed)
	h.tick(1)
	if c, _ := w.Creature(h.creatureOf(other.Token)); !home(c) || c.Position == at(1, 2) {
		t.Fatalf("a second person appears at %v, want in the room beside the bed", c.Position)
	}

	// An open room is no home, and a mended one is again.
	do(j.Token, fmt.Sprintf(`{"gather":{"target":%d}}`, wall), 2)
	if b := h.bed(j.Token); b == nil || b.Safe {
		t.Fatalf("with a wall gone: bed %+v", b)
	}
	if c := h.nextPerson(j.Token); home(c) {
		t.Fatalf("woke up at %v in an open room", c.Position)
	}
	w.AddStructure(sim.Structure{Kind: sim.StructureWall, Position: at(1, 3), Wood: 2})
	h.tick(1)
	if b := h.bed(j.Token); b == nil || !b.Safe {
		t.Fatalf("with the wall back: bed %+v", b)
	}

	// Without the bed there is nowhere to wake up.
	h.setBed(j.Token, 9999)
	if b := h.bed(j.Token); b != nil {
		t.Fatalf("a bed that is gone: %+v", b)
	}
	if c := h.nextPerson(j.Token); home(c) {
		t.Fatalf("woke up at %v without a bed", c.Position)
	}
	if res := h.post("/game/input", j.Token, `{"build":{"x":1,"y":2,"bed":true,"door":true}}`); res.StatusCode != http.StatusBadRequest {
		t.Errorf("a bed that is a door: status %d", res.StatusCode)
	}
}

// Waking up at home is in the recording, so it replays without the sessions.
func TestWakingUpReplays(t *testing.T) {
	w, bed, _ := homeWorld()
	h := newHarness(t, w, Options{RespawnTicks: -1})
	j := h.join()
	h.setBed(j.Token, bed)
	h.tick(150)
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	records, named := loadLog(t, h.dir).Records, 0
	for _, rec := range records {
		for _, in := range rec.Inputs.Joins {
			if in.At != nil && *in.At == at(1, 1) {
				named++
			}
		}
	}
	if named < 2 {
		t.Fatalf("%d joins name the bed, want at least 2", named)
	}
	cp, err := checkpoint.Load(filepath.Join(h.dir, CheckpointFile(0)))
	if err != nil {
		t.Fatal(err)
	}
	replay, err := sim.Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sim.Replay(replay, records); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkHomes is what beds add to a tick in which something was built, with
// a bed in a room of its own for every player.
func BenchmarkHomes(b *testing.B) {
	const players = 1024
	w := sim.NewWorld("homes", sim.WorldConfig{Width: 256, Height: 256, RegionWidth: 256, RegionHeight: 256})
	s := &Server{world: w, sessions: map[string]*session{}}
	for i := range int32(players) {
		x0, y0 := i%32*8, i/32*8
		for y := y0; y < y0+5; y++ {
			for x := x0; x < x0+6; x++ {
				if x == x0 || y == y0 || x == x0+5 || y == y0+4 {
					w.AddStructure(sim.Structure{Kind: sim.StructureWall, Position: at(x, y), Wood: 2})
				}
			}
		}
		id := w.AddStructure(sim.Structure{Kind: sim.StructureBed, Position: at(x0+1, y0+1), Wood: 4, Stone: 8})
		s.sessions[fmt.Sprint(i)] = &session{bed: id}
	}
	s.state = w.State()
	for _, built := range []bool{true, false} {
		b.Run(fmt.Sprintf("built=%v", built), func(b *testing.B) {
			s.homes.update(w.Config(), s.state)
			for b.Loop() {
				if built {
					s.homes.standing = nil
				}
				s.homes.update(w.Config(), s.state)
				for _, ses := range s.sessions {
					if bed := s.bedOf(ses); bed == nil || !bed.Safe {
						b.Fatal("no bed")
					}
				}
			}
		})
	}
}
