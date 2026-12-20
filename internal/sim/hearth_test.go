package sim

import (
	"testing"
)

// cookWorld is an empty world whose people get 12% of a raw plant and 25% of a
// cooked one, with a person at (2,2) and a plant at (3,2).
func cookWorld(structures ...Structure) (*World, EntityID, EntityID) {
	rules := DefaultRules()
	rules.Environment, rules.Metabolism = EnvironmentRules{}, MetabolismRules{}
	rules.Feeding.RawShare, rules.Feeding.CookedShare = 12, 25
	rules.People.Bite, rules.People.Full = 1000, 0
	w := NewWorld("cook", stepConfig(), WithRules(rules))
	me := w.AddCreature(Creature{Kind: KindPerson, Controller: 1, Position: pos(2, 2), Energy: 100, Health: 1})
	plant := w.AddPlant(Plant{Position: pos(3, 2), Energy: 500, Health: 1})
	for _, st := range structures {
		w.AddStructure(st)
	}
	return w, me, plant
}

func hearth(p Position) Structure {
	return Structure{Kind: StructureHearth, Position: p, Wood: 4, Stone: 6}
}

// The plant always gives up the whole bite. How much of it feeds a person
// depends on a hearth within reach of the person, not of the plant.
func TestCookingFeedsPeopleBetter(t *testing.T) {
	for name, tt := range map[string]struct {
		structures []Structure
		bite, want int64
	}{
		"raw":                  {nil, 225, 27},
		"beside a hearth":      {[]Structure{hearth(pos(2, 3))}, 225, 56},
		"corner to a hearth":   {[]Structure{hearth(pos(1, 1))}, 225, 56},
		"hearth by the plant":  {[]Structure{hearth(pos(4, 2))}, 225, 27},
		"past a closed corner": {[]Structure{hearth(pos(1, 1)), wall(pos(1, 2)), wall(pos(2, 1))}, 225, 27},
		"beside a bed":         {[]Structure{bed(pos(2, 3))}, 225, 27},
		"too little raw":       {nil, 8, 0},
		"a small bite cooked":  {[]Structure{hearth(pos(2, 3))}, 8, 2},
	} {
		w, me, plant := cookWorld(tt.structures...)
		o := stepWith(t, w, TickInputs{Feed: []PlayerFeed{{1, FeedIntent{ActorID: me, TargetID: plant, Amount: tt.bite}}}}).Feed[0]
		c, _ := w.Creature(me)
		if left := w.State().Plants[plant].Energy; !o.Succeeded() || o.Gained != tt.want || c.Energy != 100+tt.want || left != 500-tt.bite {
			t.Errorf("%s: gained %d (%v), now %d, plant %d; want %d", name, o.Gained, o.Reason(), c.Energy, left, tt.want)
		}
	}
}

// Shares are about people and plants: herbivores get all of a plant, and people
// all of their prey.
func TestSharesAreForPeopleEatingPlants(t *testing.T) {
	rules := FeedingRules{RawShare: 10, CookedShare: 10}
	w := worldWith(nil, []Creature{herbivoreAt(pos(2, 2)), personAt(pos(5, 5), 1), herbivoreAt(pos(5, 6))})
	plant := w.AddPlant(Plant{Position: pos(3, 2), Energy: 50, Health: 1})
	state := w.State()
	result, err := resolveFeeding(w.Config(), &state, []FeedIntent{{ActorID: 1, TargetID: plant, Amount: 40}, {ActorID: 2, TargetID: 3}}, rules)
	if err != nil || result.Outcomes[0].Gained != 40 || result.Outcomes[1].Gained != 1000 {
		t.Fatalf("%+v, %v", result.Outcomes, err)
	}
	for _, bad := range []FeedingRules{{RawShare: -1}, {RawShare: 101}, {CookedShare: -1}, {CookedShare: 101}} {
		if bad.validate() == nil {
			t.Errorf("%+v is valid", bad)
		}
	}
	// No share of a huge bite overflows.
	if got := rules.PlantGain(1<<62, false); got != (1<<62)/10 {
		t.Errorf("a tenth of 1<<62 = %d", got)
	}
}

// A hearth costs wood and stone, is solid to everyone, closes a room and gives
// back what it holds.
func TestBuildingHearths(t *testing.T) {
	me := carrying(personAt(pos(2, 2), 1), 4)
	me.Stone = 6
	w := workWorld([]Creature{me}, nil, DefaultRules().Work)
	id := w.State().CreatureIDs[0]
	build := buildBy(1, id, pos(3, 2))
	build.Intent.Kind = StructureHearth
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{build}}).Build[0]; !o.Succeeded() {
		t.Fatalf("build a hearth: %v", o.Reason())
	}
	if o := stepWith(t, w, TickInputs{Move: []PlayerMove{{1, MoveIntent{ActorID: id, To: pos(3, 2)}}}}).Move[0]; o.Succeeded() {
		t.Fatal("walked into a hearth")
	}
	made := w.State().StructureIDs[0]
	for range 10 {
		if o := stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, id, made)}}).Gather[0]; !o.Succeeded() {
			t.Fatalf("take it down: %v", o.Reason())
		}
	}
	if c, _ := w.Creature(id); c.Wood != 4 || c.Stone != 6 || len(w.State().StructureIDs) != 0 {
		t.Fatalf("left with %d wood and %d stone, and %d structures", c.Wood, c.Stone, len(w.State().StructureIDs))
	}

	rules := DefaultRules().Work
	rules.HearthWood, rules.HearthStone = 0, 0
	w = workWorld([]Creature{me}, nil, rules)
	build.Intent.ActorID = w.State().CreatureIDs[0]
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{build}}).Build[0]; o.Phase != WorkRejectedNoHearths {
		t.Fatalf("a hearth in a world without: %v", o.Phase)
	}
	rules.HearthStone = rules.StoneCarry + 1
	if rules.validate() == nil {
		t.Error("a hearth nobody can carry is valid")
	}
	if room := roomsOf(stepConfig(), append(plan("WWWW", "W..D", "WW.W"), hearth(pos(2, 3)))).At(pos(1, 1)); len(room) != 3 {
		t.Errorf("a room closed by a hearth: %v", room)
	}
}
