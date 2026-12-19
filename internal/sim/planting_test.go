package sim

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

// The tests here cover seeds: where people get them, and planting them.

var plantingRules = WorkRules{Gather: 1, Carry: 10, WallWood: 2, SeedCarry: 2, SeedBite: 3, SeedlingEnergy: 1}

func withSeeds(c Creature, seeds int64) Creature {
	c.Seeds = seeds
	return c
}

func TestAFullBiteGivesASeed(t *testing.T) {
	noSeeds := plantingRules
	noSeeds.SeedCarry = 0
	for name, tt := range map[string]struct {
		rules      WorkRules
		seeds      int64
		plant      int64 // its energy
		amount     int64
		want       int64
		wantEnergy int64 // what the plant has left
	}{
		"a full bite":            {plantingRules, 0, 10, 3, 1, 7},
		"the last of a plant":    {plantingRules, 0, 3, 3, 1, 0},
		"a small bite":           {plantingRules, 0, 10, 2, 0, 8},
		"no room":                {plantingRules, 2, 10, 3, 2, 7},
		"a refused bite":         {plantingRules, 0, 2, 3, 0, 2},
		"a world without seeds":  {noSeeds, 0, 10, 3, 0, 7},
		"a world without work":   {WorkRules{}, 0, 10, 3, 0, 7},
		"a bite that is too big": {plantingRules, 0, 10, 4, 0, 10},
	} {
		w := workWorld([]Creature{withSeeds(personAt(pos(2, 2), 1), tt.seeds)}, nil, tt.rules)
		plant := w.AddPlant(Plant{Position: pos(3, 3), Energy: tt.plant, Health: 1})
		stepWith(t, w, TickInputs{Feed: []PlayerFeed{{Player: 1, Intent: FeedIntent{ActorID: 1, TargetID: plant, Amount: tt.amount}}}})
		c, _ := w.Creature(1)
		if got := w.State().Plants[plant].Energy; c.Seeds != tt.want || got != tt.wantEnergy {
			t.Errorf("%s: %d seeds and a plant with %d, want %d and %d", name, c.Seeds, got, tt.want, tt.wantEnergy)
		}
	}

	// Prey gives none, and neither does an animal's own grazing.
	w := workWorld([]Creature{personAt(pos(2, 2), 1), herbivoreAt(pos(3, 3))}, nil, plantingRules)
	stepWith(t, w, TickInputs{Feed: []PlayerFeed{{Player: 1, Intent: FeedIntent{ActorID: 1, TargetID: 2}}}})
	if c, _ := w.Creature(1); c.Energy < 1000 || c.Seeds != 0 {
		t.Errorf("after eating a herbivore: %+v", c)
	}
	s := feedingState([]Creature{herbivore(1, pos(2, 2), 5)}, []Plant{{ID: 2, Position: pos(2, 2), Energy: 9, Health: 1}})
	fed, err := resolveFeeding(movementConfig(), &s, []FeedIntent{{ActorID: 1, TargetID: 2, Amount: 3}}, FeedingRules{})
	if err != nil || !fed.Outcomes[0].Accepted() {
		t.Fatalf("grazing: %+v, %v", fed, err)
	}
	if gainSeeds(&s, fed, plantingRules); s.Creatures[1].Seeds != 0 {
		t.Error("a herbivore got a seed")
	}
}

// A planted seedling is an ordinary plant, also on ground where none would
// grow by itself.
func TestPlanting(t *testing.T) {
	w := workWorld([]Creature{withSeeds(personAt(pos(2, 2), 1), 2)}, nil, plantingRules)
	w.rules.Environment = EnvironmentRules{PlantGrowth: 1, Fertility: FertilityRules{Scale: 5, Threshold: FertilityMax}}
	next := w.State().NextEntity
	if o := stepWith(t, w, TickInputs{Plant: []PlayerPlant{plantBy(1, 1, pos(3, 2))}}).Plant[0]; !o.Succeeded() {
		t.Fatalf("planting: %s", o.Reason())
	}
	if got, want := w.State().Plants[next], (Plant{ID: next, Position: pos(3, 2), Energy: 1, Health: 1}); got != want {
		t.Fatalf("seedling %+v, want %+v", got, want)
	}
	if c, _ := w.Creature(1); c.Seeds != 1 {
		t.Fatalf("%d seeds left, want 1", c.Seeds)
	}
	stepWith(t, w, TickInputs{})
	if got := w.State().Plants[next].Energy; got != 2 {
		t.Fatalf("the seedling has %d energy after a tick, want 2", got)
	}
}

func TestPlantingRejections(t *testing.T) {
	off := plantingRules
	off.SeedCarry = 0
	const me = EntityID(1)
	at := func(x, y int32) workIntents { return workIntents{plant: []PlantIntent{{ActorID: me, To: pos(x, y)}}} }
	state := func() WorldState {
		s := feedingState([]Creature{
			{ID: me, Kind: KindPerson, Controller: 1, Position: pos(0, 2), Energy: 10, Health: 1, Seeds: 1, Wood: 4},
			{ID: 2, Kind: KindPerson, Controller: 2, Position: pos(8, 8), Energy: 10, Health: 1},
			{ID: 3, Kind: KindHerbivore, Position: pos(1, 3), Energy: 10, Health: 1, Seeds: 1},
		}, []Plant{{ID: 4, Position: pos(0, 3), Energy: 1, Health: 1}})
		for i, st := range []Structure{wall(pos(0, 1)), door(pos(1, 2))} {
			st.ID = EntityID(10 + i)
			s.Structures[st.ID] = st
			s.StructureIDs = append(s.StructureIDs, st.ID)
		}
		s.NextEntity = 20
		return s
	}
	for name, tt := range map[string]struct {
		work  workIntents
		rules WorkRules
		want  WorkRejection
	}{
		"no planting here":  {at(1, 1), off, WorkRejectedNoPlanting},
		"outside":           {at(-1, 2), plantingRules, WorkRejectedOutOfBounds},
		"far away":          {at(2, 2), plantingRules, WorkRejectedOutOfReach},
		"on a wall":         {at(0, 1), plantingRules, WorkRejectedStructure},
		"in a doorway":      {at(1, 2), plantingRules, WorkRejectedStructure},
		"under a creature":  {at(1, 3), plantingRules, WorkRejectedOccupied},
		"under oneself":     {at(0, 2), plantingRules, WorkRejectedOccupied},
		"on a plant":        {at(0, 3), plantingRules, WorkRejectedPlant},
		"without seeds":     {workIntents{plant: []PlantIntent{{ActorID: 2, To: pos(7, 7)}}}, plantingRules, WorkRejectedNoSeeds},
		"herbivore":         {workIntents{plant: []PlantIntent{{ActorID: 3, To: pos(2, 3)}}}, plantingRules, WorkRejectedNotPerson},
		"twice":             {workIntents{plant: []PlantIntent{{me, pos(1, 1)}, {me, pos(1, 1)}}}, plantingRules, WorkRejectedDuplicate},
		"plant and gather":  {workIntents{plant: at(1, 1).plant, gather: []GatherIntent{{me, 10}}}, plantingRules, WorkRejectedDuplicate},
		"past a door, fine": {at(1, 1), plantingRules, WorkAccepted},
	} {
		s := state()
		result, err := resolveWork(stepConfig(), &s, tt.work, tt.rules)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Outcomes) != 1 || result.Outcomes[0].Result != tt.want {
			t.Errorf("%s: %+v, want %v", name, result.Outcomes, tt.want)
		}
		if tt.want != WorkAccepted && !reflect.DeepEqual(s, state()) {
			t.Errorf("%s: rejected planting changed the state", name)
		}
	}

	// Two walls close the corner that a wall and a door leave open to people.
	s := state()
	s.Structures[11] = Structure{ID: 11, Kind: StructureWall, Position: pos(1, 2), Wood: 2}
	result, err := resolveWork(stepConfig(), &s, at(1, 1), plantingRules)
	if err != nil || result.Outcomes[0].Result != WorkRejectedCorner {
		t.Errorf("past a closed corner: %+v, %v", result, err)
	}
}

// Two people after the same cell: exactly one gets it, whether they both
// plant or one builds there.
func TestContestedPlanting(t *testing.T) {
	to := pos(3, 2)
	var planted, built int
	for tick := range Tick(60) {
		for _, builds := range []bool{false, true} {
			s := feedingState([]Creature{
				{ID: 1, Kind: KindPerson, Controller: 1, Position: pos(2, 2), Energy: 10, Health: 1, Seeds: 1},
				{ID: 2, Kind: KindPerson, Controller: 2, Position: pos(4, 2), Energy: 10, Health: 1, Seeds: 1, Wood: 2},
			}, nil)
			s.Tick = tick
			work := workIntents{plant: []PlantIntent{{1, to}}}
			if builds {
				work.build = []BuildIntent{{ActorID: 2, To: to}}
			} else {
				work.plant = append(work.plant, PlantIntent{2, to})
			}
			if _, err := resolveWork(stepConfig(), &s, work, plantingRules); err != nil {
				t.Fatal(err)
			}
			removeDead(&s)
			switch {
			case len(s.PlantIDs)+len(s.StructureIDs) != 1:
				t.Fatalf("tick %d: %d plants and %d structures share a cell", tick, len(s.PlantIDs), len(s.StructureIDs))
			case !builds && totalSeeds(s) != 1:
				t.Fatalf("tick %d: %d seeds left, want 1", tick, totalSeeds(s))
			case !builds && s.Creatures[1].Seeds == 0:
				planted++
			case builds && s.Creatures[1].Seeds == 0:
				built++ // planted first, then built over
			}
		}
	}
	if planted < 15 || planted > 45 || built == 0 {
		t.Errorf("player 1 planted first in %d of 60 ticks, and was built over in %d", planted, built)
	}
}

func TestPlantingRulesAreValidated(t *testing.T) {
	for _, change := range []func(*WorkRules){
		func(r *WorkRules) { r.SeedCarry = -1 },
		func(r *WorkRules) { r.SeedBite = 0 },
		func(r *WorkRules) { r.SeedlingEnergy = 0 },
		func(r *WorkRules) { r.SeedlingEnergy = r.SeedBite },
	} {
		bad := plantingRules
		change(&bad)
		assertStepFails(t, workWorld(nil, nil, bad), "work: ")
	}
}

func TestPlantingAllocationFailureRollsBack(t *testing.T) {
	w := workWorld([]Creature{withSeeds(personAt(pos(2, 2), 1), 1)}, nil, plantingRules)
	w.state.NextEntity = math.MaxUint64 - 1
	before := w.State()
	_, err := w.StepWith(TickInputs{Plant: []PlayerPlant{plantBy(1, 1, pos(3, 2))}})
	if err == nil || !strings.HasPrefix(err.Error(), "work: plant") {
		t.Fatalf("err = %v, want a failed allocation", err)
	}
	if !reflect.DeepEqual(w.State(), before) {
		t.Fatal("failed planting changed the state")
	}
}
