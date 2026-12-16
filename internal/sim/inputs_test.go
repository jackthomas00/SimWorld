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

func controllerOf(t *testing.T, w *World, id EntityID) PlayerID {
	t.Helper()
	c, ok := w.Creature(id)
	if !ok {
		t.Fatalf("creature %d is gone", id)
	}
	return c.Controller
}

func TestJoinAssignsFreeHerbivore(t *testing.T) {
	w, ids := inputWorld(t, []Creature{
		herbivoreAt(pos(1, 1)),
		{Kind: KindPredator, Position: pos(5, 5), Energy: 1000, Health: 1},
		herbivoreAt(pos(8, 8)),
	})
	before := w.State()

	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})

	if len(report.Joins) != 1 || !report.Joins[0].Accepted() {
		t.Fatalf("join outcome = %+v, want one accepted join", report.Joins)
	}
	got := report.Joins[0].Creature
	if got != ids[0] && got != ids[2] {
		t.Fatalf("join assigned creature %d, want one of the herbivores %d, %d", got, ids[0], ids[2])
	}
	for _, id := range ids {
		want := NoPlayer
		if id == got {
			want = 1
		}
		if ctl := controllerOf(t, w, id); ctl != want {
			t.Fatalf("creature %d controller = %d, want %d", id, ctl, want)
		}
	}
	// The control change and aging each increment the version.
	c, _ := w.Creature(got)
	if want := before.Creatures[got].Version + 2; c.Version != want {
		t.Fatalf("assigned creature version = %d, want %d", c.Version, want)
	}
}

func TestJoinsInOneTickGetDifferentCreatures(t *testing.T) {
	w, _ := inputWorld(t, []Creature{
		herbivoreAt(pos(0, 0)), herbivoreAt(pos(2, 0)), herbivoreAt(pos(4, 0)),
		{Kind: KindPredator, Position: pos(6, 6), Energy: 1000, Health: 1},
	})

	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 7}, {Player: 5}, {Player: 6}}})

	seen := map[EntityID]bool{}
	for i, o := range report.Joins {
		if want := PlayerID(5 + i); o.Input.Player != want {
			t.Fatalf("join %d is player %d, want canonical order (player %d)", i, o.Input.Player, want)
		}
		if !o.Accepted() {
			t.Fatalf("player %d: %v", o.Input.Player, o.Result)
		}
		if seen[o.Creature] {
			t.Fatalf("creature %d assigned twice", o.Creature)
		}
		seen[o.Creature] = true
		c, _ := w.Creature(o.Creature)
		if c.Kind != KindHerbivore || c.Controller != o.Input.Player {
			t.Fatalf("player %d got %+v", o.Input.Player, c)
		}
	}

	// Every herbivore is taken, and predators are never assigned.
	report = stepWith(t, w, TickInputs{Joins: []Join{{Player: 8}}})
	if got := report.Joins[0].Result; got != InputRejectedNoCreatureAvailable {
		t.Fatalf("join with no free herbivore: %v, want %v", got, InputRejectedNoCreatureAvailable)
	}
}

func TestJoinScarcityServesLowerPlayerFirst(t *testing.T) {
	w, ids := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))})

	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 9}, {Player: 4}}})

	want := []InputOutcome[Join]{
		{Input: Join{Player: 4}, Creature: ids[0], Result: InputAccepted},
		{Input: Join{Player: 9}, Result: InputRejectedNoCreatureAvailable},
	}
	if !reflect.DeepEqual(report.Joins, want) {
		t.Fatalf("joins = %+v, want %+v", report.Joins, want)
	}
}

func TestControlChangeRejections(t *testing.T) {
	w, _ := inputWorld(t, []Creature{herbivoreAt(pos(0, 0)), herbivoreAt(pos(2, 2)), herbivoreAt(pos(4, 4))})
	stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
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

	// Rejected control changes leave every controller as it was.
	after := w.State()
	for _, id := range before.CreatureIDs {
		if b, a := before.Creatures[id].Controller, after.Creatures[id].Controller; a != b {
			t.Fatalf("creature %d controller %d -> %d after rejected inputs", id, b, a)
		}
	}
}

func TestReleaseReturnsCreature(t *testing.T) {
	w, ids := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))})
	stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})

	report := stepWith(t, w, TickInputs{Releases: []Release{{Player: 1}}})

	if o := report.Releases[0]; !o.Accepted() || o.Creature != ids[0] {
		t.Fatalf("release outcome = %+v, want accepted for creature %d", o, ids[0])
	}
	if ctl := controllerOf(t, w, ids[0]); ctl != NoPlayer {
		t.Fatalf("controller after release = %d, want none", ctl)
	}
	// The player can join again once released.
	report = stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
	if !report.Joins[0].Accepted() {
		t.Fatalf("re-join: %v", report.Joins[0].Result)
	}
}

// Inputs are checked against S_t: a creature assigned in tick t takes its
// player's intents from tick t+1 on.
func TestControlTakesEffectNextTick(t *testing.T) {
	w, ids := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))})
	h := ids[0]
	move := PlayerMove{Player: 1, Intent: MoveIntent{ActorID: h, To: pos(4, 3)}}

	report := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}, Move: []PlayerMove{move}})
	if got := report.Move[0].Result; got != InputRejectedNotController {
		t.Fatalf("move in the join tick = %v, want %v", got, InputRejectedNotController)
	}
	if c, _ := w.Creature(h); c.Position != pos(3, 3) {
		t.Fatalf("creature moved in the join tick to %+v", c.Position)
	}

	report = stepWith(t, w, TickInputs{Move: []PlayerMove{move}})
	if !report.Move[0].Accepted() {
		t.Fatalf("move after the join tick: %v", report.Move[0].Result)
	}
	if c, _ := w.Creature(h); c.Position != pos(4, 3) {
		t.Fatalf("creature at %+v, want (4,3)", c.Position)
	}
}

func TestPlayerIntentChecks(t *testing.T) {
	rules := DefaultBehaviorRules()
	w, ids := inputWorld(t, []Creature{herbivoreAt(pos(3, 3))}, WithBehavior(rules))
	plant := w.AddPlant(Plant{Position: pos(4, 3), Energy: 1000, Health: 1})
	h := ids[0]
	stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
	dead := w.AddCreature(Creature{Kind: KindHerbivore, Position: pos(8, 8), Energy: 0, Health: 0})

	to := func(actor EntityID) MoveIntent { return MoveIntent{ActorID: actor, To: pos(3, 4)} }
	report := stepWith(t, w, TickInputs{
		Move: []PlayerMove{
			{Player: 0, Intent: to(h)},
			{Player: 2, Intent: to(h)},
			{Player: 1, Intent: to(999)},
			{Player: 1, Intent: to(dead)},
		},
		Feed: []PlayerFeed{
			{Player: 1, Intent: FeedIntent{ActorID: h, TargetID: plant, Amount: rules.HerbivoreBite + 1}},
			{Player: 1, Intent: FeedIntent{ActorID: h, TargetID: plant, Amount: rules.HerbivoreBite}},
		},
	})

	results := map[EntityID][]InputResult{}
	for _, o := range report.Move {
		results[o.Input.Intent.ActorID] = append(results[o.Input.Intent.ActorID], o.Result)
	}
	if got := results[h]; !reflect.DeepEqual(got, []InputResult{InputRejectedNoPlayer, InputRejectedNotController}) {
		t.Fatalf("moves for creature %d = %v", h, got)
	}
	if got := results[999]; !reflect.DeepEqual(got, []InputResult{InputRejectedUnknownActor}) {
		t.Fatalf("move for unknown actor = %v", got)
	}
	if got := results[dead]; !reflect.DeepEqual(got, []InputResult{InputRejectedDeadActor}) {
		t.Fatalf("move for dead actor = %v", got)
	}
	// Canonical order sorts feeds by amount, so the allowed bite comes first.
	if got := []InputResult{report.Feed[0].Result, report.Feed[1].Result}; !reflect.DeepEqual(got, []InputResult{InputAccepted, InputRejectedBiteTooLarge}) {
		t.Fatalf("feed results = %v, want [accepted, bite too large]", got)
	}
}

func TestPlayerCannotEatWhenFull(t *testing.T) {
	rules := DefaultBehaviorRules()
	rules.HerbivoreSatedAt = 20
	for energy, want := range map[int64]InputResult{19: InputAccepted, 20: InputRejectedFull} {
		c := herbivoreAt(pos(3, 3))
		c.Energy = energy
		w, ids := inputWorld(t, []Creature{c}, WithBehavior(rules))
		plant := w.AddPlant(Plant{Position: pos(4, 3), Energy: 1000, Health: 1})
		stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
		// The join tick let the AI act; put the energy back.
		mine := w.state.Creatures[ids[0]]
		mine.Energy, mine.Position = energy, pos(3, 3)
		w.state.Creatures[ids[0]] = mine
		report := stepWith(t, w, TickInputs{Feed: []PlayerFeed{{Player: 1, Intent: FeedIntent{ActorID: ids[0], TargetID: plant, Amount: 1}}}})
		if got := report.Feed[0].Result; got != want {
			t.Errorf("energy %d: %v, want %v", energy, got, want)
		}
	}
}

// The behavior generator leaves a controlled creature alone, and its player's
// intents drive it.
func TestPlayerDrivesCreatureInsteadOfGenerator(t *testing.T) {
	// Below HerbivoreReproduceAt, so the generator would have it eat the
	// adjacent plant rather than reproduce.
	hungry := herbivoreAt(pos(3, 3))
	hungry.Energy = 20
	w, ids := inputWorld(t, []Creature{hungry}, WithBehavior(DefaultBehaviorRules()))
	plant := w.AddPlant(Plant{Position: pos(4, 3), Energy: 1000, Health: 1})
	h := ids[0]

	// While uncontrolled (the join tick), the generator feeds it.
	before, _ := w.Creature(h)
	stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}})
	if controllerOf(t, w, h) != 1 {
		t.Fatal("join did not take effect")
	}
	if c, _ := w.Creature(h); c.Energy <= before.Energy {
		t.Fatalf("generator did not feed the creature in the join tick: energy %d -> %d", before.Energy, c.Energy)
	}

	// Controlled, with no player intents, it neither moves, eats nor breeds.
	if _, ok := w.Plant(plant); !ok {
		t.Fatal("plant is gone")
	}
	before, _ = w.Creature(h)
	creatures := len(w.State().CreatureIDs)
	stepWith(t, w, TickInputs{})
	after, _ := w.Creature(h)
	if after.Position != before.Position || after.Energy > before.Energy || len(w.State().CreatureIDs) != creatures {
		t.Fatalf("idle controlled creature acted: position %+v -> %+v, energy %d -> %d, creatures %d -> %d",
			before.Position, after.Position, before.Energy, after.Energy, creatures, len(w.State().CreatureIDs))
	}

	stepWith(t, w, TickInputs{Move: []PlayerMove{{Player: 1, Intent: MoveIntent{ActorID: h, To: pos(2, 2)}}}})
	if c, _ := w.Creature(h); c.Position != pos(2, 2) {
		t.Fatalf("creature at %+v, want the player's destination (2,2)", c.Position)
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
	h := w.AddCreature(herbivoreAt(pos(1, 1)))

	stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}}}) // still generator-driven
	if c, _ := w.Creature(h); c.Position != pos(2, 1) {
		t.Fatalf("join tick: creature at %+v, want the generator's move to (2,1)", c.Position)
	}
	stepWith(t, w, TickInputs{}) // controlled: the generated move is dropped
	if c, _ := w.Creature(h); c.Position != pos(2, 1) {
		t.Fatalf("controlled creature moved to %+v", c.Position)
	}
}

// Submission order never matters: shuffled inputs give the same report and
// the same state.
func TestInputsAreOrderIndependent(t *testing.T) {
	build := func() *World {
		w, _ := inputWorld(t, []Creature{
			herbivoreAt(pos(0, 0)), herbivoreAt(pos(3, 0)), herbivoreAt(pos(6, 0)), herbivoreAt(pos(9, 0)),
		}, WithBehavior(DefaultBehaviorRules()))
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
	w, _ := inputWorld(t, []Creature{
		herbivoreAt(pos(2, 2)), herbivoreAt(pos(4, 2)), herbivoreAt(pos(8, 8)),
	})
	joined := stepWith(t, w, TickInputs{Joins: []Join{{Player: 1}, {Player: 2}, {Player: 3}}})
	at := map[Position]PlayerID{}
	actor := map[PlayerID]EntityID{}
	for _, o := range joined.Joins {
		c, _ := w.Creature(o.Creature)
		at[c.Position], actor[o.Input.Player] = o.Input.Player, o.Creature
	}
	left, right, other := at[pos(2, 2)], at[pos(4, 2)], at[pos(8, 8)]
	w.AddCreature(herbivoreAt(pos(8, 9)))
	// Plants grow before feeding, so each eater asks for all of it.
	energy := int64(9)
	plant := w.AddPlant(Plant{Position: pos(3, 1), Energy: energy, Health: 1})
	all := energy + DefaultRules().Environment.PlantGrowth

	move := func(p PlayerID, to Position) PlayerMove {
		return PlayerMove{Player: p, Intent: MoveIntent{ActorID: actor[p], To: to}}
	}
	feed := func(p PlayerID) PlayerFeed {
		return PlayerFeed{Player: p, Intent: FeedIntent{ActorID: actor[p], TargetID: plant, Amount: all}}
	}
	birth := func(p PlayerID, to Position) PlayerReproduce {
		return PlayerReproduce{Player: p, Intent: ReproductionIntent{ParentID: actor[p], To: to}}
	}
	report := stepWith(t, w, TickInputs{
		Move:      []PlayerMove{move(left, pos(3, 2)), move(right, pos(3, 2)), move(other, pos(8, 9))},
		Feed:      []PlayerFeed{feed(left), feed(right)},
		Reproduce: []PlayerReproduce{birth(left, pos(2, 1)), birth(right, pos(5, 5)), birth(other, pos(7, 7)), birth(other, pos(9, 9)), birth(99, pos(0, 0))},
	})

	// left's creature has the lower ID, so it wins both contests.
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
	if want := map[PlayerID]FeedRejection{left: FeedAccepted, right: FeedRejectedTargetDepleted}; !reflect.DeepEqual(feeds, want) {
		t.Fatalf("feeds = %v, want %v", feeds, want)
	}
	births := map[PlayerID][]string{}
	for _, o := range report.Reproduce {
		births[o.Input.Player] = append(births[o.Input.Player], o.Reason())
		if want := o.Input.Player == left; o.Succeeded() != want {
			t.Fatalf("birth %+v succeeded = %v, want %v", o, o.Succeeded(), want)
		}
	}
	if want := map[PlayerID][]string{
		left:  {"accepted"},
		right: {ReproductionRejectedOutOfReach.String()},
		other: {ReproductionRejectedDuplicate.String(), ReproductionRejectedDuplicate.String()},
		99:    {InputRejectedUnknownActor.String()},
	}; !reflect.DeepEqual(births, want) {
		t.Fatalf("births = %v, want %v", births, want)
	}
}
