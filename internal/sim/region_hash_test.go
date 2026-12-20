package sim

import (
	"reflect"
	"testing"
)

func baseRegionTask() (WorldConfig, BehaviorRules, RegionInput) {
	config := WorldConfig{Width: 20, Height: 10, RegionWidth: 5, RegionHeight: 5, InitialPlants: 3, InitialHerbivores: 2, InitialPredators: 1, Seed: 9}
	rules := DefaultBehaviorRules()
	in := RegionInput{
		Tick:   7,
		Region: Region{ID: 2, Bounds: Rect{MinX: 5, MinY: 0, MaxX: 10, MaxY: 5}},
		Window: Rect{MinX: 2, MinY: 0, MaxX: 13, MaxY: 8},
		Creatures: []Creature{
			{ID: 1, Kind: KindHerbivore, Position: Position{X: 6, Y: 1}, Energy: 10, Age: 3, Health: 1, Version: 4},
			{ID: 2, Kind: KindPredator, Position: Position{X: 3, Y: 4}, Energy: 20, Age: 5, Health: 1, Version: 6},
		},
		Plants:     []Plant{{ID: 3, Position: Position{X: 5, Y: 6}, Energy: 7, Age: 8, Health: 1, Version: 9}},
		Structures: []Structure{{ID: 4, Kind: StructureTree, Position: Position{X: 8, Y: 3}, Wood: 10, Version: 2}},
	}
	return config, rules, in
}

func TestRegionTaskHashCoversEveryField(t *testing.T) {
	want := HashRegionTask(baseRegionTask())
	tests := []struct {
		name   string
		mutate func(*WorldConfig, *BehaviorRules, *RegionInput)
	}{
		{"width", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Width++ }},
		{"height", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Height++ }},
		{"region width", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.RegionWidth++ }},
		{"region height", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.RegionHeight++ }},
		{"initial plants", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.InitialPlants++ }},
		{"initial herbivores", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.InitialHerbivores++ }},
		{"initial predators", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.InitialPredators++ }},
		{"seed", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Seed++ }},
		{"water scale", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Water.Scale++ }},
		{"lakes", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Water.Lakes++ }},
		{"rivers", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Water.Rivers++ }},
		{"river reach", func(c *WorldConfig, _ *BehaviorRules, _ *RegionInput) { c.Water.Reach++ }},
		{"sense radius", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.SenseRadius++ }},
		{"flee radius", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.FleeRadius++ }},
		{"herbivore bite", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.HerbivoreBite++ }},
		{"herbivore reproduce at", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.HerbivoreReproduceAt++ }},
		{"predator reproduce at", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.PredatorReproduceAt++ }},
		{"predator sated at", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.PredatorSatedAt++ }},
		{"herbivore spacing", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.HerbivoreSpacing++ }},
		{"herbivore sated at", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.HerbivoreSatedAt++ }},
		{"person flee radius", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.PersonFleeRadius++ }},
		{"herbivore alarm radius", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.HerbivoreAlarmRadius++ }},
		{"night cycle", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Night.Cycle++ }},
		{"night length", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Night.Length++ }},
		{"night sense", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Night.PredatorSense++ }},
		{"herbivore escape steps", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.HerbivoreEscapeSteps++ }},
		{"stroll bout", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Stroll.Bout++ }},
		{"stroll walk", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Stroll.Walk++ }},
		{"stroll step", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Stroll.StepEvery++ }},
		{"stroll follow", func(_ *WorldConfig, r *BehaviorRules, _ *RegionInput) { r.Stroll.Follow++ }},
		{"structure removed", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures = nil }},
		{"structure id", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].ID = 99 }},
		{"structure kind", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].Kind = StructureWall }},
		{"structure x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].Position.X++ }},
		{"structure y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].Position.Y++ }},
		{"structure stone", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].Stone++ }},
		{"structure wood", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].Wood++ }},
		{"structure version", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Structures[0].Version++ }},
		{"tick", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Tick++ }},
		{"region id", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Region.ID++ }},
		{"region min x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Region.Bounds.MinX++ }},
		{"region min y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Region.Bounds.MinY++ }},
		{"region max x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Region.Bounds.MaxX++ }},
		{"region max y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Region.Bounds.MaxY++ }},
		{"window min x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Window.MinX++ }},
		{"window min y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Window.MinY++ }},
		{"window max x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Window.MaxX++ }},
		{"window max y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Window.MaxY++ }},
		{"creature order", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) {
			in.Creatures[0], in.Creatures[1] = in.Creatures[1], in.Creatures[0]
		}},
		{"creature removed", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures = in.Creatures[:1] }},
		{"creature id", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].ID = 99 }},
		{"creature kind", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Kind = KindPredator }},
		{"creature x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Position.X++ }},
		{"creature y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Position.Y++ }},
		{"creature controller", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Controller++ }},
		{"creature energy", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Energy++ }},
		{"creature age", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Age++ }},
		{"creature health", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Health++ }},
		{"creature stone", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Stone++ }},
		{"creature wood", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Wood++ }},
		{"creature seeds", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Seeds++ }},
		{"creature version", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Creatures[0].Version++ }},
		{"plant removed", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants = nil }},
		{"plant id", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].ID = 99 }},
		{"plant x", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].Position.X++ }},
		{"plant y", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].Position.Y++ }},
		{"plant energy", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].Energy++ }},
		{"plant age", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].Age++ }},
		{"plant health", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].Health++ }},
		{"plant version", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) { in.Plants[0].Version++ }},
		{"entity moved between lists", func(_ *WorldConfig, _ *BehaviorRules, in *RegionInput) {
			in.Plants = append(in.Plants, Plant{ID: 2, Position: Position{X: 3, Y: 4}, Energy: 20, Age: 5, Health: 1, Version: 6})
			in.Creatures = in.Creatures[:1]
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, r, in := baseRegionTask()
			in.Creatures = append([]Creature(nil), in.Creatures...)
			in.Plants = append([]Plant(nil), in.Plants...)
			tt.mutate(&c, &r, &in)
			if HashRegionTask(c, r, in) == want {
				t.Fatal("hash did not change")
			}
		})
	}
}

func TestIntentsHashCoversEveryField(t *testing.T) {
	base := func() Intents {
		return Intents{
			Move:      []MoveIntent{{ActorID: 1, To: Position{X: 2, Y: 3}}},
			Feed:      []FeedIntent{{ActorID: 4, TargetID: 5, Amount: 6}},
			Reproduce: []ReproductionIntent{{ParentID: 7, To: Position{X: 8, Y: 9}}},
		}
	}
	want := HashIntents(base())
	tests := []struct {
		name   string
		mutate func(*Intents)
	}{
		{"move actor", func(i *Intents) { i.Move[0].ActorID++ }},
		{"move x", func(i *Intents) { i.Move[0].To.X++ }},
		{"move y", func(i *Intents) { i.Move[0].To.Y++ }},
		{"move removed", func(i *Intents) { i.Move = nil }},
		{"feed actor", func(i *Intents) { i.Feed[0].ActorID++ }},
		{"feed target", func(i *Intents) { i.Feed[0].TargetID++ }},
		{"feed amount", func(i *Intents) { i.Feed[0].Amount++ }},
		{"feed removed", func(i *Intents) { i.Feed = nil }},
		{"reproduce parent", func(i *Intents) { i.Reproduce[0].ParentID++ }},
		{"reproduce x", func(i *Intents) { i.Reproduce[0].To.X++ }},
		{"reproduce y", func(i *Intents) { i.Reproduce[0].To.Y++ }},
		{"reproduce removed", func(i *Intents) { i.Reproduce = nil }},
		{"order", func(i *Intents) {
			i.Move = append(i.Move, MoveIntent{ActorID: 0, To: Position{X: 1, Y: 1}})
			i.Move[0], i.Move[1] = i.Move[1], i.Move[0]
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := base()
			tt.mutate(&in)
			if HashIntents(in) == want {
				t.Fatal("hash did not change")
			}
		})
	}
	if HashIntents(Intents{}) != HashIntents(Intents{Move: []MoveIntent{}, Feed: []FeedIntent{}, Reproduce: []ReproductionIntent{}}) {
		t.Fatal("nil and empty lists hash differently")
	}
}

// A field added to a hashed struct must be added to its encoding (and the
// domain version bumped). This fails until the expected counts are updated,
// which is the reminder.
func TestRegionHashesCoverStructFields(t *testing.T) {
	for _, tt := range []struct {
		v    any
		want int
	}{
		{WorldConfig{}, 9},
		{WaterRules{}, 4},
		{BehaviorRules{}, 13},
		{StrollRules{}, 4},
		{NightRules{}, 3},
		{RegionInput{}, 6},
		{Region{}, 2},
		{Rect{}, 4},
		{Creature{}, 12},
		{Plant{}, 6},
		{Structure{}, 7},
		{Intents{}, 3},
		{MoveIntent{}, 2},
		{FeedIntent{}, 3},
		{ReproductionIntent{}, 2},
	} {
		if got := reflect.TypeOf(tt.v).NumField(); got != tt.want {
			t.Errorf("%T has %d fields, the region hashes encode %d: update region_hash.go (and hash.go for entities)", tt.v, got, tt.want)
		}
	}
}

// A behavior executor replaces the built-in generator, and is an execution
// setting: the world can still be checkpointed, the checkpoint does not
// carry it, and Restore takes it again.
func TestBehaviorExecutorIsAnExecutionSetting(t *testing.T) {
	e := DefaultExperiment()
	e.Config.Width, e.Config.Height, e.Config.RegionWidth, e.Config.RegionHeight = 32, 32, 32, 32
	e.Config.InitialPlants, e.Config.InitialHerbivores, e.Config.InitialPredators = 192, 51, 8
	plain, err := e.NewWorld(5)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	sequential, err := NewBehaviorGenerator(e.Behavior)
	if err != nil {
		t.Fatal(err)
	}
	executor := func(config WorldConfig, rules BehaviorRules, snapshot WorldState) (Intents, error) {
		calls++
		if rules != e.Behavior {
			t.Errorf("executor got rules %+v", rules)
		}
		return sequential(config, snapshot)
	}
	withExec, err := NewPopulatedWorld("exec", plain.Config(), e.Initial, WithRules(e.Rules), WithBehavior(e.Behavior), WithBehaviorExecutor(executor))
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if err := plain.Step(); err != nil {
			t.Fatal(err)
		}
		if err := withExec.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 20 || plain.StateHash() != withExec.StateHash() {
		t.Fatalf("executor called %d times; hashes match %v", calls, plain.StateHash() == withExec.StateHash())
	}

	cp, err := withExec.Checkpoint()
	if err != nil {
		t.Fatalf("a world with an executor cannot be checkpointed: %v", err)
	}
	restored, err := Restore(cp, WithBehaviorExecutor(executor))
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.Step(); err != nil {
		t.Fatal(err)
	}
	if calls != 21 {
		t.Fatalf("restored world did not use the executor (%d calls)", calls)
	}

	// Without WithBehavior the executor has no effect.
	none := NewWorld("none", plain.Config(), WithBehaviorExecutor(executor))
	if err := none.Step(); err != nil || calls != 21 {
		t.Fatalf("executor ran on a world without behavior rules: %v, %d calls", err, calls)
	}

	// Invalid rules fail the tick without calling the executor.
	bad := e.Behavior
	bad.SenseRadius = 0
	invalid := NewWorld("invalid", plain.Config(), WithBehavior(bad), WithBehaviorExecutor(executor))
	if err := invalid.Step(); err == nil || calls != 21 {
		t.Fatalf("invalid rules: err %v, %d calls", err, calls)
	}
}
