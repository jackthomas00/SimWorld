package sim

import (
	"cmp"
	"fmt"
	"slices"
)

// External inputs: what players submit for one tick. See "External Inputs"
// in docs/tick-semantics.md. Every input is checked against S_t; accepted
// control changes take effect in S_{t+1}.

// Join asks the engine to place a new person for the player.
type Join struct {
	Player PlayerID `json:"player"`
	// At, when it is not nil, is where they should appear: a free cell or a bed
	// nobody is in. Where they cannot, they are placed as if it were nil.
	At *Position `json:"at,omitempty"`
}

// Release removes the player's person from the world, with what they carry.
type Release struct {
	Player PlayerID `json:"player"`
}

// PlayerMove, PlayerFeed, PlayerGather, PlayerBuild and PlayerPlant are intents
// a player submits for their person.
type PlayerMove struct {
	Player PlayerID   `json:"player"`
	Intent MoveIntent `json:"intent"`
}

type PlayerFeed struct {
	Player PlayerID   `json:"player"`
	Intent FeedIntent `json:"intent"`
}

type PlayerGather struct {
	Player PlayerID     `json:"player"`
	Intent GatherIntent `json:"intent"`
}

type PlayerBuild struct {
	Player PlayerID    `json:"player"`
	Intent BuildIntent `json:"intent"`
}

type PlayerPlant struct {
	Player PlayerID    `json:"player"`
	Intent PlantIntent `json:"intent"`
}

// PlayerStore is an intent a player submits to use a store.
type PlayerStore struct {
	Player PlayerID    `json:"player"`
	Intent StoreIntent `json:"intent"`
}

// PlayerMake is an intent a player submits to make a tool.
type PlayerMake struct {
	Player PlayerID   `json:"player"`
	Intent MakeIntent `json:"intent"`
}

// TickInputs holds every external input for one tick. Order within each list
// does not matter: inputs are sorted into canonical order before checking.
type TickInputs struct {
	Joins    []Join         `json:"joins,omitempty"`
	Releases []Release      `json:"releases,omitempty"`
	Move     []PlayerMove   `json:"move,omitempty"`
	Feed     []PlayerFeed   `json:"feed,omitempty"`
	Gather   []PlayerGather `json:"gather,omitempty"`
	Build    []PlayerBuild  `json:"build,omitempty"`
	Plant    []PlayerPlant  `json:"plant,omitempty"`
	Store    []PlayerStore  `json:"store,omitempty"`
	Make     []PlayerMake   `json:"make,omitempty"`
}

func (in TickInputs) empty() bool {
	return len(in.Joins) == 0 && len(in.Releases) == 0 &&
		len(in.Move) == 0 && len(in.Feed) == 0 &&
		len(in.Gather) == 0 && len(in.Build) == 0 && len(in.Plant) == 0 && len(in.Store) == 0 && len(in.Make) == 0
}

// InputResult says whether an input was accepted, and why not.
type InputResult uint8

const (
	InputAccepted InputResult = iota
	InputRejectedNoPlayer
	InputRejectedMultipleControlChanges
	InputRejectedAlreadyControls
	InputRejectedNoPeople
	InputRejectedNoFreeCell
	InputRejectedControlsNothing
	InputRejectedUnknownActor
	InputRejectedDeadActor
	InputRejectedNotController
	InputRejectedBiteTooLarge
	InputRejectedFull
)

func (r InputResult) String() string {
	switch r {
	case InputAccepted:
		return "accepted"
	case InputRejectedNoPlayer:
		return "player ID is zero"
	case InputRejectedMultipleControlChanges:
		return "more than one join or release from this player"
	case InputRejectedAlreadyControls:
		return "player already controls a creature"
	case InputRejectedNoPeople:
		return "this world takes no people"
	case InputRejectedNoFreeCell:
		return "no free cell for a new person"
	case InputRejectedControlsNothing:
		return "player controls no creature"
	case InputRejectedUnknownActor:
		return "unknown actor"
	case InputRejectedDeadActor:
		return "dead actor"
	case InputRejectedNotController:
		return "actor is not controlled by this player"
	case InputRejectedBiteTooLarge:
		return "bite is too large"
	case InputRejectedFull:
		return "already full"
	default:
		return fmt.Sprintf("InputResult(%d)", uint8(r))
	}
}

// InputOutcome records what happened to one control change.
type InputOutcome[T any] struct {
	Input T
	// Creature is the person an accepted join placed or an accepted release
	// removed. It is zero for a rejected one.
	Creature EntityID
	Result   InputResult
}

func (o InputOutcome[T]) Accepted() bool {
	return o.Result == InputAccepted
}

// IntentOutcome records what happened to one player intent: first the input
// checks, which decide who may act, then the phase that resolves the intent.
type IntentOutcome[T any, R interface {
	comparable
	fmt.Stringer
}] struct {
	Input T
	// Result is the verdict of the input checks.
	Result InputResult
	// Phase is the resolver's verdict. It means something only when Result is
	// InputAccepted: an intent that fails the checks never reaches its phase.
	Phase R
	// Gained is the energy a feeding brought or the wood, stone or food a gather did, and
	// zero for anything else.
	Gained int64
}

// Accepted reports whether the intent passed the input checks. It may still
// have failed in its phase; see Succeeded.
func (o IntentOutcome[T, R]) Accepted() bool {
	return o.Result == InputAccepted
}

// Succeeded reports whether the action happened.
func (o IntentOutcome[T, R]) Succeeded() bool {
	var accepted R // every resolver's zero verdict is acceptance
	return o.Accepted() && o.Phase == accepted
}

// Reason says why the action did not happen, or "accepted" if it did.
func (o IntentOutcome[T, R]) Reason() string {
	if !o.Accepted() {
		return o.Result.String()
	}
	return o.Phase.String()
}

// TickReport holds one outcome per submitted input, in canonical order, and
// the bites of the tick.
type TickReport struct {
	Joins    []InputOutcome[Join]
	Releases []InputOutcome[Release]
	Move     []IntentOutcome[PlayerMove, MoveRejection]
	Feed     []IntentOutcome[PlayerFeed, FeedRejection]
	Gather   []IntentOutcome[PlayerGather, WorkRejection]
	Build    []IntentOutcome[PlayerBuild, WorkRejection]
	Plant    []IntentOutcome[PlayerPlant, WorkRejection]
	Store    []IntentOutcome[PlayerStore, WorkRejection]
	Make     []IntentOutcome[PlayerMake, WorkRejection]
	// Bites are what predators did to people, in the order it happened. They
	// are the one part of the report that answers no input.
	Bites []Bite
}

// Bite is a predator wounding a person or, with Killed, eating them.
type Bite struct {
	Predator, Person EntityID
	Player           PlayerID // who controls the person
	Killed           bool
}

// The add functions copy a phase's verdicts into the outcomes of the player
// intents that reached it. Verdicts are matched by actor, which is enough: a
// controlled creature's intents all come from its player, and when there is
// more than one the resolver gives every one of them the same verdict,
// duplicate.

func (r *TickReport) addMovement(result MovementResult) {
	if len(r.Move) == 0 {
		return
	}
	verdicts := make(map[EntityID]MoveRejection, len(result.Outcomes))
	for _, o := range result.Outcomes {
		verdicts[o.Intent.ActorID] = o.Result
	}
	for i := range r.Move {
		if o := &r.Move[i]; o.Accepted() {
			o.Phase = verdicts[o.Input.Intent.ActorID]
		}
	}
}

func (r *TickReport) addFeeding(result FeedingResult) {
	r.Bites = result.Bites
	if len(r.Feed) == 0 {
		return
	}
	verdicts := make(map[EntityID]FeedOutcome, len(result.Outcomes))
	for _, o := range result.Outcomes {
		verdicts[o.Intent.ActorID] = o
	}
	for i := range r.Feed {
		if o := &r.Feed[i]; o.Accepted() {
			v := verdicts[o.Input.Intent.ActorID]
			o.Phase, o.Gained = v.Result, v.Gained
		}
	}
}

// addWork serves gathers, builds and plantings alike: a person gets one of them.
func (r *TickReport) addWork(result WorkResult) {
	if len(result.Outcomes) == 0 {
		return
	}
	verdicts := make(map[EntityID]WorkOutcome, len(result.Outcomes))
	for _, o := range result.Outcomes {
		verdicts[o.ActorID] = o
	}
	for i := range r.Gather {
		if o := &r.Gather[i]; o.Accepted() {
			v := verdicts[o.Input.Intent.ActorID]
			o.Phase, o.Gained = v.Result, v.Gained
		}
	}
	for i := range r.Build {
		if o := &r.Build[i]; o.Accepted() {
			v := verdicts[o.Input.Intent.ActorID]
			o.Phase, o.Gained = v.Result, v.Gained
		}
	}
	for i := range r.Plant {
		if o := &r.Plant[i]; o.Accepted() {
			o.Phase = verdicts[o.Input.Intent.ActorID].Result
		}
	}
	for i := range r.Make {
		if o := &r.Make[i]; o.Accepted() {
			o.Phase = verdicts[o.Input.Intent.ActorID].Result
		}
	}
	for i := range r.Store {
		if o := &r.Store[i]; o.Accepted() {
			o.Phase = verdicts[o.Input.Intent.ActorID].Result
		}
	}
}

// Canonical returns a sorted copy of in, the order inputs are checked in and
// stored in the input log. The caller's slices are untouched.
func (in TickInputs) Canonical() TickInputs {
	out := TickInputs{
		Joins:    slices.Clone(in.Joins),
		Releases: slices.Clone(in.Releases),
		Move:     slices.Clone(in.Move),
		Feed:     slices.Clone(in.Feed),
		Gather:   slices.Clone(in.Gather),
		Build:    slices.Clone(in.Build),
		Plant:    slices.Clone(in.Plant),
		Store:    slices.Clone(in.Store),
		Make:     slices.Clone(in.Make),
	}
	slices.SortStableFunc(out.Joins, func(a, b Join) int {
		return cmp.Or(cmp.Compare(a.Player, b.Player), compareCells(a.At, b.At))
	})
	slices.SortStableFunc(out.Releases, func(a, b Release) int { return cmp.Compare(a.Player, b.Player) })
	slices.SortStableFunc(out.Move, func(a, b PlayerMove) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.To.X, b.Intent.To.X),
			cmp.Compare(a.Intent.To.Y, b.Intent.To.Y),
			cmp.Compare(a.Player, b.Player),
		)
	})
	slices.SortStableFunc(out.Feed, func(a, b PlayerFeed) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.TargetID, b.Intent.TargetID),
			cmp.Compare(a.Intent.Amount, b.Intent.Amount),
			cmp.Compare(a.Player, b.Player),
		)
	})
	slices.SortStableFunc(out.Gather, func(a, b PlayerGather) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.TargetID, b.Intent.TargetID),
			cmp.Compare(a.Player, b.Player),
		)
	})
	slices.SortStableFunc(out.Build, func(a, b PlayerBuild) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.To.X, b.Intent.To.X),
			cmp.Compare(a.Intent.To.Y, b.Intent.To.Y),
			cmp.Compare(a.Player, b.Player),
		)
	})
	slices.SortStableFunc(out.Plant, func(a, b PlayerPlant) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.To.X, b.Intent.To.X),
			cmp.Compare(a.Intent.To.Y, b.Intent.To.Y),
			cmp.Compare(a.Player, b.Player),
		)
	})
	slices.SortStableFunc(out.Make, func(a, b PlayerMake) int {
		return cmp.Or(cmp.Compare(a.Intent.ActorID, b.Intent.ActorID), cmp.Compare(a.Player, b.Player))
	})
	slices.SortStableFunc(out.Store, func(a, b PlayerStore) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.StoreID, b.Intent.StoreID),
			cmp.Compare(a.Intent.Food, b.Intent.Food),
			cmp.Compare(a.Intent.Wood, b.Intent.Wood),
			cmp.Compare(a.Intent.Stone, b.Intent.Stone),
			cmp.Compare(a.Player, b.Player),
		)
	})
	return out
}

// compareCells orders no cell first and then by X and Y.
func compareCells(a, b *Position) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Or(cmp.Compare(a.X, b.X), cmp.Compare(a.Y, b.Y))
}

// anyControlled reports whether some creature in state has a controller.
func anyControlled(state WorldState) bool {
	for _, c := range state.Creatures {
		if c.Controller != NoPlayer {
			return true
		}
	}
	return false
}

// controllers maps each player to the living creature they control in state.
func controllers(state WorldState) map[PlayerID]EntityID {
	out := make(map[PlayerID]EntityID)
	for _, id := range state.CreatureIDs {
		if c, ok := state.Creatures[id]; ok && c.IsAlive() && c.Controller != NoPlayer {
			out[c.Controller] = id
		}
	}
	return out
}

// applyInputs checks inputs against snapshot (S_t), applies accepted joins
// and releases to working, and returns the report and the accepted player
// intents. The report's phase verdicts are filled in as each phase resolves.
// working must still equal S_t: it runs before the environment.
func applyInputs(
	config WorldConfig,
	snapshot WorldState,
	working *WorldState,
	people PersonRules,
	inputs TickInputs,
) (TickReport, Intents, workIntents, error) {
	if err := people.validate(); err != nil {
		return TickReport{}, Intents{}, workIntents{}, err
	}
	in := inputs.Canonical()
	controlledBy := controllers(snapshot)
	var report TickReport

	// A player gets at most one control change per tick.
	changes := make(map[PlayerID]int)
	for _, j := range in.Joins {
		changes[j.Player]++
	}
	for _, r := range in.Releases {
		changes[r.Player]++
	}

	// Each valid join gets a free cell of S_t, the one it names or else one by a
	// seeded draw. They are served in player order, and a cell that is given is
	// gone for the rest.
	var cells *spawnCells
	var spawned []Creature
	for i, j := range in.Joins {
		o := InputOutcome[Join]{Input: j}
		_, controls := controlledBy[j.Player]
		switch {
		case j.Player == NoPlayer:
			o.Result = InputRejectedNoPlayer
		case changes[j.Player] > 1:
			o.Result = InputRejectedMultipleControlChanges
		case controls:
			o.Result = InputRejectedAlreadyControls
		case people.Energy == 0:
			o.Result = InputRejectedNoPeople
		default:
			if cells == nil {
				cells = newSpawnCells(config, snapshot, people.SpawnClearance)
			}
			// The ordinal is the join's index among all of the tick's joins,
			// so a join's draw never depends on the others' verdicts.
			rng := NewDecisionRandom(config.Seed, snapshot.Tick, 0, DecisionKindPersonSpawn, uint64(i))
			draw := rng.Uint32()
			var at Position
			ok := j.At != nil && cells.claim(*j.At)
			if ok {
				at = *j.At
			} else {
				at, ok = cells.take(draw)
			}
			if !ok {
				o.Result = InputRejectedNoFreeCell
				break
			}
			o.Creature = working.NextEntity + EntityID(len(spawned))
			spawned = append(spawned, Creature{
				ID: o.Creature, Kind: KindPerson, Position: at,
				Controller: j.Player, Energy: people.Energy, Health: people.Health,
			})
		}
		report.Joins = append(report.Joins, o)
	}
	// As for births, IDs are proven free before anything is created.
	if err := checkIDAllocation(working, len(spawned)); err != nil {
		return TickReport{}, Intents{}, workIntents{}, fmt.Errorf("joins: %w", err)
	}
	for _, c := range spawned {
		working.NextEntity++
		working.Creatures[c.ID] = c
		working.CreatureIDs = append(working.CreatureIDs, c.ID)
	}

	for _, r := range in.Releases {
		o := InputOutcome[Release]{Input: r}
		id, controls := controlledBy[r.Player]
		switch {
		case r.Player == NoPlayer:
			o.Result = InputRejectedNoPlayer
		case changes[r.Player] > 1:
			o.Result = InputRejectedMultipleControlChanges
		case !controls:
			o.Result = InputRejectedControlsNothing
		default:
			o.Creature = id
			// Dead at once, so it neither acts nor blocks this tick, and
			// removed with the rest of the dead.
			c := working.Creatures[id]
			c.Kill()
			working.Creatures[id] = c
		}
		report.Releases = append(report.Releases, o)
	}

	// Player intents: these checks decide who may act. Whether the action
	// succeeds is left to the resolvers, as for generated intents.
	mayAct := func(player PlayerID, actor EntityID) InputResult {
		c, ok := snapshot.Creatures[actor]
		switch {
		case player == NoPlayer:
			return InputRejectedNoPlayer
		case !ok:
			return InputRejectedUnknownActor
		case !c.IsAlive():
			return InputRejectedDeadActor
		case c.Controller != player:
			return InputRejectedNotController
		}
		return InputAccepted
	}

	var accepted Intents
	for _, m := range in.Move {
		o := IntentOutcome[PlayerMove, MoveRejection]{Input: m, Result: mayAct(m.Player, m.Intent.ActorID)}
		if o.Accepted() {
			accepted.Move = append(accepted.Move, m.Intent)
		}
		report.Move = append(report.Move, o)
	}
	for _, f := range in.Feed {
		o := IntentOutcome[PlayerFeed, FeedRejection]{Input: f, Result: mayAct(f.Player, f.Intent.ActorID)}
		_, plant := snapshot.Plants[f.Intent.TargetID]
		if o.Accepted() && (plant || f.Intent.TargetID == f.Intent.ActorID) && f.Intent.Amount > people.Bite {
			o.Result = InputRejectedBiteTooLarge
		}
		if o.Accepted() && people.Full > 0 && snapshot.Creatures[f.Intent.ActorID].Energy >= people.Full {
			o.Result = InputRejectedFull
		}
		if o.Accepted() {
			accepted.Feed = append(accepted.Feed, f.Intent)
		}
		report.Feed = append(report.Feed, o)
	}

	var work workIntents
	for _, g := range in.Gather {
		o := IntentOutcome[PlayerGather, WorkRejection]{Input: g, Result: mayAct(g.Player, g.Intent.ActorID)}
		if o.Accepted() {
			work.gather = append(work.gather, g.Intent)
		}
		report.Gather = append(report.Gather, o)
	}
	for _, b := range in.Build {
		o := IntentOutcome[PlayerBuild, WorkRejection]{Input: b, Result: mayAct(b.Player, b.Intent.ActorID)}
		if o.Accepted() {
			work.build = append(work.build, b.Intent)
		}
		report.Build = append(report.Build, o)
	}
	for _, p := range in.Plant {
		o := IntentOutcome[PlayerPlant, WorkRejection]{Input: p, Result: mayAct(p.Player, p.Intent.ActorID)}
		if o.Accepted() {
			work.plant = append(work.plant, p.Intent)
		}
		report.Plant = append(report.Plant, o)
	}
	for _, m := range in.Make {
		o := IntentOutcome[PlayerMake, WorkRejection]{Input: m, Result: mayAct(m.Player, m.Intent.ActorID)}
		if o.Accepted() {
			work.tool = append(work.tool, m.Intent)
		}
		report.Make = append(report.Make, o)
	}
	for _, u := range in.Store {
		o := IntentOutcome[PlayerStore, WorkRejection]{Input: u, Result: mayAct(u.Player, u.Intent.ActorID)}
		if o.Accepted() {
			work.store = append(work.store, u.Intent)
		}
		report.Store = append(report.Store, o)
	}
	return report, accepted, work, nil
}

// mergePlayerIntents combines generated intents with accepted player intents. A
// generated intent for a creature controlled in S_t is dropped: the behavior
// generator never makes one, but a custom generator or a faulty distributed
// worker might, and a player's creature must act only on the player's
// intents. Each list is then sorted by actor ID.
func mergePlayerIntents(snapshot WorldState, generated, player Intents) Intents {
	controlled := func(id EntityID) bool {
		c, ok := snapshot.Creatures[id]
		return ok && c.Controller != NoPlayer
	}
	out := Intents{
		Move:      slices.DeleteFunc(slices.Clone(generated.Move), func(m MoveIntent) bool { return controlled(m.ActorID) }),
		Feed:      slices.DeleteFunc(slices.Clone(generated.Feed), func(f FeedIntent) bool { return controlled(f.ActorID) }),
		Reproduce: slices.DeleteFunc(slices.Clone(generated.Reproduce), func(r ReproductionIntent) bool { return controlled(r.ParentID) }),
	}
	out.Move = append(out.Move, player.Move...)
	out.Feed = append(out.Feed, player.Feed...)
	slices.SortStableFunc(out.Move, func(a, b MoveIntent) int { return cmp.Compare(a.ActorID, b.ActorID) })
	slices.SortStableFunc(out.Feed, func(a, b FeedIntent) int { return cmp.Compare(a.ActorID, b.ActorID) })
	slices.SortStableFunc(out.Reproduce, func(a, b ReproductionIntent) int { return cmp.Compare(a.ParentID, b.ParentID) })
	return out
}
