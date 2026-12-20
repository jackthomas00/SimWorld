package sim

import "testing"

// foodWorld has a person at (2,2) with a plant at (3,2) and a store at (2,3).
// A harvest takes 120 out of a plant, and a quarter of it becomes food.
func foodWorld(plant int64, me Creature) (w *World, person, crop, store EntityID) {
	rules := DefaultRules()
	rules.Environment, rules.Metabolism = EnvironmentRules{}, MetabolismRules{}
	rules.People.Bite, rules.People.Full = 200, 1000
	rules.Work.Harvest, rules.Work.HarvestShare, rules.Work.FoodCarry = 120, 25, 100
	rules.Work.SeedBite, rules.Work.SeedlingEnergy, rules.Work.SeedCarry, rules.Work.HarvestSeeds = 75, 25, 10, 2
	w = NewWorld("food", stepConfig(), WithRules(rules))
	me.Kind, me.Controller, me.Position, me.Health = KindPerson, 1, pos(2, 2), 1
	me.Energy = max(me.Energy, 100)
	person = w.AddCreature(me)
	crop = w.AddPlant(Plant{Position: pos(3, 2), Energy: plant, Health: 1})
	store = w.AddStructure(Structure{Kind: StructureStore, Position: pos(2, 3)})
	return w, person, crop, store
}

// A plant is harvested bit by bit until nothing is left of it, and cutting a
// grown one down brings seeds, which a seedling never does.
func TestHarvestTurnsAPlantIntoFood(t *testing.T) {
	w, me, crop, _ := foodWorld(250, Creature{})
	for i, want := range []struct{ plant, food, seeds int64 }{{130, 30, 0}, {10, 60, 2}, {0, 62, 2}} {
		o := stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: crop}}}}).Gather[0]
		c, _ := w.Creature(me)
		if p := w.State().Plants[crop]; !o.Succeeded() || p.Energy != want.plant || c.Food != want.food || c.Seeds != want.seeds {
			t.Fatalf("harvest %d: %v, plant %d, food %d, seeds %d; want %+v", i, o.Reason(), p.Energy, c.Food, c.Seeds, want)
		}
	}
	o := stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: crop}}}}).Gather[0]
	if o.Phase != WorkRejectedUnknownTarget {
		t.Fatalf("harvest of a plant that is gone: %v", o.Reason())
	}

	w, me, crop, _ = foodWorld(25, Creature{})
	stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: crop}}}})
	if c, _ := w.Creature(me); c.Food != 6 || c.Seeds != 0 {
		t.Fatalf("a seedling gave %d food and %d seeds", c.Food, c.Seeds)
	}

	w, me, crop, _ = foodWorld(250, Creature{Food: 90})
	stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: crop}}}})
	o = stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: crop}}}}).Gather[0]
	if c, _ := w.Creature(me); c.Food != 100 || o.Phase != WorkRejectedFoodMax {
		t.Fatalf("with full arms: food %d, %v", c.Food, o.Reason())
	}
}

func TestPeopleEatFoodTheyCarry(t *testing.T) {
	w, me, _, _ := foodWorld(250, Creature{Food: 80})
	eat := func(n int64) IntentOutcome[PlayerFeed, FeedRejection] {
		return stepWith(t, w, TickInputs{Feed: []PlayerFeed{{1, FeedIntent{ActorID: me, TargetID: me, Amount: n}}}}).Feed[0]
	}
	if o := eat(50); !o.Succeeded() || o.Gained != 50 {
		t.Fatalf("eating: %v", o.Reason())
	}
	if c, _ := w.Creature(me); c.Energy != 150 || c.Food != 30 || c.Health != 1 {
		t.Fatalf("after a meal: %+v", c)
	}
	if o := eat(31); o.Phase != FeedRejectedNoFood {
		t.Fatalf("eating more than carried: %v", o.Reason())
	}
	if o := eat(0); o.Phase != FeedRejectedInvalidAmount {
		t.Fatalf("eating nothing: %v", o.Reason())
	}
	if o := eat(201); o.Result != InputRejectedBiteTooLarge {
		t.Fatalf("too large a bite: %v", o.Reason())
	}
}

func TestStoresKeepWhatPeoplePutIn(t *testing.T) {
	w, me, crop, store := foodWorld(250, Creature{Food: 80, Wood: 5, Stone: 4})
	use := func(in StoreIntent) WorkRejection {
		if in.ActorID = me; in.StoreID == 0 {
			in.StoreID = store
		}
		return stepWith(t, w, TickInputs{Store: []PlayerStore{{1, in}}}).Store[0].Phase
	}
	for _, tt := range []struct {
		in   StoreIntent
		want WorkRejection
	}{
		{StoreIntent{Food: 70, Wood: 5}, WorkAccepted},
		{StoreIntent{Food: 11}, WorkRejectedNotEnoughFood},
		{StoreIntent{Food: 10, Wood: 1}, WorkRejectedNotEnoughWood}, // all or nothing
		{StoreIntent{Stone: 5}, WorkRejectedNotEnoughStone},
		{StoreIntent{Food: -71}, WorkRejectedStoreLacks},
		{StoreIntent{Food: -20, Stone: 4}, WorkAccepted}, // both ways at once
		{StoreIntent{}, WorkRejectedNothing},
		{StoreIntent{StoreID: crop, Food: 1}, WorkRejectedUnknownTarget},
	} {
		if got := use(tt.in); got != tt.want {
			t.Fatalf("%+v: %v, want %v", tt.in, got, tt.want)
		}
	}
	c, _ := w.Creature(me)
	st := w.State().Structures[store]
	if c.Food != 30 || c.Wood != 0 || c.Stone != 0 || st.Food != 50 || st.Wood != 5 || st.Stone != 4 {
		t.Fatalf("person %+v, store %+v", c, st)
	}
	// Nobody carries more than they can, and nobody takes the store down.
	if use(StoreIntent{Food: -50}) != WorkAccepted || use(StoreIntent{Food: 80}) != WorkAccepted {
		t.Fatal("could not take the rest")
	}
	if o := stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: store}}}}).Gather[0]; o.Phase != WorkRejectedStore {
		t.Fatalf("taking the store down: %v", o.Reason())
	}
	w, me, _, store = foodWorld(250, Creature{Food: 60})
	if use(StoreIntent{Food: 60}) != WorkAccepted || use(StoreIntent{Food: -60}) != WorkAccepted {
		t.Fatal("in and out again")
	}
}

// Plants stop at their limit, and nothing comes up by itself in a closed room,
// while the same plants spread outside.
func TestFieldsNeedSowing(t *testing.T) {
	rules := DefaultRules()
	rules.Metabolism = MetabolismRules{}
	rules.Environment = EnvironmentRules{PlantGrowth: 7, PlantMax: 100, SeedThreshold: 90, SeedlingEnergy: 1,
		SproutAttempts: 20, SproutEnergy: 5, RoomsStayBare: true}
	config := stepConfig()
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = 16, 16, 16, 16
	w := NewWorld("field", config, WithRules(rules))
	inside := func(p Position) bool { return p.X > 2 && p.X < 7 && p.Y > 2 && p.Y < 7 }
	for x := int32(2); x <= 7; x++ {
		for y := int32(2); y <= 7; y++ {
			if !inside(pos(x, y)) {
				w.AddStructure(wall(pos(x, y)))
			}
		}
	}
	crop := w.AddPlant(Plant{Position: pos(4, 4), Energy: 50, Health: 1})
	w.AddPlant(Plant{Position: pos(12, 12), Energy: 50, Health: 1})
	for range 100 {
		stepWith(t, w, TickInputs{})
	}
	state := w.State()
	if state.Plants[crop].Energy != 100 {
		t.Fatalf("the crop grew to %d", state.Plants[crop].Energy)
	}
	in, out := 0, 0
	for _, p := range state.Plants {
		if inside(p.Position) {
			in++
		} else {
			out++
		}
	}
	if in != 1 || out < 100 {
		t.Fatalf("%d plants in the field and %d outside", in, out)
	}
}

// A tool costs wood and stone, makes harvesting and gathering faster, and wears
// out.
func TestToolsSpeedUpWorkAndWearOut(t *testing.T) {
	w, me, crop, _ := foodWorld(1000, Creature{Wood: 1, Stone: 5})
	tree := w.AddStructure(Structure{Kind: StructureTree, Position: pos(1, 2), Wood: 10})
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	cp.Rules.Work.ToolWood, cp.Rules.Work.ToolStone, cp.Rules.Work.ToolUses, cp.Rules.Work.ToolFactor = 1, 2, 2, 3
	cp.Rules.Work.FoodCarry = 1000
	if w, err = Restore(cp); err != nil {
		t.Fatal(err)
	}
	craft := func() WorkRejection {
		return stepWith(t, w, TickInputs{Make: []PlayerMake{{1, MakeIntent{ActorID: me}}}}).Make[0].Phase
	}
	gather := func(id EntityID) {
		stepWith(t, w, TickInputs{Gather: []PlayerGather{{1, GatherIntent{ActorID: me, TargetID: id}}}})
	}
	if got := craft(); got != WorkAccepted {
		t.Fatal(got)
	}
	if got := craft(); got != WorkRejectedHasTool {
		t.Fatalf("a second tool: %v", got)
	}
	gather(tree)
	gather(crop)
	c, _ := w.Creature(me)
	if c.Wood != 3 || c.Stone != 3 || c.Tool != 0 || w.State().Plants[crop].Energy != 640 {
		t.Fatalf("after two uses: %+v, plant %d", c, w.State().Plants[crop].Energy)
	}
	gather(tree)
	if c, _ = w.Creature(me); c.Wood != 4 {
		t.Fatalf("by hand: %d wood", c.Wood)
	}
	if got := craft(); got != WorkAccepted {
		t.Fatal(got)
	}
	gather(crop)
	gather(crop)
	if got := craft(); got != WorkRejectedNotEnoughStone {
		t.Fatalf("with 1 stone: %v", got)
	}
}
