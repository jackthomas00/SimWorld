package sim

import (
	"reflect"
	"testing"
)

func person(id EntityID, at Position, energy int64, health int32) Creature {
	return Creature{ID: id, Kind: KindPerson, Position: at, Controller: PlayerID(id), Energy: energy, Health: health}
}

// Bites wound a person and feed the predator nothing until the last one,
// which is a meal like any other prey.
func TestBitesWoundBeforeTheyKill(t *testing.T) {
	state := feedingState([]Creature{predator(1, pos(1, 1), 10), person(2, pos(2, 1), 30, 3)}, nil)
	bite := FeedIntent{ActorID: 1, TargetID: 2}
	for health := int32(2); health >= 0; health-- {
		result := feedForTest(t, &state, FeedingRules{}, bite)
		want := []Bite{{Predator: 1, Person: 2, Player: 2, Killed: health == 0}}
		if !reflect.DeepEqual(result.Bites, want) {
			t.Fatalf("bites = %+v, want %+v", result.Bites, want)
		}
		p, hunter, gained := state.Creatures[2], state.Creatures[1], int64(0)
		if health == 0 {
			gained = 30
		}
		if p.Health != health || hunter.Energy != 10+gained || result.Outcomes[0].Gained != gained {
			t.Fatalf("after a bite: person %+v, predator %+v, outcome %+v", p, hunter, result.Outcomes[0])
		}
		if health > 0 && p.Energy != 30 {
			t.Fatalf("a wound cost energy: %+v", p)
		}
	}
}

func TestBitesOnPeopleAreSpacedOut(t *testing.T) {
	rules := FeedingRules{PersonBiteEvery: 4}
	var bitten []Tick
	for tick := Tick(0); tick < 12; tick++ {
		state := feedingState([]Creature{
			predator(1, pos(1, 1), 10), person(2, pos(2, 1), 30, 3),
			predator(5, pos(3, 4), 10), herbivore(6, pos(4, 4), 10),
		}, nil)
		state.Tick = tick
		result := feedForTest(t, &state, rules, FeedIntent{ActorID: 1, TargetID: 2}, FeedIntent{ActorID: 5, TargetID: 6})
		switch o := feedOutcomeFor(t, result, 1); o.Result {
		case FeedAccepted:
			bitten = append(bitten, tick)
		case FeedRejectedBetweenBites:
			if state.Creatures[2].Health != 3 || len(result.Bites) != 0 {
				t.Fatalf("tick %d: a rejected bite hurt", tick)
			}
		default:
			t.Fatalf("tick %d: %v", tick, o.Result)
		}
		if !feedOutcomeFor(t, result, 5).Accepted() {
			t.Fatalf("tick %d: spacing applied to a herbivore", tick)
		}
	}
	if want := []Tick{3, 7, 11}; !reflect.DeepEqual(bitten, want) {
		t.Fatalf("bitten at %v, want %v", bitten, want)
	}
}

func TestWoundsHealOnlyWithEnergy(t *testing.T) {
	rules := PersonRules{Energy: 30, Health: 3, Bite: 1, HealEvery: 5, HealAt: 20}
	state := feedingState([]Creature{
		person(1, pos(1, 1), 30, 1), person(2, pos(3, 1), 19, 1), person(3, pos(5, 1), 30, 3), herbivore(4, pos(7, 1), 30),
	}, nil)
	for tick := range Tick(10) {
		state.Tick = tick
		if err := healPeople(&state, rules); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[EntityID]int32{1: 3, 2: 1, 3: 3, 4: 1} {
		if got := state.Creatures[id].Health; got != want {
			t.Errorf("creature %d has %d health, want %d", id, got, want)
		}
	}
}

// A hunted, healing person replays to the same hash at every tick, also from
// a checkpoint taken while they are wounded.
func TestReplayReproducesWounds(t *testing.T) {
	rules := DefaultRules()
	rules.People.Energy, rules.People.Full = 2000, 0
	rules.People.Health, rules.People.HealEvery, rules.People.HealAt = 5, 7, 1
	rules.Feeding.PersonBiteEvery = 3
	w := NewWorld("wounds", stepConfig(), WithRules(rules), WithBehavior(DefaultBehaviorRules()))
	w.AddCreature(Creature{Kind: KindPredator, Position: pos(3, 3), Energy: 25, Health: 1})
	w.AddCreature(Creature{Kind: KindPredator, Position: pos(6, 6), Energy: 25, Health: 1})

	start, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	var mid Checkpoint
	var records []TickRecord
	bites, kills := 0, 0
	for tick := range 40 {
		var in TickInputs
		if tick == 0 {
			in.Joins = []Join{{Player: 1}}
		}
		rec, report, err := w.StepRecorded(in)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, rec)
		bites += len(report.Bites)
		for _, b := range report.Bites {
			if b.Killed {
				kills++
			}
		}
		if bites > 0 && kills == 0 && mid.ID == "" {
			if mid, err = w.Checkpoint(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if bites < 2 || mid.ID == "" {
		t.Fatalf("%d bites and %d kills exercise too little", bites, kills)
	}
	for _, cp := range []Checkpoint{start, mid} {
		r, err := Restore(cp)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Replay(r, records); err != nil {
			t.Fatalf("replay from tick %d: %v", cp.State.Tick, err)
		}
		if r.StateHash() != w.StateHash() {
			t.Fatalf("replay from tick %d ends elsewhere", cp.State.Tick)
		}
	}
}

// With PersonStrike 2 a person reaches prey one cell farther, but not through
// or around walls, and nobody else does.
func TestStrikeReachesTwoCells(t *testing.T) {
	me := pos(0, 0)
	for name, tt := range map[string]struct {
		strike int32
		prey   Position
		walls  []Position
		want   FeedRejection
	}{
		"next to them":            {2, pos(1, 1), nil, FeedAccepted},
		"two away":                {2, pos(2, 0), nil, FeedAccepted},
		"two away, aslant":        {2, pos(2, 1), nil, FeedAccepted},
		"two away, diagonal":      {2, pos(2, 2), nil, FeedAccepted},
		"three away":              {2, pos(3, 0), nil, FeedRejectedOutOfReach},
		"without the rule":        {0, pos(2, 0), nil, FeedRejectedOutOfReach},
		"wall between":            {2, pos(2, 0), []Position{pos(1, 0)}, FeedRejectedCorner},
		"one way past a wall":     {2, pos(2, 1), []Position{pos(1, 0)}, FeedAccepted},
		"both ways walled":        {2, pos(2, 1), []Position{pos(1, 0), pos(1, 1)}, FeedRejectedCorner},
		"closed corner":           {2, pos(2, 2), []Position{pos(1, 0), pos(0, 1)}, FeedRejectedCorner},
		"closed corner, far side": {2, pos(2, 2), []Position{pos(2, 1), pos(1, 2)}, FeedRejectedCorner},
	} {
		state := feedingState([]Creature{person(1, me, 30, 1), herbivore(2, tt.prey, 10)}, nil)
		for i, p := range tt.walls {
			id := EntityID(10 + i)
			state.Structures[id] = Structure{ID: id, Kind: StructureWall, Position: p, Wood: 2}
			state.StructureIDs = append(state.StructureIDs, id)
			state.NextEntity = id + 1
		}
		result := feedForTest(t, &state, FeedingRules{PersonStrike: tt.strike}, FeedIntent{ActorID: 1, TargetID: 2})
		if got := result.Outcomes[0].Result; got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
	state := feedingState([]Creature{predator(1, me, 30), herbivore(2, pos(2, 0), 10)}, nil)
	result := feedForTest(t, &state, FeedingRules{PersonStrike: 2}, FeedIntent{ActorID: 1, TargetID: 2})
	if got := result.Outcomes[0].Result; got != FeedRejectedOutOfReach {
		t.Errorf("predator: %v", got)
	}
}
