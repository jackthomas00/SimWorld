// Package distrib runs AI intent generation as separate pieces of work, one
// per region of the world, on executors that may be other goroutines or
// other processes, and proves that this cannot change a run (milestone 5 in
// docs/roadmap.md).
//
// The coordinator keeps the committed state. Each tick it cuts the snapshot
// S_t into region tasks (a region plus a halo, see sim.NewRegionInputs),
// sends each to an executor, checks every result before using it, and
// merges the results into exactly the sequential generator's intents. It
// plugs into a world with sim.WithBehaviorExecutor, so it is an execution
// setting: distributed worlds keep the same hashes and can be checkpointed.
//
// Executors are stateless and untrusted about everything they could get
// wrong without computing wrongly: a result must name the work it answers
// (world, tick, region, assignment epoch and input hash), its result hash
// must match its intents, and every intent must be for a living,
// uncontrolled creature inside that region in S_t.
package distrib

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackthomas00/simworld/internal/sim"
)

// ProtocolVersion is carried in every task and result. Bump it whenever
// either type, or the meaning of a field, changes.
// Version 2 added BehaviorRules.HerbivoreSpacing, and version 3 its
// HerbivoreSatedAt and HerbivoreAlarmRadius, which an older worker would
// silently ignore. Version 4 added Creature.Wood, version 5
// RegionInput.Structures, version 6 people (KindPerson and
// BehaviorRules.PersonFleeRadius). Version 7 added BehaviorRules.Night, and
// version 8 doors, whose cell may hold a person. Version 9 added
// BehaviorRules.HerbivoreEscapeSteps and BehaviorRules.Stroll, and version 10
// Creature.Seeds. Version 11 added WorldConfig.Water. Version 12
// changed how random streams are derived, so an older worker would compute
// other intents. Version 13 added Creature.Stone, Structure.Stone and
// outcrops, version 14 beds, version 15 hearths, version 16
// food and stores, and version 17 tools.
const ProtocolVersion = 17

// WorkID identifies one piece of work. A result answers a task only if
// their IDs are equal.
type WorkID struct {
	WorldID string
	Tick    sim.Tick
	Region  sim.RegionID
	// Epoch is the region's assignment epoch: it changes every time the
	// region is given to another executor, so a late answer to an earlier
	// assignment can be told apart and rejected.
	Epoch uint64
	// InputHash is sim.HashRegionTask over the config, rules and input.
	InputHash sim.Digest
}

func (id WorkID) String() string {
	return fmt.Sprintf("world %q tick %d region %d epoch %d", id.WorldID, id.Tick, id.Region, id.Epoch)
}

// Task is everything an executor needs to compute one region's intents for
// one tick. It is plain data and shares nothing with the world.
type Task struct {
	Version int
	ID      WorkID
	Config  sim.WorldConfig
	Rules   sim.BehaviorRules
	Input   sim.RegionInput
}

// Result is an executor's answer to a task.
type Result struct {
	Version int
	ID      WorkID
	Intents sim.Intents
	// ResultHash is sim.HashIntents(Intents).
	ResultHash sim.Digest
}

// Executor computes tasks. Compute must not keep the task after it returns.
type Executor interface {
	Compute(ctx context.Context, task Task) (Result, error)
}

// ErrRejected marks a result the coordinator refused to use. A rejected
// result fails the tick, which leaves the committed state unchanged.
var ErrRejected = errors.New("distrib: result rejected")

// ErrBadTask marks a task an executor refused to compute.
var ErrBadTask = errors.New("distrib: bad task")

// LocalExecutor computes tasks in the calling process with
// sim.GenerateRegion. It checks the task before computing, as a remote
// worker must, since a task may arrive corrupted.
type LocalExecutor struct{}

// Compute implements Executor.
func (LocalExecutor) Compute(ctx context.Context, task Task) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	return Compute(task)
}

// Compute checks a task and computes its result. Executors that run
// elsewhere call it on their side.
func Compute(task Task) (Result, error) {
	if task.Version != ProtocolVersion {
		return Result{}, fmt.Errorf("%w: protocol version %d, want %d", ErrBadTask, task.Version, ProtocolVersion)
	}
	if task.Input.Tick != task.ID.Tick || task.Input.Region.ID != task.ID.Region {
		return Result{}, fmt.Errorf("%w: %v carries input for tick %d region %d", ErrBadTask, task.ID, task.Input.Tick, task.Input.Region.ID)
	}
	if got := sim.HashRegionTask(task.Config, task.Rules, task.Input); got != task.ID.InputHash {
		return Result{}, fmt.Errorf("%w: %v: input hash %s, want %s", ErrBadTask, task.ID, got, task.ID.InputHash)
	}
	intents, err := sim.GenerateRegion(task.Config, task.Rules, task.Input)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v: %v", ErrBadTask, task.ID, err)
	}
	return Result{Version: ProtocolVersion, ID: task.ID, Intents: intents, ResultHash: sim.HashIntents(intents)}, nil
}
