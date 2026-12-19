package sim

import (
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

// workWorld holds people and structures, with no generator, growth or trees,
// so that only the work under test changes anything but energy.
func workWorld(people []Creature, structures []Structure, work WorkRules) *World {
	rules := DefaultRules()
	rules.Environment = EnvironmentRules{}
	rules.Work = work
	return worldWith(structures, people, WithRules(rules))
}

func carrying(c Creature, wood int64) Creature {
	c.Wood = wood
	return c
}

func tree(p Position, wood int64) Structure {
	return Structure{Kind: StructureTree, Position: p, Wood: wood}
}

func wall(p Position) Structure {
	return Structure{Kind: StructureWall, Position: p, Wood: 2}
}

func gatherBy(player PlayerID, actor, target EntityID) PlayerGather {
	return PlayerGather{Player: player, Intent: GatherIntent{ActorID: actor, TargetID: target}}
}

func buildBy(player PlayerID, actor EntityID, to Position) PlayerBuild {
	return PlayerBuild{Player: player, Intent: BuildIntent{ActorID: actor, To: to}}
}

// totalWood is all the wood in the world, standing or carried.
func totalWood(s WorldState) int64 {
	var n int64
	for _, id := range s.StructureIDs {
		n += s.Structures[id].Wood
	}
	for _, id := range s.CreatureIDs {
		n += s.Creatures[id].Wood
	}
	return n
}

func plantBy(player PlayerID, actor EntityID, to Position) PlayerPlant {
	return PlayerPlant{Player: player, Intent: PlantIntent{ActorID: actor, To: to}}
}

func totalSeeds(s WorldState) int64 {
	var n int64
	for _, id := range s.CreatureIDs {
		n += s.Creatures[id].Seeds
	}
	return n
}

func TestGatherThenBuildThenTakeDown(t *testing.T) {
	w := workWorld([]Creature{personAt(pos(2, 2), 1)}, []Structure{tree(pos(3, 2), 3)}, WorkRules{Gather: 2, Carry: 10, WallWood: 2})
	me, oak := w.State().CreatureIDs[0], w.State().StructureIDs[0]
	step := func(in TickInputs) {
		t.Helper()
		report := stepWith(t, w, in)
		for _, o := range report.Gather {
			if !o.Succeeded() {
				t.Fatalf("gather: %s", o.Reason())
			}
		}
		for _, o := range report.Build {
			if !o.Succeeded() {
				t.Fatalf("build: %s", o.Reason())
			}
		}
	}
	check := func(carried int64, structures int) {
		t.Helper()
		c, _ := w.Creature(me)
		if c.Wood != carried || len(w.State().StructureIDs) != structures {
			t.Fatalf("carrying %d with %d structures, want %d with %d", c.Wood, len(w.State().StructureIDs), carried, structures)
		}
	}

	step(TickInputs{Gather: []PlayerGather{gatherBy(1, me, oak)}})
	check(2, 1)
	// The last of the wood removes the tree.
	step(TickInputs{Gather: []PlayerGather{gatherBy(1, me, oak)}})
	check(3, 0)

	next := w.State().NextEntity
	step(TickInputs{Build: []PlayerBuild{buildBy(1, me, pos(1, 1))}})
	check(1, 1)
	if got, want := w.State().Structures[next], (Structure{ID: next, Kind: StructureWall, Position: pos(1, 1), Wood: 2}); got != want {
		t.Fatalf("wall = %+v, want %+v", got, want)
	}
	// It blocks from the next tick on.
	report := stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: me, To: pos(1, 1)}}}})
	if report.Move[0].Succeeded() {
		t.Fatal("walked into a wall")
	}
	step(TickInputs{Gather: []PlayerGather{gatherBy(1, me, next)}})
	check(3, 0)
}

func TestWorkRejections(t *testing.T) {
	rules := WorkRules{Gather: 1, Carry: 10, WallWood: 2}
	const oak, beside = EntityID(100), EntityID(101)
	// The person stands at (2,2). Walls at (1,2) and (2,1) close the corner
	// to (1,1), where a tree stands.
	state := func() WorldState {
		s := feedingState([]Creature{
			{ID: 1, Kind: KindPerson, Controller: 1, Position: pos(2, 2), Energy: 10, Health: 1, Wood: 4},
			{ID: 2, Kind: KindHerbivore, Position: pos(3, 3), Energy: 10, Health: 1, Wood: 4},
			{ID: 3, Kind: KindPerson, Controller: 2, Position: pos(6, 6), Wood: 4}, // dead
			{ID: 4, Kind: KindPerson, Controller: 3, Position: pos(0, 0), Energy: 10, Health: 1, Wood: 10},
			{ID: 5, Kind: KindPerson, Controller: 4, Position: pos(9, 9), Energy: 10, Health: 1, Wood: 1},
		}, nil)
		s.Structures = map[EntityID]Structure{}
		for id, st := range map[EntityID]Structure{
			oak: tree(pos(1, 1), 5), beside: wall(pos(1, 2)), 102: wall(pos(2, 1)), 103: tree(pos(5, 2), 5),
		} {
			st.ID = id
			s.Structures[id] = st
		}
		s.StructureIDs = []EntityID{oak, beside, 102, 103}
		s.NextEntity = 200
		return s
	}
	g := func(actor, target EntityID) workIntents {
		return workIntents{gather: []GatherIntent{{ActorID: actor, TargetID: target}}}
	}
	b := func(actor EntityID, x, y int32) workIntents {
		return workIntents{build: []BuildIntent{{ActorID: actor, To: pos(x, y)}}}
	}
	for name, tt := range map[string]struct {
		work workIntents
		want WorkRejection
	}{
		"unknown actor":         {g(50, oak), WorkRejectedUnknownActor},
		"dead actor":            {b(3, 6, 7), WorkRejectedDeadActor},
		"herbivore":             {b(2, 3, 4), WorkRejectedNotPerson},
		"gather nothing":        {g(1, 99), WorkRejectedUnknownTarget},
		"gather far away":       {g(1, 103), WorkRejectedOutOfReach},
		"gather past a corner":  {g(1, oak), WorkRejectedCorner},
		"gather with full arms": {g(4, oak), WorkRejectedCarryingMax},
		"build outside":         {b(5, 10, 9), WorkRejectedOutOfBounds},
		"build far away":        {b(1, 4, 2), WorkRejectedOutOfReach},
		"build on a wall":       {b(1, 1, 2), WorkRejectedStructure},
		"build on a creature":   {b(1, 3, 3), WorkRejectedOccupied},
		"build on oneself":      {b(1, 2, 2), WorkRejectedOccupied},
		"build without wood":    {b(5, 8, 8), WorkRejectedNotEnoughWood},
		"gather twice":          {workIntents{gather: []GatherIntent{{1, beside}, {1, 102}}}, WorkRejectedDuplicate},
		"gather and build": {workIntents{
			gather: []GatherIntent{{1, beside}}, build: []BuildIntent{{ActorID: 1, To: pos(3, 2)}},
		}, WorkRejectedDuplicate},
	} {
		t.Run(name, func(t *testing.T) {
			s := state()
			result, err := resolveWork(stepConfig(), &s, tt.work, rules)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Outcomes) != 1 || result.Outcomes[0].Result != tt.want {
				t.Fatalf("outcomes = %+v, want one %v", result.Outcomes, tt.want)
			}
			if !reflect.DeepEqual(s, state()) {
				t.Fatal("rejected work changed the state")
			}
		})
	}

	t.Run("build past a corner", func(t *testing.T) {
		s := state()
		delete(s.Structures, oak)
		s.StructureIDs = s.StructureIDs[1:]
		result, err := resolveWork(stepConfig(), &s, b(1, 1, 1), rules)
		if err != nil || result.Outcomes[0].Result != WorkRejectedCorner {
			t.Fatalf("result = %+v, %v", result, err)
		}
	})
	t.Run("world without work", func(t *testing.T) {
		s := state()
		result, err := resolveWork(stepConfig(), &s, g(1, beside), WorkRules{})
		if err != nil || result.Outcomes[0].Result != WorkRejectedDisabled {
			t.Fatalf("result = %+v, %v", result, err)
		}
	})
}

// Someone carrying all they can, walled in, can still get out. The wood they
// have no room for is lost.
func TestFullArmsCanTakeWallsDown(t *testing.T) {
	w := workWorld([]Creature{carrying(personAt(pos(0, 0), 1), 10)},
		[]Structure{wall(pos(1, 0)), wall(pos(0, 1))}, WorkRules{Gather: 1, Carry: 10, WallWood: 2})
	me, door := w.State().CreatureIDs[0], w.State().StructureIDs[0]
	for range 2 {
		if o := stepWith(t, w, TickInputs{Gather: []PlayerGather{gatherBy(1, me, door)}}).Gather[0]; !o.Succeeded() {
			t.Fatal(o.Reason())
		}
	}
	if got := totalWood(w.State()); got != 12 {
		t.Fatalf("world holds %d wood, want 12: 14 less the wall", got)
	}
	out := MoveIntent{ActorID: me, To: pos(1, 0)}
	if o := stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 1, Intent: out}}}).Move[0]; !o.Succeeded() {
		t.Fatal(o.Reason())
	}
}

func TestBuildingDestroysPlants(t *testing.T) {
	w := workWorld([]Creature{carrying(personAt(pos(2, 2), 1), 2)}, nil, DefaultRules().Work)
	me := w.State().CreatureIDs[0]
	w.AddPlant(Plant{Position: pos(3, 2), Energy: 5, Health: 1})
	w.AddPlant(Plant{Position: pos(3, 3), Energy: 5, Health: 1})
	if o := stepWith(t, w, TickInputs{Build: []PlayerBuild{buildBy(1, me, pos(3, 2))}}).Build[0]; !o.Succeeded() {
		t.Fatal(o.Reason())
	}
	s := w.State()
	if len(s.PlantIDs) != 1 || s.Plants[s.PlantIDs[0]].Position != pos(3, 3) {
		t.Fatalf("plants left = %+v", s.Plants)
	}
}

// A person moves first and works from where they end up. One who dies in the
// tick, or leaves, does no work.
func TestWorkFollowsTheOtherPhases(t *testing.T) {
	hunter := Creature{Kind: KindPredator, Position: pos(8, 7), Energy: 100, Health: 1}
	w := workWorld([]Creature{
		carrying(personAt(pos(2, 2), 1), 2), carrying(personAt(pos(8, 8), 2), 2), carrying(personAt(pos(5, 5), 3), 2), hunter,
	}, nil, DefaultRules().Work)
	ids := w.State().CreatureIDs
	w.generate = func(WorldConfig, WorldState) (Intents, error) {
		return Intents{Feed: []FeedIntent{{ActorID: ids[3], TargetID: ids[1]}}}, nil
	}
	report := stepWith(t, w, TickInputs{
		Move:     []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: ids[0], To: pos(3, 2)}}},
		Build:    []PlayerBuild{buildBy(1, ids[0], pos(4, 2)), buildBy(2, ids[1], pos(8, 9)), buildBy(3, ids[2], pos(5, 6))},
		Releases: []Release{{Player: 3}},
	})
	got := map[PlayerID]WorkRejection{}
	for _, o := range report.Build {
		got[o.Input.Player] = o.Phase
	}
	if want := map[PlayerID]WorkRejection{1: WorkAccepted, 2: WorkRejectedDeadActor, 3: WorkRejectedDeadActor}; !reflect.DeepEqual(got, want) {
		t.Fatalf("builds = %v, want %v", got, want)
	}
}

func TestWorkRulesAreValidated(t *testing.T) {
	for _, bad := range []WorkRules{
		{Gather: -1}, {Gather: 1, Carry: 1}, {Gather: 1, Carry: 1, WallWood: -1}, {Gather: 1, Carry: 1, WallWood: 2},
		{Gather: 1, Carry: 2, WallWood: 2, StoneCarry: -1},
	} {
		assertStepFails(t, workWorld(nil, nil, bad), "work: ")
	}
	// Nothing else is checked while work is off.
	if err := workWorld(nil, nil, WorkRules{Carry: -1}).Step(); err != nil {
		t.Fatal(err)
	}
}

// A wall that cannot get an ID fails the tick, and nothing is applied, not
// even the work resolved before it.
func TestWallAllocationFailureRollsBack(t *testing.T) {
	w := workWorld([]Creature{carrying(personAt(pos(2, 2), 1), 2), personAt(pos(6, 6), 2)},
		[]Structure{tree(pos(6, 7), 5)}, DefaultRules().Work)
	s := w.State()
	w.state.NextEntity = math.MaxUint64 - 1
	before := w.State()
	_, err := w.StepWith(TickInputs{
		Build:  []PlayerBuild{buildBy(1, s.CreatureIDs[0], pos(3, 2))},
		Gather: []PlayerGather{gatherBy(2, s.CreatureIDs[1], s.StructureIDs[0])},
	})
	if err == nil || !strings.HasPrefix(err.Error(), "work: wall") {
		t.Fatalf("err = %v, want a failed allocation", err)
	}
	if !reflect.DeepEqual(w.State(), before) {
		t.Fatal("failed build changed the state")
	}
}

// Two or more people who keep wanting the same thing each get a fair share,
// whatever their IDs and the order the intents arrive in.
func TestContestedWorkIsFair(t *testing.T) {
	const rounds = 3000
	rules := DefaultRules().Work
	spots := []Position{pos(2, 2), pos(4, 2), pos(3, 1)}
	for _, people := range []int{2, 3} {
		for _, what := range []string{"cell", "last wood"} {
			wins := make([]int, people)
			for tick := range Tick(rounds) {
				var creatures []Creature
				for i := range people {
					creatures = append(creatures, Creature{
						ID: EntityID(i + 1), Kind: KindPerson, Controller: PlayerID(i + 1),
						Position: spots[i], Energy: 10, Health: 1, Wood: 2,
					})
				}
				s := feedingState(creatures, nil)
				s.Tick, s.NextEntity = tick, 100
				var work workIntents
				want := WorkRejectedStructure
				if what == "cell" {
					for i := range people {
						work.build = append(work.build, BuildIntent{ActorID: EntityID(i + 1), To: pos(3, 2)})
					}
				} else {
					want = WorkRejectedUnknownTarget
					last := tree(pos(3, 2), 1)
					last.ID = 50
					s.Structures, s.StructureIDs = map[EntityID]Structure{50: last}, []EntityID{50}
					for i := range people {
						work.gather = append(work.gather, GatherIntent{ActorID: EntityID(people - i), TargetID: 50})
					}
				}
				result, err := resolveWork(stepConfig(), &s, work, rules)
				if err != nil {
					t.Fatal(err)
				}
				for i, o := range result.Outcomes {
					switch {
					case i == 0 && o.Result == WorkAccepted:
						wins[o.ActorID-1]++
					case i == 0 || o.Result != want:
						t.Fatalf("outcomes = %+v", result.Outcomes)
					}
				}
			}
			for i, n := range wins {
				share := float64(n) / rounds
				if fair := 1 / float64(people); math.Abs(share-fair) > 0.04 {
					t.Errorf("%s: person %d of %d won %.1f%%, all: %v", what, i+1, people, 100*share, wins)
				}
			}
		}
	}
}

// buildingSession has four players who walk about, take wood from what they
// stand next to and build walls at random, in an ecosystem that hunts them.
// Carrying little makes full arms common. After every tick it accounts for
// all the wood in the world.
func buildingSession(t *testing.T, w *World, ticks int, rules Rules) (records []TickRecord, checkpoints map[Tick]Checkpoint, seen map[string]int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(3, 4))
	checkpoints, seen = map[Tick]Checkpoint{}, map[string]int{}
	for range ticks {
		before := w.State()
		if before.Tick%60 == 0 {
			cp, err := w.Checkpoint()
			if err != nil {
				t.Fatal(err)
			}
			checkpoints[before.Tick] = cp
		}
		var in TickInputs
		owned := controllers(before)
		for player := PlayerID(1); player <= 4; player++ {
			id, ok := owned[player]
			if !ok {
				in.Joins = append(in.Joins, Join{Player: player})
				continue
			}
			if player == 4 && before.Tick%40 == 39 {
				in.Releases = append(in.Releases, Release{Player: player})
			}
			c := before.Creatures[id]
			near := func() Position {
				o := neighborOffsets[rng.IntN(len(neighborOffsets))]
				return pos(c.Position.X+o[0], c.Position.Y+o[1])
			}
			if rng.IntN(3) == 0 {
				in.Move = append(in.Move, PlayerMove{Player: player, Intent: MoveIntent{ActorID: id, To: near()}})
			}
			// Graze, with a bite that gives a seed, and plant what that brings.
			for _, pid := range before.PlantIDs {
				if p := before.Plants[pid]; withinReach(c.Position, p.Position) && p.Energy >= rules.Work.SeedBite {
					in.Feed = append(in.Feed, PlayerFeed{Player: player, Intent: FeedIntent{ActorID: id, TargetID: pid, Amount: rules.Work.SeedBite}})
					break
				}
			}
			if c.Seeds > 0 && rng.IntN(4) == 0 {
				in.Plant = append(in.Plant, plantBy(player, id, near()))
				continue
			}
			if rng.IntN(4) == 0 {
				b := buildBy(player, id, near())
				if rng.IntN(2) == 0 {
					b.Intent.Kind = StructureDoor
				}
				in.Build = append(in.Build, b)
				continue
			}
			for _, sid := range before.StructureIDs {
				if withinReach(c.Position, before.Structures[sid].Position) {
					in.Gather = append(in.Gather, gatherBy(player, id, sid))
					break
				}
			}
		}
		rec, report, err := w.StepRecorded(in)
		if err != nil {
			t.Fatalf("tick %d: %v", before.Tick, err)
		}
		records = append(records, rec)
		after := w.State()

		// Wood enters the world in new trees. It leaves with people who die
		// or go, and from walls taken down by people with full arms.
		want := totalWood(before)
		// Seeds enter it with bites by people who have room for one, and leave
		// it planted or with people who die or go.
		seeds := totalSeeds(before)
		for _, o := range report.Feed {
			id := o.Input.Intent.ActorID
			if !o.Succeeded() {
				continue
			}
			if _, lives := after.Creatures[id]; !lives {
				continue // what they gained went with them
			}
			if before.Creatures[id].Seeds < rules.Work.SeedCarry {
				seeds++
				seen["seed gained"]++
			} else {
				seen["no room for a seed"]++
			}
		}
		for _, o := range report.Plant {
			id := o.Input.Intent.ActorID
			if !o.Succeeded() {
				continue
			}
			seen["planted"]++
			if _, lives := after.Creatures[id]; lives {
				seeds--
			}
		}
		for _, id := range after.StructureIDs {
			if _, old := before.Structures[id]; !old && after.Structures[id].Kind == StructureTree {
				want += rules.Trees.Wood
			}
		}
		for _, id := range before.CreatureIDs {
			if _, alive := after.Creatures[id]; !alive {
				want -= before.Creatures[id].Wood
				if seeds -= before.Creatures[id].Seeds; before.Creatures[id].Seeds > 0 {
					seen["seeds lost with a person"]++
				}
				if before.Creatures[id].Wood > 0 {
					seen["wood lost with a person"]++
				}
			}
		}
		for _, o := range report.Gather {
			if !o.Succeeded() {
				continue
			}
			kind := before.Structures[o.Input.Intent.TargetID].Kind
			if room := rules.Work.Carry - before.Creatures[o.Input.Intent.ActorID].Wood; room == 0 {
				want--
				seen["wood lost to full arms"]++
			}
			if kind == StructureTree {
				seen["wood from a tree"]++
			}
			if _, stands := after.Structures[o.Input.Intent.TargetID]; !stands && kind != StructureTree {
				seen[kind.String()+" taken down"]++
			}
		}
		for _, o := range report.Build {
			if o.Succeeded() {
				seen[o.Input.Intent.built().String()+" built"]++
			}
		}
		for _, id := range after.StructureIDs {
			if st := after.Structures[id]; st.Kind == StructureDoor && occupiedBy(after, st.Position) {
				seen["person in a doorway"]++
			}
		}
		if got := totalWood(after); got != want {
			t.Fatalf("tick %d: the world holds %d wood, want %d", before.Tick, got, want)
		}
		if got := totalSeeds(after); got != seeds {
			t.Fatalf("tick %d: people hold %d seeds, want %d", before.Tick, got, seeds)
		}
	}
	return records, checkpoints, seen
}

// The exit test of gathering, building and planting: a session that does all
// three and takes walls down conserves wood and seeds, and replays from its start and
// from a checkpoint in the middle to the same hash at every tick.
func TestReplayReproducesBuildingSession(t *testing.T) {
	w := sessionWorld(t)
	rules := w.rules
	rules.People.Energy = 300
	rules.People.Full = 0 // always room for a bite, and so for a seed
	rules.Trees = TreeRules{Floor: 70, PerTick: 2, Wood: 5}
	rules.Work = WorkRules{Gather: 1, Carry: 4, WallWood: 2, DoorWood: 3, SeedCarry: 2, SeedBite: 2, SeedlingEnergy: 1}
	w.rules = rules

	records, checkpoints, seen := buildingSession(t, w, 240, rules)
	for _, what := range []string{
		"wood from a tree", "wall built", "wall taken down", "door built", "door taken down", "person in a doorway",
		"wood lost with a person", "wood lost to full arms",
		"seed gained", "no room for a seed", "planted", "seeds lost with a person",
	} {
		if seen[what] == 0 {
			t.Errorf("session too tame: no %s in %v", what, seen)
		}
	}
	t.Logf("session: %v", seen)
	for _, from := range []Tick{0, 120} {
		replay := restoreForTest(t, checkpoints[from])
		n, err := Replay(replay, records)
		if err != nil || n != 240-int(from) {
			t.Fatalf("replay from tick %d: %d ticks, %v", from, n, err)
		}
		if replay.StateHash() != w.StateHash() {
			t.Fatalf("replay from tick %d ended at a different state", from)
		}
	}
}
