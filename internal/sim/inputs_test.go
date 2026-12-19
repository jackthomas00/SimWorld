package sim

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func herbivoreAt(p Position) Creature {
	return Creature{Kind: KindHerbivore, Position: p, Energy: 1000, Health: 1}
}

// inputWorld builds a 10x10 world holding the given creatures.
func inputWorld(t *testing.T, creatures []Creature, opts ...WorldOption) (*World, []EntityID) {
	t.Helper()
	w := NewWorld("inputs", stepConfig(), opts...)
	ids := make([]EntityID, len(creatures))
	for i, c := range creatures {
		ids[i] = w.AddCreature(c)
	}
	return w, ids
}

func stepWith(t *testing.T, w *World, in TickInputs) TickReport {
	t.Helper()
	report, err := w.StepWith(in)
	if err != nil {
		t.Fatalf("StepWith: %v", err)
	}
	return report
}

// personAt is a hungry person of player.
func personAt(p Position, player PlayerID) Creature {
	return Creature{Kind: KindPerson, Position: p, Controller: player, Energy: 30, Health: 1}
}

func TestJoinPlacesAPerson(t *testing.T) {
	w, _ := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))})
	next := w.State().NextEntity
	plants := len(w.State().PlantIDs)

	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})

	if len(report.Joins) != 1 || !report.Joins[0].Accepted() || report.Joins[0].Creature != next {
		t.Fatalf("join outcome = %+v, want person %d", report.Joins, next)
	}
	// It pays its first tick's upkeep like anyone alive.
	rules := DefaultRules()
	c, ok := w.Creature(next)
	if !ok || c.Kind != KindPerson || c.Controller != 1 || c.Energy != rules.People.Energy-rules.Metabolism.Person || c.Wood != 0 {
		t.Fatalf("person = %+v (alive %v)", c, ok)
	}
	if len(w.State().CreatureIDs) != 2 || len(w.State().PlantIDs) < plants {
		t.Fatalf("joining cost the world something: %+v", w.State())
	}
	// People do not age.
	for range 5 {
		stepWith(t, w, TickInputs{})
	}
	if c, _ := w.Creature(next); c.Age != 0 {
		t.Fatalf("person aged to %d", c.Age)
	}
}

// People appear on free cells, away from predators while there is such a
// cell, and lower player IDs are served first when there are too few.
func TestJoinsFindFreeCells(t *testing.T) {
	// 10x10 with every cell filled except (0,0) and (9,9), and a predator at
	// (8,9). Only (0,0) is clear of it.
	w, _ := inputWorld(t, []Creature{{Kind: KindPredator, Position: pos(8, 9), Energy: 1000, Health: 1}})
	for y := range int32(10) {
		for x := range int32(10) {
			if p := pos(x, y); p != pos(0, 0) && p != pos(9, 9) && p != pos(8, 9) {
				w.AddStructure(Structure{Kind: StructureTree, Position: p, Wood: 1})
			}
		}
	}

	next := w.State().NextEntity
	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 9}, {Player: 4}, {Player: 6}}})

	want := []InputOutcome[Join]{
		{Input: Join{Player: 4}, Creature: next},
		{Input: Join{Player: 6}, Creature: next + 1},
		{Input: Join{Player: 9}, Result: InputRejectedNoFreeCell},
	}
	if !reflect.DeepEqual(report.Joins, want) {
		t.Fatalf("joins = %+v, want %+v", report.Joins, want)
	}
	for id, at := range map[EntityID]Position{next: pos(0, 0), next + 1: pos(9, 9)} {
		if c, _ := w.Creature(id); c.Position != at {
			t.Fatalf("person %d at %v, want %v", id, c.Position, at)
		}
	}
}

// Spawns are spread over the world, and where one player lands does not
// depend on who else joins... only on their place in the tick's joins.
func TestSpawnsAreSpreadOut(t *testing.T) {
	seen := map[Position]bool{}
	for tick := range 40 {
		w, _ := inputWorld(t, nil)
		w.state.Tick = Tick(tick)
		report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}, {Player: 2}, {Player: 3}}})
		for _, o := range report.Joins {
			c, _ := w.Creature(o.Creature)
			seen[c.Position] = true
		}
	}
	// 120 draws over 100 cells hit about 70 of them.
	if len(seen) < 55 {
		t.Fatalf("120 spawns landed on only %d cells", len(seen))
	}
}

func TestWorldWithoutPeopleRefusesJoins(t *testing.T) {
	rules := DefaultRules()
	rules.People = PersonRules{}
	w, _ := inputWorld(t, nil, WithRules(rules))
	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
	if got := report.Joins[0].Result; got != InputRejectedNoPeople {
		t.Fatalf("join = %v, want %v", got, InputRejectedNoPeople)
	}
}

func TestPersonRulesAreValidated(t *testing.T) {
	for _, bad := range []PersonRules{
		{Energy: -1}, {Energy: 1, Bite: 1}, {Energy: 1, Health: 1}, {Energy: 1, Health: 1, Bite: 1, Full: -1},
		{Energy: 1, Health: 1, Bite: 1, HealEvery: -1}, {Energy: 1, Health: 1, Bite: 1, HealAt: -1},
		{Energy: 1, Health: 1, Bite: 1, SpawnClearance: -1}, {Energy: 1, Health: 1, Bite: 1, SpawnClearance: MaxSenseRadius + 1},
	} {
		rules := DefaultRules()
		rules.People = bad
		w, _ := inputWorld(t, nil, WithRules(rules))
		if _, err := w.StepWith(TickInputs{Joins: []Join{{Player: 1}}}); err == nil || !strings.HasPrefix(err.Error(), "inputs: person") {
			t.Errorf("%+v: err = %v", bad, err)
		}
	}
	rules := DefaultRules()
	rules.Metabolism.Person = -1
	w, _ := inputWorld(t, nil, WithRules(rules))
	assertStepFails(t, w, "environment")
}

// A join that cannot get an ID fails the tick, and nothing is applied.
func TestJoinAllocationFailureRollsBack(t *testing.T) {
	w, _ := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))})
	w.state.NextEntity = 1 // taken by the herbivore
	before := w.State()
	if _, err := w.StepWith(TickInputs{Joins: []Join{{Player: 1}}}); err == nil || !strings.HasPrefix(err.Error(), "inputs: joins") {
		t.Fatalf("err = %v, want a failed allocation", err)
	}
	if !reflect.DeepEqual(w.State(), before) {
		t.Fatal("failed join changed the state")
	}
}

func TestControlChangeRejections(t *testing.T) {
	w, _ := inputWorld(t, []Creature{personAt(pos(0, 0), 1), herbivoreAt(pos(2, 2))})
	before := w.State()

	report := stepWith(t, w, TickInputs{
		Joins:    []Join{{Player: 0}, {Player: 1}, {Player: 2}, {Player: 2}, {Player: 3}},
		Releases: []Release{{Player: 3}, {Player: 4}},
	})

	wantJoins := []InputResult{
		InputRejectedNoPlayer,
		InputRejectedAlreadyControls,
		InputRejectedMultipleControlChanges, // two joins from player 2
		InputRejectedMultipleControlChanges,
		InputRejectedMultipleControlChanges, // a join and a release from player 3
	}
	for i, o := range report.Joins {
		if o.Result != wantJoins[i] {
			t.Fatalf("join %d (player %d) = %v, want %v", i, o.Input.Player, o.Result, wantJoins[i])
		}
	}
	wantReleases := []InputResult{InputRejectedMultipleControlChanges, InputRejectedControlsNothing}
	for i, o := range report.Releases {
		if o.Result != wantReleases[i] {
			t.Fatalf("release %d (player %d) = %v, want %v", i, o.Input.Player, o.Result, wantReleases[i])
		}
	}

	// Rejected control changes neither add nor remove anyone.
	after := w.State()
	if !reflect.DeepEqual(after.CreatureIDs, before.CreatureIDs) || after.NextEntity < before.NextEntity {
		t.Fatalf("creatures %v -> %v after rejected inputs", before.CreatureIDs, after.CreatureIDs)
	}
}

// A release takes the person out of the world at once: they do not act, block
// a cell or feed a predator in the tick of the release.
func TestReleaseRemovesPerson(t *testing.T) {
	w, ids := inputWorld(t, []Creature{
		personAt(pos(3, 3), 1),
		{Kind: KindPredator, Position: pos(3, 4), Energy: 10, Health: 1},
		personAt(pos(2, 3), 2),
	}, WithBehavior(DefaultBehaviorRules()))
	mine := w.state.Creatures[ids[0]]
	mine.Wood = 7
	w.state.Creatures[ids[0]] = mine

	report := stepWith(t, w, TickInputs{
		Releases: []Release{{Player: 1}},
		Move: []PlayerMove{
			{Player: 1, Intent: MoveIntent{ActorID: ids[0], To: pos(4, 3)}},
			{Player: 2, Intent: MoveIntent{ActorID: ids[2], To: pos(3, 3)}},
		},
	})

	if o := report.Releases[0]; !o.Accepted() || o.Creature != ids[0] {
		t.Fatalf("release outcome = %+v, want accepted for creature %d", o, ids[0])
	}
	if _, ok := w.Creature(ids[0]); ok {
		t.Fatal("the released person is still in the world")
	}
	if got := report.Move[0].Phase; got != MoveRejectedDeadActor {
		t.Fatalf("released person's move = %v, want %v", got, MoveRejectedDeadActor)
	}
	if !report.Move[1].Succeeded() {
		t.Fatalf("move into the freed cell: %s", report.Move[1].Reason())
	}
	// The player can join again.
	report = stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
	if !report.Joins[0].Accepted() {
		t.Fatalf("re-join: %v", report.Joins[0].Result)
	}
}

// Inputs are checked against S_t: a person placed in tick t takes its player's
// intents from tick t+1 on.
func TestControlTakesEffectNextTick(t *testing.T) {
	w, _ := inputWorld(t, nil)
	id := w.State().NextEntity
	move := func(to Position) []PlayerMove {
		return []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: id, To: to}}}
	}

	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}, Move: move(pos(4, 3))})
	if got := report.Move[0].Result; got != InputRejectedUnknownActor {
		t.Fatalf("move in the join tick = %v, want %v", got, InputRejectedUnknownActor)
	}
	c, _ := w.Creature(id)
	to := pos(c.Position.X^1, c.Position.Y)
	if report = stepWith(t, w, TickInputs{Move: move(to)}); !report.Move[0].Succeeded() {
		t.Fatalf("move after the join tick: %s", report.Move[0].Reason())
	}
	if c, _ := w.Creature(id); c.Position != to {
		t.Fatalf("person at %+v, want %+v", c.Position, to)
	}
}

func TestPlayerIntentChecks(t *testing.T) {
	bite := DefaultRules().People.Bite
	w, ids := inputWorld(t, []Creature{personAt(pos(3, 3), 1), herbivoreAt(pos(6, 6))})
	plant := w.AddPlant(Plant{Position: pos(4, 3), Energy: 1000, Health: 1})
	h, wild := ids[0], ids[1]
	dead := w.AddCreature(Creature{Kind: KindHerbivore, Position: pos(8, 8), Energy: 0, Health: 0})

	to := func(actor EntityID) MoveIntent { return MoveIntent{ActorID: actor, To: pos(3, 4)} }
	report := stepWith(t, w, TickInputs{
		Move: []PlayerMove{
			{Player: 0, Intent: to(h)},
			{Player: 2, Intent: to(h)},
			{Player: 1, Intent: to(wild)},
			{Player: 1, Intent: to(999)},
			{Player: 1, Intent: to(dead)},
		},
		Feed: []PlayerFeed{
			{Player: 1, Intent: FeedIntent{ActorID: h, TargetID: plant, Amount: bite + 1}},
			{Player: 1, Intent: FeedIntent{ActorID: h, TargetID: plant, Amount: bite}},
		},
	})

	results := map[EntityID][]InputResult{}
	for _, o := range report.Move {
		results[o.Input.Intent.ActorID] = append(results[o.Input.Intent.ActorID], o.Result)
	}
	if want := map[EntityID][]InputResult{
		h:    {InputRejectedNoPlayer, InputRejectedNotController},
		wild: {InputRejectedNotController},
		999:  {InputRejectedUnknownActor},
		dead: {InputRejectedDeadActor},
	}; !reflect.DeepEqual(results, want) {
		t.Fatalf("moves = %v, want %v", results, want)
	}
	// Canonical order sorts feeds by amount, so the allowed bite comes first.
	if got := []InputResult{report.Feed[0].Result, report.Feed[1].Result}; !reflect.DeepEqual(got, []InputResult{InputAccepted, InputRejectedBiteTooLarge}) {
		t.Fatalf("feed results = %v, want [accepted, bite too large]", got)
	}
}

// A full person eats neither plants nor prey.
func TestPlayerCannotEatWhenFull(t *testing.T) {
	full := DefaultRules().People.Full
	for energy, want := range map[int64]InputResult{full - 1: InputAccepted, full: InputRejectedFull} {
		for _, prey := range []bool{false, true} {
			me := personAt(pos(3, 3), 1)
			me.Energy = energy
			w, ids := inputWorld(t, []Creature{me, herbivoreAt(pos(3, 4))})
			intent := FeedIntent{ActorID: ids[0], TargetID: ids[1]}
			if !prey {
				intent.TargetID, intent.Amount = w.AddPlant(Plant{Position: pos(4, 3), Energy: 1000, Health: 1}), 1
			}
			report := stepWith(t, w, TickInputs{Feed: []PlayerFeed{{Player: 1, Intent: intent}}})
			if got := report.Feed[0].Result; got != want {
				t.Errorf("energy %d, prey %v: %v, want %v", energy, prey, got, want)
			}
		}
	}
}

// What people eat and what eats them, over every pair of kinds.
func TestDiets(t *testing.T) {
	want := map[EntityKind]map[EntityKind]bool{
		KindHerbivore: {KindPlant: true},
		KindPredator:  {KindHerbivore: true, KindPerson: true},
		KindPerson:    {KindPlant: true, KindHerbivore: true},
	}
	creature := func(id EntityID, kind EntityKind, p Position) Creature {
		return Creature{ID: id, Kind: kind, Position: p, Energy: 10, Health: 1}
	}
	for eater, diet := range want {
		for _, food := range []EntityKind{KindPlant, KindHerbivore, KindPredator, KindPerson} {
			creatures := []Creature{creature(1, eater, pos(2, 2))}
			var plants []Plant
			if food == KindPlant {
				plants = []Plant{{ID: 2, Position: pos(2, 3), Energy: 10, Health: 1}}
			} else {
				creatures = append(creatures, creature(2, food, pos(2, 3)))
			}
			state := feedingState(creatures, plants)
			result, err := resolveFeeding(movementConfig(), &state, []FeedIntent{{ActorID: 1, TargetID: 2, Amount: 10}}, FeedingRules{})
			if err != nil {
				t.Fatal(err)
			}
			expect := FeedRejectedWrongDiet
			if diet[food] {
				expect = FeedAccepted
			}
			if got := result.Outcomes[0]; got.Result != expect || diet[food] && state.Creatures[1].Energy != 20 {
				t.Errorf("kind %d eats kind %d: %v, energy %d, want %v", eater, food, got.Result, state.Creatures[1].Energy, expect)
			}
		}
	}
}

// Only the player's intents move a person, with the generator running.
func TestPlayerDrivesPerson(t *testing.T) {
	w, ids := inputWorld(t, []Creature{personAt(pos(3, 3), 1)}, WithBehavior(DefaultBehaviorRules()))
	w.AddPlant(Plant{Position: pos(4, 3), Energy: 1000, Health: 1})
	h := ids[0]
	before, _ := w.Creature(h)
	stepWith(t, w, TickInputs{})
	if after, _ := w.Creature(h); after.Position != before.Position || after.Energy != before.Energy-DefaultRules().Metabolism.Person {
		t.Fatalf("idle person acted: %+v -> %+v", before, after)
	}
	stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: h, To: pos(2, 2)}}}})
	if c, _ := w.Creature(h); c.Position != pos(2, 2) {
		t.Fatalf("person at %+v, want the player's destination (2,2)", c.Position)
	}
}

// A custom generator may emit intents for a controlled creature; they are
// dropped, so the creature acts only on its player's intents.
func TestGeneratedIntentsForControlledCreatureAreDropped(t *testing.T) {
	w, _ := inputWorld(t, nil, WithIntentGenerator(func(_ WorldConfig, s WorldState) (Intents, error) {
		var out Intents
		for _, id := range s.CreatureIDs {
			c := s.Creatures[id]
			out.Move = append(out.Move, MoveIntent{ActorID: id, To: pos(c.Position.X+1, c.Position.Y)})
		}
		return out, nil
	}))
	person := w.AddCreature(personAt(pos(1, 1), 1))
	wild := w.AddCreature(herbivoreAt(pos(1, 5)))
	stepWith(t, w, TickInputs{})
	if c, _ := w.Creature(person); c.Position != pos(1, 1) {
		t.Fatalf("person moved to %+v", c.Position)
	}
	if c, _ := w.Creature(wild); c.Position != pos(2, 5) {
		t.Fatalf("herbivore at %+v, want the generator's move to (2,5)", c.Position)
	}
}

// Submission order never matters: shuffled inputs give the same report and
// the same state.
func TestInputsAreOrderIndependent(t *testing.T) {
	build := func() *World {
		w, _ := inputWorld(t, []Creature{herbivoreAt(pos(0, 0)), herbivoreAt(pos(3, 0))}, WithBehavior(DefaultBehaviorRules()))
		return w
	}
	joins := TickInputs{Joins: []Join{{Player: 3}, {Player: 1}, {Player: 2}, {Player: 0}, {Player: 2}}}

	ref := build()
	stepWith(t, ref, joins)
	var moves []PlayerMove
	for _, id := range ref.State().CreatureIDs {
		c, _ := ref.Creature(id)
		for _, player := range []PlayerID{1, 2, 3} {
			moves = append(moves, PlayerMove{Player: player, Intent: MoveIntent{ActorID: id, To: pos(c.Position.X, 1)}})
		}
	}
	second := TickInputs{Move: moves, Releases: []Release{{Player: 3}, {Player: 9}}}
	wantReport := stepWith(t, ref, second)

	rng := rand.New(rand.NewPCG(1, 2))
	for trial := range 5 {
		w := build()
		shuffled := TickInputs{Joins: append([]Join(nil), joins.Joins...)}
		rng.Shuffle(len(shuffled.Joins), func(i, j int) { shuffled.Joins[i], shuffled.Joins[j] = shuffled.Joins[j], shuffled.Joins[i] })
		stepWith(t, w, shuffled)

		next := TickInputs{Move: append([]PlayerMove(nil), second.Move...), Releases: append([]Release(nil), second.Releases...)}
		rng.Shuffle(len(next.Move), func(i, j int) { next.Move[i], next.Move[j] = next.Move[j], next.Move[i] })
		rng.Shuffle(len(next.Releases), func(i, j int) { next.Releases[i], next.Releases[j] = next.Releases[j], next.Releases[i] })
		report := stepWith(t, w, next)

		if !reflect.DeepEqual(report, wantReport) {
			t.Fatalf("trial %d: report differs with shuffled inputs", trial)
		}
		if w.StateHash() != ref.StateHash() {
			t.Fatalf("trial %d: state differs with shuffled inputs", trial)
		}
	}
}

// A failed tick applies none of its inputs.
func TestFailedTickAppliesNoInputs(t *testing.T) {
	rules := DefaultRules()
	rules.Movement.EnergyCost = -1
	w, _ := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))}, WithRules(rules))
	before := w.State()

	report, err := w.StepWith(TickInputs{Joins: []Join{{Player: 1}}})
	if err == nil || !strings.HasPrefix(err.Error(), "movement") {
		t.Fatalf("StepWith error = %v, want a movement failure", err)
	}
	if !reflect.DeepEqual(report, TickReport{}) {
		t.Fatalf("failed tick returned a report: %+v", report)
	}
	if after := w.State(); !reflect.DeepEqual(before, after) {
		t.Fatalf("failed tick changed committed state:\nbefore %+v\nafter  %+v", before, after)
	}
}

// The report says how each accepted intent fared in its phase, not only that
// it passed the input checks.
func TestReportCoversPhaseOutcomes(t *testing.T) {
	// No generator, so only players act. Players 1 and 2 stand either side of
	// an empty cell and a plant; player 3 is next to a herbivore that stays
	// put.
	const left, right, other = PlayerID(1), PlayerID(2), PlayerID(3)
	w, ids := inputWorld(t, []Creature{
		personAt(pos(2, 2), left), personAt(pos(4, 2), right), personAt(pos(8, 8), other), herbivoreAt(pos(8, 9)),
	})
	actor := map[PlayerID]EntityID{left: ids[0], right: ids[1], other: ids[2]}
	// Plants grow before feeding, so each eater asks for all of it.
	plant := w.AddPlant(Plant{Position: pos(3, 1), Energy: 2, Health: 1})
	all := 2 + DefaultRules().Environment.PlantGrowth

	move := func(p PlayerID, to Position) PlayerMove {
		return PlayerMove{Player: p, Intent: MoveIntent{ActorID: actor[p], To: to}}
	}
	feed := func(p PlayerID, target EntityID, amount int64) PlayerFeed {
		return PlayerFeed{Player: p, Intent: FeedIntent{ActorID: actor[p], TargetID: target, Amount: amount}}
	}
	report := stepWith(t, w, TickInputs{
		Move: []PlayerMove{move(left, pos(3, 2)), move(right, pos(3, 2)), move(other, pos(8, 9))},
		Feed: []PlayerFeed{feed(left, plant, all), feed(right, plant, all), feed(other, ids[3], 0)},
	})

	// left's person has the lower ID, so it wins both contests.
	moves := map[PlayerID]MoveRejection{}
	for _, o := range report.Move {
		if !o.Accepted() || o.Succeeded() != (o.Phase == MoveAccepted) {
			t.Fatalf("move outcome %+v: accepted %v, succeeded %v", o, o.Accepted(), o.Succeeded())
		}
		moves[o.Input.Player] = o.Phase
	}
	if want := map[PlayerID]MoveRejection{left: MoveAccepted, right: MoveRejectedLostConflict, other: MoveRejectedBlocked}; !reflect.DeepEqual(moves, want) {
		t.Fatalf("moves = %v, want %v", moves, want)
	}
	feeds := map[PlayerID]FeedRejection{}
	for _, o := range report.Feed {
		feeds[o.Input.Player] = o.Phase
	}
	if want := map[PlayerID]FeedRejection{left: FeedAccepted, right: FeedRejectedTargetDepleted, other: FeedAccepted}; !reflect.DeepEqual(feeds, want) {
		t.Fatalf("feeds = %v, want %v", feeds, want)
	}
	if _, ok := w.Creature(ids[3]); ok {
		t.Fatal("the herbivore outlived being eaten")
	}
	// An intent that fails the checks says why too.
	report = stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 99, Intent: MoveIntent{ActorID: ids[0], To: pos(0, 0)}}}})
	if got := report.Move[0].Reason(); got != InputRejectedNotController.String() {
		t.Fatalf("reason = %q", got)
	}
}
