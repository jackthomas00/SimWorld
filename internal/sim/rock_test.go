package sim

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

var testRock = RockRules{Scale: 8, Share: 150}

func outcrop(p Position, stone int64) Structure {
	return Structure{Kind: StructureOutcrop, Position: p, Stone: stone}
}

// totalStone is all the stone in the world, standing or carried.
func totalStone(s WorldState) int64 {
	var n int64
	for _, st := range s.Structures {
		n += st.Stone
	}
	for _, c := range s.Creatures {
		n += c.Stone
	}
	return n
}

// Every world has its share of rock, and not much more, all of it dry.
func TestRockCoversItsShareOfDryLand(t *testing.T) {
	for seed := uint64(1); seed <= 30; seed++ {
		config := WorldConfig{Width: 64, Height: 48, Seed: seed, Water: testWater}
		rock, err := Rock(config, testRock)
		if err != nil {
			t.Fatal(err)
		}
		again := newRockMap(config, testRock)
		wet := waterFor(config)
		dry, rocky := 0, 0
		for i, r := range rock {
			p := pos(int32(i)%64, int32(i)/64)
			if r != again.at(p) {
				t.Fatalf("seed %d: drawing the map again changed %v", seed, p)
			}
			if !wet.at(p) {
				dry++
			} else if r {
				t.Fatalf("seed %d: %v is rocky and under water", seed, p)
			}
			if r {
				rocky++
			}
		}
		if share := rocky * 1000 / dry; share < 150 || share > 170 {
			t.Errorf("seed %d: %d of 1000 dry cells are rocky, want about 150", seed, share)
		}
	}
	all, err := Rock(WorldConfig{Width: 9, Height: 9}, RockRules{Scale: 4, Share: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range all {
		if !r {
			t.Fatalf("cell %d is not rocky in a world that is all rock", i)
		}
	}
	for _, none := range []RockRules{{}, {Scale: 4}, {Share: 10}} {
		if rock, err := Rock(WorldConfig{Width: 9, Height: 9}, none); err != nil || rock != nil {
			t.Errorf("%+v: got rock %v, error %v", none, rock, err)
		}
	}
}

func rockRules() Rules {
	rules := DefaultRules()
	rules.Environment.Fertility = FertilityRules{Scale: 5, Threshold: 400, Rock: testRock}
	rules.Trees = TreeRules{Floor: 12, PerTick: 2, Wood: 10}
	rules.Outcrops = OutcropRules{Floor: 10, PerTick: 2, Stone: 7}
	return rules
}

// Outcrops start on rock and nowhere else, trees and plants stay off it, and
// only outcrops that were used up are replaced.
func TestOutcropsStandOnRock(t *testing.T) {
	config := WorldConfig{Width: 24, Height: 24, RegionWidth: 24, RegionHeight: 24, InitialPlants: 60, InitialHerbivores: 20, InitialPredators: 2, Seed: 4}
	rules := rockRules()
	w, err := NewPopulatedWorld("rock", config, DefaultExperiment().Initial, WithRules(rules), WithBehavior(DefaultBehaviorRules()))
	if err != nil {
		t.Fatal(err)
	}
	ground, err := newFertilityMap(config, rules.Environment.Fertility)
	if err != nil {
		t.Fatal(err)
	}
	outcrops := func() map[EntityID]Structure {
		t.Helper()
		found := map[EntityID]Structure{}
		for _, st := range w.StructureList() {
			if rocky := ground.rock.at(st.Position); rocky != (st.Kind == StructureOutcrop) {
				t.Fatalf("%s %+v: on rock is %v", st.Kind, st, rocky)
			}
			if st.Kind == StructureOutcrop {
				if st.Stone != 7 {
					t.Fatalf("outcrop %+v, want 7 stone", st)
				}
				found[st.ID] = st
			}
		}
		for _, p := range w.PlantList() {
			if ground.rock.at(p.Position) {
				t.Fatalf("plant %+v grows on rock", p)
			}
		}
		return found
	}
	step := func(n int) {
		t.Helper()
		for range n {
			if err := w.Step(); err != nil {
				t.Fatal(err)
			}
			outcrops()
		}
	}
	before := outcrops()
	if len(before) != 10 {
		t.Fatalf("the world starts with %d outcrops, want 10", len(before))
	}
	step(50)
	if after := outcrops(); !reflect.DeepEqual(after, before) {
		t.Fatal("outcrops changed although none was missing")
	}
	for id := range before {
		if len(w.state.StructureIDs) > 15 { // 12 trees and 3 outcrops stay
			delete(w.state.Structures, id)
			w.state.StructureIDs = deleteID(w.state.StructureIDs, id)
		}
	}
	was := len(outcrops())
	step(1)
	if now := len(outcrops()); now > was+2 {
		t.Fatalf("%d outcrops appeared in one tick, want at most 2", now-was)
	}
	step(300)
	if n := len(outcrops()); n != 10 {
		t.Fatalf("%d outcrops after 300 ticks, want 10 again", n)
	}
}

func deleteID(ids []EntityID, id EntityID) []EntityID {
	var out []EntityID
	for _, other := range ids {
		if other != id {
			out = append(out, other)
		}
	}
	return out
}

func TestInvalidRockFailsTheTick(t *testing.T) {
	for name, edit := range map[string]func(*Rules){
		"scale":         func(r *Rules) { r.Environment.Fertility.Rock.Scale = -1 },
		"share":         func(r *Rules) { r.Environment.Fertility.Rock.Share = 1001 },
		"negative":      func(r *Rules) { r.Environment.Fertility.Rock.Share = -1 },
		"floor":         func(r *Rules) { r.Outcrops.Floor = -1 },
		"per tick":      func(r *Rules) { r.Outcrops.PerTick = 0 },
		"too many":      func(r *Rules) { r.Outcrops.PerTick = MaxTreesPerTick + 1 },
		"stone":         func(r *Rules) { r.Outcrops.Stone = 0 },
		"stone carried": func(r *Rules) { r.Work.StoneCarry = -1 },
	} {
		rules := rockRules()
		edit(&rules)
		if err := NewWorld("rock", stepConfig(), WithRules(rules)).Step(); err == nil {
			t.Errorf("%s: the tick ran", name)
		}
	}
}

// Stone is taken from an outcrop as wood is from a tree: what the person does
// not carry off stays, full arms take none, wood and stone do not share room,
// and an emptied outcrop is gone.
func TestGatheringStone(t *testing.T) {
	rules := WorkRules{Gather: 2, Carry: 3, WallWood: 2, StoneCarry: 5}
	w := workWorld([]Creature{carrying(personAt(pos(2, 2), 1), 3)},
		[]Structure{outcrop(pos(3, 2), 6), outcrop(pos(1, 2), 1)}, rules)
	s := w.State()
	me, big, small := s.CreatureIDs[0], s.StructureIDs[0], s.StructureIDs[1]
	for i, want := range []struct {
		target         EntityID
		result         WorkRejection
		gained, stands int64
	}{
		{big, WorkAccepted, 2, 4},
		{small, WorkAccepted, 1, 0},
		{small, WorkRejectedUnknownTarget, 0, 0},
		{big, WorkAccepted, 2, 2},
		{big, WorkRejectedStoneMax, 0, 2},
	} {
		o := stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, me, want.target)}}).Gather[0]
		if o.Phase != want.result || o.Gained != want.gained || w.State().Structures[want.target].Stone != want.stands {
			t.Fatalf("gather %d: %v, gained %d, leaving %+v; want %+v", i, o.Phase, o.Gained, w.State().Structures[want.target], want)
		}
		if n := totalStone(w.State()); n != 7 {
			t.Fatalf("gather %d: %d stone in the world, want 7", i, n)
		}
	}
	if c, _ := w.Creature(me); c.Stone != 5 || c.Wood != 3 {
		t.Fatalf("carrying %d stone and %d wood, want 5 and 3", c.Stone, c.Wood)
	}

	// A world where nobody can carry stone lets nobody take any.
	rules.StoneCarry = 0
	w = workWorld([]Creature{personAt(pos(2, 2), 1)}, []Structure{outcrop(pos(3, 2), 6)}, rules)
	s = w.State()
	if o := stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, s.CreatureIDs[0], s.StructureIDs[0])}}).Gather[0]; o.Phase != WorkRejectedStoneMax {
		t.Fatalf("gather: %v", o.Phase)
	}
}

// Two people after the last stone: one gets it, and none appears or vanishes.
func TestContestedStoneIsConserved(t *testing.T) {
	w := workWorld([]Creature{personAt(pos(2, 2), 1), personAt(pos(4, 2), 2)}, []Structure{outcrop(pos(3, 2), 1)}, DefaultRules().Work)
	s := w.State()
	report := stepWith(t, w, TickInputs{Gather: []PlayerGather{
		gatherBy(1, s.CreatureIDs[0], s.StructureIDs[0]), gatherBy(2, s.CreatureIDs[1], s.StructureIDs[0]),
	}})
	if report.Gather[0].Gained+report.Gather[1].Gained != 1 || totalStone(w.State()) != 1 || len(w.State().StructureIDs) != 0 {
		t.Fatalf("outcomes %+v leave %+v", report.Gather, w.State())
	}
}

// Nobody builds an outcrop, it blocks people and animals alike, and nobody can
// build or plant on one.
func TestOutcropsCannotBeBuiltOrEntered(t *testing.T) {
	w := workWorld([]Creature{carrying(personAt(pos(2, 2), 1), 10)}, []Structure{outcrop(pos(3, 2), 6)}, DefaultRules().Work)
	me := w.State().CreatureIDs[0]
	build := buildBy(1, me, pos(1, 2))
	build.Intent.Kind = StructureOutcrop
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{build}}).Build[0]; o.Phase != WorkRejectedUnknownKind {
		t.Errorf("build an outcrop: %v", o.Phase)
	}
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{buildBy(1, me, pos(3, 2))}}).Build[0]; o.Phase != WorkRejectedStructure {
		t.Errorf("build on an outcrop: %v", o.Phase)
	}
	if o := stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: me, To: pos(3, 2)}}}}).Move[0]; o.Succeeded() {
		t.Error("walked into an outcrop")
	}
	s := w.State()
	cells := newStructureCells(w.Config(), &s)
	for _, kind := range []EntityKind{KindPerson, KindHerbivore, KindPredator} {
		if !cells.blocks(kind, pos(3, 2)) {
			t.Errorf("an outcrop lets kind %d in", kind)
		}
	}
}

// An outcrop that cannot get an ID fails the tick and changes nothing.
func TestOutcropAllocationFailureRollsBack(t *testing.T) {
	rules := DefaultRules()
	rules.Environment = EnvironmentRules{Fertility: FertilityRules{Rock: RockRules{Scale: 4, Share: 1000}}}
	rules.Outcrops = OutcropRules{Floor: 1, PerTick: 1, Stone: 5}
	w := NewWorld("rock", stepConfig(), WithRules(rules))
	w.state.NextEntity = math.MaxUint64 - 1
	before := w.State()
	if err := w.Step(); err == nil || !strings.Contains(err.Error(), "outcrops") {
		t.Fatalf("Step error = %v, want a failed allocation", err)
	}
	if !reflect.DeepEqual(w.State(), before) {
		t.Fatal("the failed tick changed the state")
	}
}

// A session that walks up to an outcrop, uses it up and sees it replaced
// replays to the same hash at every tick.
func TestReplayReproducesStoneSession(t *testing.T) {
	config := WorldConfig{Width: 24, Height: 24, RegionWidth: 24, RegionHeight: 24, InitialPlants: 60, InitialHerbivores: 20, InitialPredators: 2, Seed: 4}
	rules := rockRules()
	rules.People.Energy = 1000 // nobody starves on the way
	live, err := NewPopulatedWorld("rock", config, DefaultExperiment().Initial, WithRules(rules), WithBehavior(DefaultBehaviorRules()))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := live.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	var records []TickRecord
	var gained int64
	for range 200 {
		s := live.State()
		var in TickInputs
		id, ok := controllers(s)[1]
		if !ok {
			in.Joins = []Join{{Player: 1}}
		} else {
			me := s.Creatures[id]
			var goal Structure
			best := int32(math.MaxInt32)
			for _, sid := range s.StructureIDs {
				st := s.Structures[sid]
				if d := max(abs32(st.Position.X-me.Position.X), abs32(st.Position.Y-me.Position.Y)); st.Kind == StructureOutcrop && d < best {
					goal, best = st, d
				}
			}
			if best <= 1 {
				in.Gather = []PlayerGather{gatherBy(1, id, goal.ID)}
			} else {
				step := func(d int32) int32 { return max(-1, min(1, d)) }
				to := pos(me.Position.X+step(goal.Position.X-me.Position.X), me.Position.Y+step(goal.Position.Y-me.Position.Y))
				in.Move = []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: id, To: to}}}
			}
		}
		rec, report, err := live.StepRecorded(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range report.Gather {
			gained += o.Gained
		}
		records = append(records, rec)
	}
	if gained < rules.Outcrops.Stone {
		t.Fatalf("gathered %d stone, want at least a whole outcrop", gained)
	}
	replayed, err := Restore(cp)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Replay(replayed, records); err != nil || n != len(records) {
		t.Fatalf("Replay = %d, %v", n, err)
	}
}

func abs32(v int32) int32 { return max(v, -v) }
