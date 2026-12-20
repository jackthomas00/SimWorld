package sim

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestValidateStateRejectsInvalidStructures(t *testing.T) {
	// validValidationState has creatures at (0,0) and (1,0), and a plant at
	// (2,2).
	tree := Structure{ID: 10, Kind: StructureTree, Position: pos(3, 3), Wood: 5}
	tests := []struct {
		name   string
		mutate func(*WorldState, *Structure)
		want   string
	}{
		{"valid", func(*WorldState, *Structure) {}, ""},
		{"unknown kind", func(_ *WorldState, st *Structure) { st.Kind = 7 }, "unknown kind"},
		{"outcrop", func(_ *WorldState, st *Structure) { st.Kind, st.Wood, st.Stone = StructureOutcrop, 0, 5 }, ""},
		{"outcrop without stone", func(_ *WorldState, st *Structure) { st.Kind, st.Wood = StructureOutcrop, 0 }, "must hold stone"},
		{"outcrop with wood", func(_ *WorldState, st *Structure) { st.Kind, st.Stone = StructureOutcrop, 5 }, "must hold stone"},
		{"bed", func(_ *WorldState, st *Structure) { st.Kind, st.Stone = StructureBed, 5 }, ""},
		{"bed without its wood", func(_ *WorldState, st *Structure) { st.Kind, st.Wood, st.Stone = StructureBed, 0, 5 }, ""},
		{"hearth", func(_ *WorldState, st *Structure) { st.Kind, st.Stone = StructureHearth, 5 }, ""},
		{"empty hearth", func(_ *WorldState, st *Structure) { st.Kind, st.Wood = StructureHearth, 0 }, "must hold wood or stone"},
		{"empty bed", func(_ *WorldState, st *Structure) { st.Kind, st.Wood = StructureBed, 0 }, "must hold wood or stone"},
		{"bed with negative stone", func(_ *WorldState, st *Structure) { st.Kind, st.Stone = StructureBed, -1 }, "must hold wood or stone"},
		{"bed on an animal", func(_ *WorldState, st *Structure) { st.Kind, st.Position = StructureBed, pos(1, 0) }, "living creature 3 is inside structure 10"},
		{"tree with stone", func(_ *WorldState, st *Structure) { st.Stone = 5 }, "must hold wood"},
		{"negative stone carried", func(s *WorldState, _ *Structure) { c := s.Creatures[1]; c.Stone = -1; s.Creatures[1] = c }, "negative stone"},
		{"no wood", func(_ *WorldState, st *Structure) { st.Wood = 0 }, "must hold wood"},
		{"out of bounds", func(_ *WorldState, st *Structure) { st.Position.X = 4 }, "outside world bounds"},
		{"wrong key", func(_ *WorldState, st *Structure) { st.ID = 11 }, "does not match structure ID"},
		{"on a living creature", func(_ *WorldState, st *Structure) { st.Position = pos(1, 0) }, "living creature 3 is inside structure 10"},
		{"door on an animal", func(_ *WorldState, st *Structure) {
			st.Kind, st.Position = StructureDoor, pos(1, 0)
		}, "living creature 3 is inside structure 10"},
		{"door on a person", func(s *WorldState, st *Structure) {
			st.Kind, st.Position = StructureDoor, pos(1, 0)
			c := s.Creatures[3]
			c.Kind, c.Controller = KindPerson, 1
			s.Creatures[3] = c
		}, ""},
		{"door on a living plant", func(_ *WorldState, st *Structure) {
			st.Kind, st.Position = StructureDoor, pos(2, 2)
		}, "living plant 2 is inside structure 10"},
		{"on a living plant", func(_ *WorldState, st *Structure) { st.Position = pos(2, 2) }, "living plant 2 is inside structure 10"},
		{"on another structure", func(s *WorldState, _ *Structure) {
			s.StructureIDs = append(s.StructureIDs, 12)
			s.Structures[12] = Structure{ID: 12, Kind: StructureWall, Position: pos(3, 3), Wood: 2}
		}, "structures 10 and 12 share"},
		{"duplicate in slice", func(s *WorldState, _ *Structure) { s.StructureIDs = append(s.StructureIDs, 10) }, "duplicate ID 10"},
		{"missing from slice", func(s *WorldState, _ *Structure) { s.StructureIDs = nil }, "missing from structure ID slice"},
		{"missing from map", func(s *WorldState, _ *Structure) { s.StructureIDs = append(s.StructureIDs, 12) }, "missing from structure map"},
		{"zero ID", func(s *WorldState, _ *Structure) { s.StructureIDs = append(s.StructureIDs, 0) }, "zero ID"},
		{"NextEntity in use", func(s *WorldState, _ *Structure) { s.NextEntity = 10 }, "NextEntity 10 collides"},
		{"negative carried wood", func(s *WorldState, _ *Structure) {
			c := s.Creatures[1]
			c.Wood = -1
			s.Creatures[1] = c
		}, "negative wood"},
		{"negative seeds", func(s *WorldState, _ *Structure) {
			c := s.Creatures[1]
			c.Seeds = -1
			s.Creatures[1] = c
		}, "negative seeds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := validValidationState()
			state.NextEntity = 13
			state.StructureIDs = []EntityID{10}
			state.Structures = map[EntityID]Structure{}
			st := tree
			tt.mutate(&state, &st)
			state.Structures[10] = st

			err := validateState(validValidationConfig(), state)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("validateState: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("validateState error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestStructureSharingAnIDWithACreatureIsRejected(t *testing.T) {
	state := validValidationState()
	state.StructureIDs = []EntityID{1}
	state.Structures = map[EntityID]Structure{1: {ID: 1, Kind: StructureTree, Position: pos(3, 3), Wood: 5}}
	if err := validateState(validValidationConfig(), state); err == nil || !strings.Contains(err.Error(), "duplicates") {
		t.Fatalf("validateState error = %v, want a duplicate ID", err)
	}
}

// structureWorld has a herbivore carrying wood, a tree and a wall, and rules
// under which nothing changes by itself.
func structureWorld(opts ...WorldOption) *World {
	w := NewWorld("structures", stepConfig(), append([]WorldOption{WithRules(Rules{Reproduction: defaultReproductionRules})}, opts...)...)
	w.AddCreature(Creature{Kind: KindHerbivore, Position: pos(1, 1), Energy: 10, Health: 1, Wood: 3})
	w.AddStructure(Structure{Kind: StructureTree, Position: pos(4, 4), Wood: 10})
	w.AddStructure(Structure{Kind: StructureWall, Position: pos(2, 1), Wood: 2})
	return w
}

func TestStructuresAndWoodSurviveTicks(t *testing.T) {
	w := structureWorld()
	want := w.State()
	for range 5 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	got := w.State()
	if !reflect.DeepEqual(got.Structures, want.Structures) || !reflect.DeepEqual(got.StructureIDs, want.StructureIDs) {
		t.Fatalf("structures changed:\n got %+v\nwant %+v", got.Structures, want.Structures)
	}
	if c, _ := w.Creature(1); c.Wood != 3 {
		t.Fatalf("creature carries %d wood, want 3", c.Wood)
	}
}

// State copies share no structures with the world or with each other.
func TestStructureCopiesAreIsolated(t *testing.T) {
	w := structureWorld()
	before := w.StateHash()
	s := w.State()
	for id, st := range s.Structures {
		st.Wood++
		s.Structures[id] = st
	}
	s.StructureIDs[0], s.StructureIDs[1] = s.StructureIDs[1], s.StructureIDs[0]
	if w.StateHash() != before {
		t.Fatal("changing a state copy changed the world")
	}

	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	cp.State.StructureIDs[0] = 99
	delete(cp.State.Structures, 2)
	if restored.StateHash() != before {
		t.Fatal("changing the checkpoint changed the restored world")
	}
}

// Failed ticks leave committed structures alone, whether a generator tampered
// with its snapshot or the tick ended with a creature inside a structure.
func TestFailedTicksKeepStructures(t *testing.T) {
	w := structureWorld(WithIntentGenerator(func(_ WorldConfig, s WorldState) (Intents, error) {
		delete(s.Structures, 2)
		s.StructureIDs[0] = 99
		return Intents{}, errors.New("boom")
	}))
	assertStepFails(t, w, "intent generation")

	w = structureWorld()
	w.AddCreature(Creature{Kind: KindPredator, Position: pos(4, 4), Energy: 10, Health: 1})
	assertStepFails(t, w, "commit rejected")
}

func TestReplayWithStructures(t *testing.T) {
	live := structureWorld()
	cp, err := live.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	var records []TickRecord
	for _, in := range []TickInputs{
		{Joins: []Join{{Player: 1}}},
		{},
		{Releases: []Release{{Player: 1}}},
	} {
		rec, _, err := live.StepRecorded(in)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, rec)
	}
	replayed, err := Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Replay(replayed, records); err != nil || n != len(records) {
		t.Fatalf("Replay = %d, %v", n, err)
	}
	if !reflect.DeepEqual(replayed.State(), live.State()) {
		t.Fatal("replayed state differs")
	}
}
