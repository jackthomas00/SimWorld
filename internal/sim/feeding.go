package sim

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

// FeedIntent asks the actor to eat the entity identified by TargetID. Entity
// IDs are unique across creature and plant stores, so the target's kind is
// determined by which store holds it. A person who names themselves eats of the
// food they carry.
type FeedIntent struct {
	ActorID  EntityID `json:"actor"`
	TargetID EntityID `json:"target"`
	// Amount is the energy requested from a plant or from carried food. It must
	// be positive for those and is ignored for prey, which is consumed whole. A
	// person with more than one health is only wounded.
	Amount int64 `json:"amount"`
}

// FeedRejection explains why a feeding intent was not applied.
type FeedRejection uint8

const (
	FeedAccepted FeedRejection = iota
	FeedRejectedDuplicate
	FeedRejectedUnknownActor
	FeedRejectedDeadActor
	FeedRejectedInsufficientEnergy
	FeedRejectedUnknownTarget
	FeedRejectedWrongDiet
	FeedRejectedOutOfReach
	FeedRejectedInvalidAmount
	FeedRejectedTargetDepleted
	FeedRejectedInsufficientFood
	FeedRejectedCorner
	FeedRejectedBetweenBites
	FeedRejectedNoFood
)

func (r FeedRejection) String() string {
	switch r {
	case FeedAccepted:
		return "accepted"
	case FeedRejectedDuplicate:
		return "duplicate intent"
	case FeedRejectedUnknownActor:
		return "unknown actor"
	case FeedRejectedDeadActor:
		return "dead actor"
	case FeedRejectedInsufficientEnergy:
		return "insufficient energy"
	case FeedRejectedUnknownTarget:
		return "unknown target"
	case FeedRejectedWrongDiet:
		return "target is not in actor's diet"
	case FeedRejectedOutOfReach:
		return "target out of reach"
	case FeedRejectedInvalidAmount:
		return "invalid plant amount"
	case FeedRejectedTargetDepleted:
		return "target already depleted or consumed"
	case FeedRejectedInsufficientFood:
		return "plant has less energy than requested"
	case FeedRejectedCorner:
		return "structures block the corner"
	case FeedRejectedBetweenBites:
		return "between bites"
	case FeedRejectedNoFood:
		return "not carrying that much food"
	default:
		return fmt.Sprintf("FeedRejection(%d)", uint8(r))
	}
}

// FeedingRules configures feeding resolution.
type FeedingRules struct {
	// EnergyCost is charged to each actor whose feeding intent is accepted.
	// An actor must have strictly more energy than the cost, so feeding never
	// kills the actor that feeds. Rejected intents cost nothing.
	EnergyCost int64
	// PersonBiteEvery is how many ticks apart a predator can bite people,
	// which gives them time to get away after the first. Which ticks those
	// are depends on the predator's ID. It must be non-negative; 0 and 1 mean
	// every tick. Other prey is not affected.
	PersonBiteEvery int32
	// PersonStrike is how far a person can reach prey: 0 or 1 is the eight
	// neighboring cells, and 2, the most allowed, one cell farther where
	// nothing solid is in between. Plants are always eaten from next to them.
	PersonStrike int32
	// RawShare is the percentage of a plant bite's energy that a person gets,
	// and CookedShare the same next to a hearth. The rest is lost. Both must be
	// between 0 and 100, and 0 means all of it. Animals always get all.
	RawShare, CookedShare int64
}

// PlantGain is what a person gets from a bite of a plant, rounded down.
func (r FeedingRules) PlantGain(bite int64, cooked bool) int64 {
	share := r.RawShare
	if cooked {
		share = r.CookedShare
	}
	if share == 0 {
		return bite
	}
	return bite/100*share + bite%100*share/100
}

func (r FeedingRules) validate() error {
	if r.EnergyCost < 0 {
		return fmt.Errorf("feeding energy cost must be non-negative: %d", r.EnergyCost)
	}
	if r.PersonBiteEvery < 0 {
		return fmt.Errorf("ticks between bites must be non-negative: %d", r.PersonBiteEvery)
	}
	if r.PersonStrike < 0 || r.PersonStrike > 2 {
		return fmt.Errorf("a person's strike must reach between 0 and 2 cells: %d", r.PersonStrike)
	}
	for _, share := range []int64{r.RawShare, r.CookedShare} {
		if share < 0 || share > 100 {
			return fmt.Errorf("what people get of a plant must be between 0 and 100 percent: %d", share)
		}
	}
	return nil
}

type FeedOutcome struct {
	Intent FeedIntent
	Result FeedRejection
	// Gained is the energy the actor received before paying EnergyCost. An
	// accepted bite that only wounds gains nothing.
	Gained int64
}

func (o FeedOutcome) Accepted() bool {
	return o.Result == FeedAccepted
}

type FeedingResult struct {
	// Outcomes holds one entry per submitted intent, ordered by actor ID,
	// then target ID, then amount.
	Outcomes []FeedOutcome
	// Bites are the accepted intents whose target was a person.
	Bites []Bite
}

// resolveFeeding resolves feeding intents sequentially in ascending actor ID
// order against the post-movement working state. Each intent is checked in
// full before any of its effects are applied, so a rejected intent leaves the
// state untouched. Effects of accepted intents are visible to later intents:
// a depleted plant or consumed prey cannot be eaten again, and a creature
// consumed as prey cannot act afterwards.
func resolveFeeding(
	config WorldConfig,
	state *WorldState,
	intents []FeedIntent,
	rules FeedingRules,
) (FeedingResult, error) {
	if err := rules.validate(); err != nil {
		return FeedingResult{}, err
	}

	outcomes := make([]FeedOutcome, len(intents))
	for i, intent := range intents {
		outcomes[i] = FeedOutcome{Intent: intent}
	}
	slices.SortStableFunc(outcomes, func(a, b FeedOutcome) int {
		return cmp.Or(
			cmp.Compare(a.Intent.ActorID, b.Intent.ActorID),
			cmp.Compare(a.Intent.TargetID, b.Intent.TargetID),
			cmp.Compare(a.Intent.Amount, b.Intent.Amount),
		)
	})

	intentCount := make(map[EntityID]int, len(outcomes))
	for _, o := range outcomes {
		intentCount[o.Intent.ActorID]++
	}

	var bites []Bite
	structures := newStructureCells(config, state)
	for i := range outcomes {
		o := &outcomes[i]
		if intentCount[o.Intent.ActorID] > 1 {
			o.Result = FeedRejectedDuplicate
			continue
		}
		o.Result = validateFeedIntent(state, structures, o.Intent, rules)
		if o.Result != FeedAccepted {
			continue
		}
		gained, err := applyFeedIntent(state, structures, o.Intent, rules)
		if err != nil {
			return FeedingResult{}, err
		}
		o.Gained = gained
		if target := state.Creatures[o.Intent.TargetID]; target.Kind == KindPerson && target.ID != o.Intent.ActorID {
			bites = append(bites, Bite{
				Predator: o.Intent.ActorID, Person: target.ID, Player: target.Controller, Killed: !target.IsAlive(),
			})
		}
	}

	return FeedingResult{Outcomes: outcomes, Bites: bites}, nil
}

// validateFeedIntent checks the intent against the current working state
// without mutating it.
func validateFeedIntent(state *WorldState, structures structureCells, intent FeedIntent, rules FeedingRules) FeedRejection {
	actor, exists := state.Creatures[intent.ActorID]
	if !exists {
		return FeedRejectedUnknownActor
	}
	if !actor.IsAlive() {
		return FeedRejectedDeadActor
	}
	if actor.Energy <= rules.EnergyCost {
		return FeedRejectedInsufficientEnergy
	}

	if intent.TargetID == actor.ID && actor.Kind == KindPerson {
		switch {
		case intent.Amount <= 0:
			return FeedRejectedInvalidAmount
		case actor.Food < intent.Amount:
			return FeedRejectedNoFood
		}
		return FeedAccepted
	}

	if plant, isPlant := state.Plants[intent.TargetID]; isPlant {
		if !eatsPlants(actor.Kind) {
			return FeedRejectedWrongDiet
		}
		if !withinReach(actor.Position, plant.Position) {
			return FeedRejectedOutOfReach
		}
		if structures.cornerBlocked(actor.Kind, actor.Position, plant.Position) {
			return FeedRejectedCorner
		}
		if intent.Amount <= 0 {
			return FeedRejectedInvalidAmount
		}
		if !plant.IsAlive() {
			return FeedRejectedTargetDepleted
		}
		if plant.Energy < intent.Amount {
			return FeedRejectedInsufficientFood
		}
		return FeedAccepted
	}

	if prey, isCreature := state.Creatures[intent.TargetID]; isCreature {
		if !hunts(actor.Kind, prey.Kind) {
			return FeedRejectedWrongDiet
		}
		far := actor.Kind == KindPerson && rules.PersonStrike == 2 && chebyshevDistance(actor.Position, prey.Position) == 2
		switch {
		case far && !clearStrike(actor.Position, prey.Position, structures):
			return FeedRejectedCorner
		case !far && !withinReach(actor.Position, prey.Position):
			return FeedRejectedOutOfReach
		case !far && structures.cornerBlocked(actor.Kind, actor.Position, prey.Position):
			return FeedRejectedCorner
		}
		if !prey.IsAlive() {
			return FeedRejectedTargetDepleted
		}
		if prey.Kind == KindPerson && !takesTurn(state.Tick, actor.ID, rules.PersonBiteEvery) {
			return FeedRejectedBetweenBites
		}
		return FeedAccepted
	}

	return FeedRejectedUnknownTarget
}

// eatsPlants and hunts are the diet: herbivores eat plants, predators eat
// herbivores and people, and people eat plants and herbivores.
func eatsPlants(kind EntityKind) bool {
	return kind == KindHerbivore || kind == KindPerson
}

func hunts(kind, prey EntityKind) bool {
	switch kind {
	case KindPredator:
		return prey == KindHerbivore || prey == KindPerson
	case KindPerson:
		return prey == KindHerbivore
	}
	return false
}

// applyFeedIntent applies an intent that validateFeedIntent accepted and
// returns the energy the actor gained.
func applyFeedIntent(state *WorldState, structures structureCells, intent FeedIntent, rules FeedingRules) (int64, error) {
	actor := state.Creatures[intent.ActorID]

	var gained int64
	if intent.TargetID == actor.ID {
		gained = intent.Amount
		if err := checkEnergyHeadroom(actor, gained, rules.EnergyCost); err != nil {
			return 0, err
		}
		actor.Food -= gained
	} else if plant, isPlant := state.Plants[intent.TargetID]; isPlant {
		gained = intent.Amount
		if actor.Kind == KindPerson {
			gained = rules.PlantGain(intent.Amount, structures.hearthBeside(actor.Position))
		}
		if err := checkEnergyHeadroom(actor, gained, rules.EnergyCost); err != nil {
			return 0, err
		}
		taken, err := plant.Consume(intent.Amount)
		if err != nil {
			return 0, fmt.Errorf("consume plant %d: %w", intent.TargetID, err)
		}
		if taken != intent.Amount {
			return 0, fmt.Errorf("plant %d yielded %d energy, want %d", intent.TargetID, taken, intent.Amount)
		}
		state.Plants[intent.TargetID] = plant
	} else if prey := state.Creatures[intent.TargetID]; prey.Kind == KindPerson && prey.Health > 1 {
		// Wounded, not eaten: the predator gets nothing until the last bite.
		prey.Health--
		prey.Version++
		state.Creatures[intent.TargetID] = prey
	} else {
		gained = prey.Energy
		if err := checkEnergyHeadroom(actor, gained, rules.EnergyCost); err != nil {
			return 0, err
		}
		prey.Kill()
		state.Creatures[intent.TargetID] = prey
	}

	if rules.EnergyCost > 0 {
		if err := actor.SpendEnergy(rules.EnergyCost); err != nil {
			return 0, fmt.Errorf("charge feeding cost to creature %d: %w", intent.ActorID, err)
		}
	}
	if gained > 0 {
		if err := actor.AddEnergy(gained); err != nil {
			return 0, fmt.Errorf("credit food to creature %d: %w", intent.ActorID, err)
		}
	}
	state.Creatures[intent.ActorID] = actor
	return gained, nil
}

// hearthBeside reports whether a person at p can reach a hearth.
func (s structureCells) hearthBeside(p Position) bool {
	for _, o := range neighborOffsets {
		q := Position{X: p.X + o[0], Y: p.Y + o[1]}
		if s.kinds[q] == StructureHearth && !s.cornerBlocked(KindPerson, p, q) {
			return true
		}
	}
	return false
}

// checkEnergyHeadroom rejects a meal that would overflow the actor's energy.
// Reaching this is an invariant violation rather than an ordinary rejection.
func checkEnergyHeadroom(actor Creature, gained, cost int64) error {
	if actor.Energy-cost > math.MaxInt64-gained {
		return fmt.Errorf("feeding creature %d would overflow its energy", actor.ID)
	}
	return nil
}

// clearStrike reports whether a person at a can strike at b, two cells away:
// whether some cell between them holds nothing that blocks a person, and
// connects to both. Between means inside the rectangle the two span, so a
// strike never goes around a wall. Creatures do not block it, and doors do
// not either.
func clearStrike(a, b Position, structures structureCells) bool {
	for y := min(a.Y, b.Y); y <= max(a.Y, b.Y); y++ {
		for x := min(a.X, b.X); x <= max(a.X, b.X); x++ {
			mid := Position{X: x, Y: y}
			if mid != a && mid != b && withinReach(a, mid) && withinReach(mid, b) &&
				!structures.blocks(KindPerson, mid) &&
				!structures.cornerBlocked(KindPerson, a, mid) && !structures.cornerBlocked(KindPerson, mid, b) {
				return true
			}
		}
	}
	return false
}

// withinReach reports whether b is in a's cell or one of its eight neighbors.
func withinReach(a, b Position) bool {
	return chebyshevDistance(a, b) <= 1
}

func chebyshevDistance(a, b Position) int64 {
	dx := int64(a.X) - int64(b.X)
	dy := int64(a.Y) - int64(b.Y)
	return max(dx, -dx, dy, -dy)
}
