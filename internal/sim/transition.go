package sim

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

var (
	ErrTickOverflow = errors.New("tick overflow")
)

// Intents holds every intent generated for one tick.
type Intents struct {
	Move      []MoveIntent
	Feed      []FeedIntent
	Reproduce []ReproductionIntent
}

// IntentGenerator chooses intents from the committed snapshot S_t. The
// snapshot is a private copy, so a generator cannot affect committed state.
type IntentGenerator func(config WorldConfig, snapshot WorldState) (Intents, error)

// NoIntents is the default generator: every tick runs with no actions.
func NoIntents(WorldConfig, WorldState) (Intents, error) {
	return Intents{}, nil
}

// Step executes one tick with no external inputs. On any error the committed
// state is unchanged.
func (w *World) Step() error {
	_, err := w.StepWith(TickInputs{})
	return err
}

// StepWith executes one tick with the given external inputs and reports what
// happened to each. Rejected inputs do not fail the tick. On any error the
// committed state is unchanged, no input is applied, and the report is empty.
func (w *World) StepWith(inputs TickInputs) (TickReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.step(inputs)
}

// step runs one tick. The caller holds the write lock.
func (w *World) step(inputs TickInputs) (TickReport, error) {
	if w.state.Tick == math.MaxUint64 {
		return TickReport{}, ErrTickOverflow
	}

	if err := w.config.validateWater(); err != nil {
		return TickReport{}, err
	}

	// Both copies are private. The generator gets its own so that nothing it
	// does can reach the committed maps, even on a failed tick.
	snapshot := w.state.clone()
	working := w.state.clone()

	// Inputs are checked against S_t and their control changes applied
	// before the environment runs, while working still equals S_t.
	var report TickReport
	var playerIntents Intents
	var work workIntents
	if !inputs.empty() {
		var err error
		if report, playerIntents, work, err = applyInputs(w.config, snapshot, &working, w.rules.People, inputs); err != nil {
			return TickReport{}, fmt.Errorf("inputs: %w", err)
		}
	}

	if err := applyAging(&working, w.rules.Aging); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}
	if err := applyEnvironment(w.config, &working, w.rules.Environment); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}
	if err := applyImmigration(w.config, &working, w.rules.Immigration); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}
	if err := applyTrees(w.config, &working, w.rules.Trees, w.rules.Environment.Fertility); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}
	if err := applyOutcrops(w.config, &working, w.rules.Outcrops, w.rules.Environment.Fertility); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}
	if err := applyMetabolism(&working, w.rules.Metabolism); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}

	if err := healPeople(&working, w.rules.People); err != nil {
		return TickReport{}, fmt.Errorf("environment: %w", err)
	}

	generate := w.generate
	if generate == nil {
		generate = NoIntents
	}
	intents, err := generate(w.config, snapshot)
	if err != nil {
		return TickReport{}, fmt.Errorf("intent generation: %w", err)
	}
	if !inputs.empty() || anyControlled(snapshot) {
		intents = mergePlayerIntents(snapshot, intents, playerIntents)
	}

	moved, err := resolveMovement(w.config, &working, intents.Move, w.rules.Movement)
	if err != nil {
		return TickReport{}, fmt.Errorf("movement: %w", err)
	}
	report.addMovement(moved)
	fed, err := resolveFeeding(w.config, &working, intents.Feed, w.rules.Feeding)
	if err != nil {
		return TickReport{}, fmt.Errorf("feeding: %w", err)
	}
	report.addFeeding(fed)
	gainSeeds(&working, fed, w.rules.Work)
	if _, err := resolveReproduction(w.config, &working, intents.Reproduce, w.rules.Reproduction); err != nil {
		return TickReport{}, fmt.Errorf("reproduction: %w", err)
	}
	worked, err := resolveWork(w.config, &working, work, w.rules.Work)
	if err != nil {
		return TickReport{}, fmt.Errorf("work: %w", err)
	}
	report.addWork(worked)

	removeDead(&working)
	working.Tick = w.state.Tick + 1
	if err := validateState(w.config, working); err != nil {
		return TickReport{}, fmt.Errorf("commit rejected: %w", err)
	}

	w.state = working
	return report, nil
}

// removeDead physically removes dead creatures and depleted plants from both
// the entity maps and the ID slices, preserving the order of survivors.
func removeDead(state *WorldState) {
	state.CreatureIDs = slices.DeleteFunc(state.CreatureIDs, func(id EntityID) bool {
		creature, exists := state.Creatures[id]
		if exists && creature.IsAlive() {
			return false
		}
		delete(state.Creatures, id)
		return true
	})
	state.PlantIDs = slices.DeleteFunc(state.PlantIDs, func(id EntityID) bool {
		plant, exists := state.Plants[id]
		if exists && plant.IsAlive() {
			return false
		}
		delete(state.Plants, id)
		return true
	})
}
