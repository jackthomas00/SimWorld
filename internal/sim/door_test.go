package sim

import (
	"reflect"
	"testing"
)

// The tests here cover doors: structures that let people through and keep
// every animal out.

func door(p Position) Structure {
	return Structure{Kind: StructureDoor, Position: p, Wood: 3}
}

func TestDoorsLetOnlyPeopleThrough(t *testing.T) {
	// The door and a wall close the corner between (2,2) and (3,3):
	//
	//	.  D
	//	W  .
	structures := []Structure{door(pos(3, 2)), wall(pos(2, 3))}
	for _, tt := range []struct {
		who  Creature
		to   Position
		want MoveRejection
	}{
		{personAt(pos(2, 2), 1), pos(3, 2), MoveAccepted}, // into the door
		{personAt(pos(2, 2), 1), pos(3, 3), MoveAccepted}, // past it diagonally
		{personAt(pos(2, 2), 1), pos(2, 3), MoveRejectedStructure},
		{herbivoreAt(pos(2, 2)), pos(3, 2), MoveRejectedStructure},
		{herbivoreAt(pos(2, 2)), pos(3, 3), MoveRejectedCorner},
		{Creature{Kind: KindPredator, Position: pos(2, 2), Energy: 10, Health: 1}, pos(3, 2), MoveRejectedStructure},
	} {
		w := worldWith(structures, []Creature{tt.who})
		state := w.State()
		result, err := resolveMovement(w.Config(), &state, []MoveIntent{{ActorID: 1, To: tt.to}}, MovementRules{})
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Outcomes[0].Result; got != tt.want {
			t.Errorf("%v to %v: %v, want %v", tt.who.Kind, tt.to, got, tt.want)
		}
	}
}

// A person standing in a doorway can be bitten from outside; one behind the
// door, across a corner it closes, cannot.
func TestTheDoorwayIsTheWeakPoint(t *testing.T) {
	structures := []Structure{door(pos(3, 2)), wall(pos(2, 3))}
	for _, tt := range []struct {
		person, predator Position
		want             FeedRejection
	}{
		{pos(3, 2), pos(4, 2), FeedAccepted},       // in the doorway, bitten from beside it
		{pos(3, 3), pos(2, 2), FeedRejectedCorner}, // the door closes this corner for the predator
	} {
		w := worldWith(structures, []Creature{
			personAt(tt.person, 1),
			{Kind: KindPredator, Position: tt.predator, Energy: 10, Health: 1},
		})
		state := w.State()
		result, err := resolveFeeding(movementConfig(), &state, []FeedIntent{{ActorID: 2, TargetID: 1}}, FeedingRules{})
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Outcomes[0].Result; got != tt.want {
			t.Errorf("person at %v, predator at %v: %v, want %v", tt.person, tt.predator, got, tt.want)
		}
	}
	// A person reaches across the same corner: doors are open to them.
	w := worldWith(structures, []Creature{personAt(pos(2, 2), 1), herbivoreAt(pos(3, 3))})
	state := w.State()
	result, err := resolveFeeding(movementConfig(), &state, []FeedIntent{{ActorID: 1, TargetID: 2}}, FeedingRules{})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Outcomes[0].Result; got != FeedAccepted {
		t.Errorf("person strikes past a door: %v", got)
	}
}

// shelterRules keep hungry predators hunting and nothing else changing.
func shelterRules() (Rules, BehaviorRules) {
	behavior := DefaultBehaviorRules()
	behavior.PredatorSatedAt = 0 // never stop hunting
	behavior.PredatorReproduceAt = 1 << 30
	rules := DefaultRules()
	rules.Environment, rules.Aging = EnvironmentRules{}, AgingRules{}
	return rules, behavior
}

// A shelter whose fourth side is a door keeps a herbivore in and predators
// out, as four walls do.
func TestADoorClosesAShelter(t *testing.T) {
	home := pos(5, 5)
	structures := []Structure{wall(pos(4, 5)), door(pos(6, 5)), wall(pos(5, 4)), wall(pos(5, 6))}
	creatures := []Creature{
		{Kind: KindHerbivore, Position: home, Energy: 5, Health: 1},
		{Kind: KindPredator, Position: pos(4, 4), Energy: 1 << 20, Health: 1},
		{Kind: KindPredator, Position: pos(6, 6), Energy: 1 << 20, Health: 1},
		{Kind: KindPredator, Position: pos(8, 5), Energy: 1 << 20, Health: 1},
	}
	rules, behavior := shelterRules()
	w := worldWith(structures, creatures, WithRules(rules), WithBehavior(behavior))
	for range 300 {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
		if c, ok := w.Creature(1); !ok || c.Position != home {
			t.Fatalf("tick %d: sheltered herbivore is %+v (alive %v)", w.Tick(), c, ok)
		}
		for _, c := range w.CreatureList() {
			if c.Position == pos(6, 5) {
				t.Fatalf("tick %d: %v %d stands in the door", w.Tick(), c.Kind, c.ID)
			}
		}
	}
}

// A person walks into a shelter through its door, is safe inside from hungry
// predators, and walks out again.
func TestAPersonWalksThroughADoor(t *testing.T) {
	rules, behavior := shelterRules()
	rules.People.Energy = 1 << 20
	structures := []Structure{wall(pos(4, 5)), door(pos(6, 5)), wall(pos(5, 4)), wall(pos(5, 6))}
	move := func(w *World, to Position) bool {
		t.Helper()
		report := stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: 1, To: to}}}})
		return report.Move[0].Succeeded()
	}
	me := personAt(pos(7, 5), 1)
	me.Energy = 1 << 20

	w := worldWith(structures, []Creature{me}, WithRules(rules), WithBehavior(behavior))
	for _, to := range []Position{pos(6, 5), pos(5, 5), pos(6, 5), pos(7, 4)} {
		if !move(w, to) {
			t.Fatalf("tick %d: could not step to %v", w.Tick(), to)
		}
	}

	me.Position = pos(5, 5)
	predators := []Creature{
		me,
		{Kind: KindPredator, Position: pos(4, 4), Energy: 1 << 20, Health: 1},
		{Kind: KindPredator, Position: pos(6, 6), Energy: 1 << 20, Health: 1},
		{Kind: KindPredator, Position: pos(7, 5), Energy: 1 << 20, Health: 1},
	}
	w = worldWith(structures, predators, WithRules(rules), WithBehavior(behavior))
	for range 300 {
		stepWith(t, w, TickInputs{})
		if c, ok := w.Creature(1); !ok || c.Health < rules.People.Health {
			t.Fatalf("tick %d: the person inside was bitten: %+v (alive %v)", w.Tick(), c, ok)
		}
	}
}

func TestBuildingAndTakingDownDoors(t *testing.T) {
	work := WorkRules{Gather: 1, Carry: 10, WallWood: 2, DoorWood: 3}
	build := func(rules WorkRules, wood int64, kind StructureKind) (WorkRejection, WorldState) {
		t.Helper()
		w := workWorld([]Creature{carrying(personAt(pos(2, 2), 1), wood)}, nil, rules)
		in := buildBy(1, 1, pos(3, 2))
		in.Intent.Kind = kind
		report := stepWith(t, w, TickInputs{Build: []PlayerBuild{in}})
		return report.Build[0].Phase, w.State()
	}
	if got, state := build(work, 3, StructureDoor); got != WorkAccepted {
		t.Fatalf("building a door: %v", got)
	} else {
		st := state.Structures[state.StructureIDs[0]]
		if st.Kind != StructureDoor || st.Wood != 3 || state.Creatures[1].Wood != 0 {
			t.Fatalf("door %+v, carrying %d", st, state.Creatures[1].Wood)
		}
	}
	for _, tt := range []struct {
		name  string
		rules WorkRules
		wood  int64
		kind  StructureKind
		want  WorkRejection
	}{
		{"zero kind is a wall", work, 2, 0, WorkAccepted},
		{"not enough for a door", work, 2, StructureDoor, WorkRejectedNotEnoughWood},
		{"no doors in this world", WorkRules{Gather: 1, Carry: 10, WallWood: 2}, 5, StructureDoor, WorkRejectedNoDoors},
		{"trees are not built", work, 5, StructureTree, WorkRejectedUnknownKind},
		{"unknown kind", work, 5, 9, WorkRejectedUnknownKind},
	} {
		if got, _ := build(tt.rules, tt.wood, tt.kind); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}

	// A door comes down like a wall, also from the doorway itself.
	w := workWorld([]Creature{personAt(pos(3, 2), 1)}, []Structure{door(pos(3, 2))}, work)
	for range 3 {
		report := stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, 1, 2)}})
		if !report.Gather[0].Succeeded() {
			t.Fatalf("gathering from the door: %s", report.Gather[0].Reason())
		}
	}
	if c, _ := w.Creature(1); len(w.State().StructureIDs) != 0 || c.Wood != 3 || c.Position != pos(3, 2) {
		t.Fatalf("after taking the door down: %d structures, %+v", len(w.State().StructureIDs), c)
	}
}

func TestDoorWoodIsValidated(t *testing.T) {
	for _, r := range []WorkRules{
		{Gather: 1, Carry: 10, WallWood: 2, DoorWood: -1},
		{Gather: 1, Carry: 10, WallWood: 2, DoorWood: 11},
	} {
		if err := r.validate(); err == nil {
			t.Errorf("%+v: no error", r)
		}
	}
}

// A person in a doorway is part of the region inputs like any creature, and
// the region generators agree with the sequential one around them.
func TestRegionsAcceptAPersonInADoorway(t *testing.T) {
	w := woodedWorld(t, 32, 4, 200, DefaultBehaviorRules())
	state := w.State()
	doors := 0
	for _, id := range state.StructureIDs {
		st := state.Structures[id]
		if st.Kind != StructureDoor || occupiedBy(state, st.Position) {
			continue
		}
		w.AddCreature(personAt(st.Position, PlayerID(100+doors)))
		if doors++; doors == 5 {
			break
		}
	}
	if doors == 0 {
		t.Fatal("no free door")
	}
	snapshot := w.State()
	if err := validateState(w.Config(), snapshot); err != nil {
		t.Fatal(err)
	}
	rules := DefaultBehaviorRules()
	sequential, err := NewBehaviorGenerator(rules)
	if err != nil {
		t.Fatal(err)
	}
	want, err := sequential(w.Config(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	regions, err := GridRegions(32, 32, 7, 5)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := NewRegionInputs(w.Config(), snapshot, regions, HaloWidth(rules))
	if err != nil {
		t.Fatal(err)
	}
	var parts []Intents
	for _, in := range inputs {
		part, err := GenerateRegion(w.Config(), rules, in)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, part)
	}
	if got := MergeIntents(parts); !reflect.DeepEqual(got, want) {
		t.Fatal("region intents differ from sequential ones")
	}
}

func occupiedBy(state WorldState, p Position) bool {
	for _, id := range state.CreatureIDs {
		if c := state.Creatures[id]; c.IsAlive() && c.Position == p {
			return true
		}
	}
	return false
}
