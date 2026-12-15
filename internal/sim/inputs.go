package sim

import (
	"cmp"
	"fmt"
	"slices"
)

// External inputs: what players submit for one tick. See "External Inputs"
// in docs/tick-semantics.md. Every input is checked against S_t; accepted
// control changes take effect in S_{t+1}.

// Join asks the engine to assign the player a free herbivore.
type Join struct {
	Player PlayerID `json:"player"`
}

// Release returns the player's creature to the intent generator.
type Release struct {
	Player PlayerID `json:"player"`
}

// PlayerMove, PlayerFeed and PlayerReproduce are intents a player submits for
// the creature they control.
type PlayerMove struct {
	Player PlayerID   `json:"player"`
	Intent MoveIntent `json:"intent"`
}

type PlayerFeed struct {
	Player PlayerID   `json:"player"`
	Intent FeedIntent `json:"intent"`
}

type PlayerReproduce struct {
	Player PlayerID           `json:"player"`
	Intent ReproductionIntent `json:"intent"`
}

// TickInputs holds every external input for one tick. Order within each list
// does not matter: inputs are sorted into canonical order before checking.
type TickInputs struct {
	Joins     []Join            `json:"joins,omitempty"`
	Releases  []Release         `json:"releases,omitempty"`
	Move      []PlayerMove      `json:"move,omitempty"`
	Feed      []PlayerFeed      `json:"feed,omitempty"`
	Reproduce []PlayerReproduce `json:"reproduce,omitempty"`
}

func (in TickInputs) empty() bool {
	return len(in.Joins) == 0 && len(in.Releases) == 0 &&
		len(in.Move) == 0 && len(in.Feed) == 0 && len(in.Reproduce) == 0
}

// InputResult says whether an input was accepted, and why not.
type InputResult uint8

const (
	InputAccepted InputResult = iota
	InputRejectedNoPlayer
	InputRejectedMultipleControlChanges
	InputRejectedAlreadyControls
	InputRejectedNoCreatureAvailable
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
	case InputRejectedNoCreatureAvailable:
		return "no creature available"
	case InputRejectedControlsNothing:
		return "player controls no creature"
	case InputRejectedUnknownActor:
		return "unknown actor"
	case InputRejectedDeadActor:
		return "dead actor"
	case InputRejectedNotController:
		return "actor is not controlled by this player"
	case InputRejectedBiteTooLarge:
		return "bite exceeds HerbivoreBite"
	case InputRejectedFull:
		return "already full"
	default:
		return fmt.Sprintf("InputResult(%d)", uint8(r))
	}
}

// InputOutcome records what happened to one input.
type InputOutcome[T any] struct {
	Input T
	// Creature is the creature an accepted join was assigned or an accepted
	// release gave up. It is zero for intents and rejected control changes.
	Creature EntityID
	Result   InputResult
}

func (o InputOutcome[T]) Accepted() bool {
	return o.Result == InputAccepted
}

// TickReport holds one outcome per submitted input, in canonical order. An
// accepted player intent can still fail in its resolver, exactly like a
// generated one; the report covers only the checks on who may act.
type TickReport struct {
	Joins     []InputOutcome[Join]
	Releases  []InputOutcome[Release]
	Move      []InputOutcome[PlayerMove]
	Feed      []InputOutcome[PlayerFeed]
	Reproduce []InputOutcome[PlayerReproduce]
}

// Canonical returns a sorted copy of in, the order inputs are checked in and
// stored in the input log. The caller's slices are untouched.
func (in TickInputs) Canonical() TickInputs {
	out := TickInputs{
		Joins:     slices.Clone(in.Joins),
		Releases:  slices.Clone(in.Releases),
		Move:      slices.Clone(in.Move),
		Feed:      slices.Clone(in.Feed),
		Reproduce: slices.Clone(in.Reproduce),
	}
	slices.SortStableFunc(out.Joins, func(a, b Join) int { return cmp.Compare(a.Player, b.Player) })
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
	slices.SortStableFunc(out.Reproduce, func(a, b PlayerReproduce) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ParentID, b.Intent.ParentID),
			cmp.Compare(a.Intent.To.X, b.Intent.To.X),
			cmp.Compare(a.Intent.To.Y, b.Intent.To.Y),
			cmp.Compare(a.Player, b.Player),
		)
	})
	return out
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
// intents. working must still equal S_t: it runs before the environment.
func applyInputs(
	config WorldConfig,
	snapshot WorldState,
	working *WorldState,
	behavior *BehaviorRules,
	inputs TickInputs,
) (TickReport, Intents) {
	in := inputs.Canonical()
	controlledBy := controllers(snapshot)
	var report TickReport

	setController := func(id EntityID, player PlayerID) {
		c := working.Creatures[id]
		c.Controller = player
		c.Version++
		working.Creatures[id] = c
	}

	// A player gets at most one control change per tick.
	changes := make(map[PlayerID]int)
	for _, j := range in.Joins {
		changes[j.Player]++
	}
	for _, r := range in.Releases {
		changes[r.Player]++
	}

	// Joins name no creature: each valid one takes a free herbivore by a
	// seeded draw, so two joins in one tick never contend for a creature.
	var eligible []EntityID
	for _, id := range snapshot.CreatureIDs {
		c, ok := snapshot.Creatures[id]
		if ok && c.IsAlive() && c.Kind == KindHerbivore && c.Controller == NoPlayer {
			eligible = append(eligible, id)
		}
	}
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
		default:
			// The ordinal is the join's index among all of the tick's joins,
			// and the draw is taken even when nothing is left to assign.
			rng := NewDecisionRandom(config.Seed, snapshot.Tick, 0, DecisionKindJoinAssignment, uint64(i))
			draw := rng.Uint32()
			if len(eligible) == 0 {
				o.Result = InputRejectedNoCreatureAvailable
				break
			}
			k := int(uint64(draw) % uint64(len(eligible)))
			o.Creature = eligible[k]
			eligible = slices.Delete(eligible, k, k+1)
			setController(o.Creature, j.Player)
		}
		report.Joins = append(report.Joins, o)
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
			setController(id, NoPlayer)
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
		o := InputOutcome[PlayerMove]{Input: m, Result: mayAct(m.Player, m.Intent.ActorID)}
		if o.Accepted() {
			accepted.Move = append(accepted.Move, m.Intent)
		}
		report.Move = append(report.Move, o)
	}
	for _, f := range in.Feed {
		o := InputOutcome[PlayerFeed]{Input: f, Result: mayAct(f.Player, f.Intent.ActorID)}
		_, plant := snapshot.Plants[f.Intent.TargetID]
		if o.Accepted() && plant && behavior != nil && f.Intent.Amount > behavior.HerbivoreBite {
			o.Result = InputRejectedBiteTooLarge
		}
		if o.Accepted() && plant && behavior != nil && behavior.HerbivoreSatedAt > 0 &&
			snapshot.Creatures[f.Intent.ActorID].Energy >= behavior.HerbivoreSatedAt {
			o.Result = InputRejectedFull
		}
		if o.Accepted() {
			accepted.Feed = append(accepted.Feed, f.Intent)
		}
		report.Feed = append(report.Feed, o)
	}
	for _, r := range in.Reproduce {
		o := InputOutcome[PlayerReproduce]{Input: r, Result: mayAct(r.Player, r.Intent.ParentID)}
		if o.Accepted() {
			accepted.Reproduce = append(accepted.Reproduce, r.Intent)
		}
		report.Reproduce = append(report.Reproduce, o)
	}

	return report, accepted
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
	out.Reproduce = append(out.Reproduce, player.Reproduce...)
	slices.SortStableFunc(out.Move, func(a, b MoveIntent) int { return cmp.Compare(a.ActorID, b.ActorID) })
	slices.SortStableFunc(out.Feed, func(a, b FeedIntent) int { return cmp.Compare(a.ActorID, b.ActorID) })
	slices.SortStableFunc(out.Reproduce, func(a, b ReproductionIntent) int { return cmp.Compare(a.ParentID, b.ParentID) })
	return out
}
