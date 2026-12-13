package distrib

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Options configures a Coordinator.
type Options struct {
	// WorldID names the world in every task. Results for another world are
	// rejected.
	WorldID string
	// RegionWidth and RegionHeight size the grid of regions. Zero uses the
	// world config's RegionWidth and RegionHeight.
	RegionWidth, RegionHeight int32
	// Executors compute the tasks. Region i goes to executor i mod
	// len(Executors).
	Executors []Executor
}

// Coordinator generates a world's intents through executors. Use its
// Generate method as the world's sim.BehaviorExecutor. A coordinator serves
// one world: Step calls Generate under the world's lock, one tick at a time.
type Coordinator struct {
	opts Options

	mu      sync.Mutex
	layout  layoutKey
	regions []sim.Region
	epochs  []uint64 // per region
}

type layoutKey struct{ width, height, regionWidth, regionHeight int32 }

// New returns a coordinator for one world.
func New(opts Options) (*Coordinator, error) {
	if len(opts.Executors) == 0 {
		return nil, errors.New("distrib: no executors")
	}
	if opts.RegionWidth < 0 || opts.RegionHeight < 0 {
		return nil, fmt.Errorf("distrib: region size %dx%d", opts.RegionWidth, opts.RegionHeight)
	}
	return &Coordinator{opts: opts}, nil
}

// Generate computes the intents for snapshot S_t. It implements
// sim.BehaviorExecutor. Any failure, including a rejected result, is an
// error, and the world's tick then fails with its state unchanged.
func (c *Coordinator) Generate(config sim.WorldConfig, rules sim.BehaviorRules, snapshot sim.WorldState) (sim.Intents, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := rules.Validate(); err != nil {
		return sim.Intents{}, err
	}
	if err := c.plan(config); err != nil {
		return sim.Intents{}, err
	}
	inputs, err := sim.NewRegionInputs(config, snapshot, c.regions, sim.HaloWidth(rules))
	if err != nil {
		return sim.Intents{}, fmt.Errorf("distrib: %w", err)
	}

	tasks := make([]Task, len(inputs))
	for i, in := range inputs {
		tasks[i] = Task{
			Version: ProtocolVersion,
			ID: WorkID{
				WorldID:   c.opts.WorldID,
				Tick:      snapshot.Tick,
				Region:    in.Region.ID,
				Epoch:     c.epochs[i],
				InputHash: sim.HashRegionTask(config, rules, in),
			},
			Config: config,
			Rules:  rules,
			Input:  in,
		}
	}

	results := make([]Result, len(tasks))
	errs := make([]error, len(tasks))
	var wg sync.WaitGroup
	for i := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ex := c.opts.Executors[i%len(c.opts.Executors)]
			results[i], errs[i] = ex.Compute(context.Background(), tasks[i])
		}()
	}
	wg.Wait()

	parts := make([]sim.Intents, len(tasks))
	for i := range tasks {
		if errs[i] != nil {
			return sim.Intents{}, fmt.Errorf("distrib: %v: %w", tasks[i].ID, errs[i])
		}
		if err := Check(tasks[i], results[i], snapshot); err != nil {
			return sim.Intents{}, err
		}
		parts[i] = results[i].Intents
	}
	return sim.MergeIntents(parts), nil
}

// plan partitions the world into regions, once per layout.
func (c *Coordinator) plan(config sim.WorldConfig) error {
	rw, rh := c.opts.RegionWidth, c.opts.RegionHeight
	if rw == 0 {
		rw = config.RegionWidth
	}
	if rh == 0 {
		rh = config.RegionHeight
	}
	key := layoutKey{config.Width, config.Height, rw, rh}
	if c.regions != nil && key == c.layout {
		return nil
	}
	regions, err := sim.GridRegions(config.Width, config.Height, rw, rh)
	if err != nil {
		return fmt.Errorf("distrib: %w", err)
	}
	c.layout, c.regions = key, regions
	c.epochs = make([]uint64, len(regions))
	for i := range c.epochs {
		c.epochs[i] = 1
	}
	return nil
}

// Check reports whether result is a usable answer to task, given the
// snapshot the task was cut from. It does not recompute the intents: an
// executor is trusted to run the rules, but not to answer the right task, to
// report its own result faithfully, or to stay inside its region.
func Check(task Task, result Result, snapshot sim.WorldState) error {
	reject := func(format string, a ...any) error {
		return fmt.Errorf("%w: %v: %s", ErrRejected, task.ID, fmt.Sprintf(format, a...))
	}
	if result.Version != ProtocolVersion {
		return reject("protocol version %d", result.Version)
	}
	if result.ID != task.ID {
		return reject("answers %v", result.ID)
	}
	if got := sim.HashIntents(result.Intents); got != result.ResultHash {
		return reject("result hash %s does not match its intents (%s)", result.ResultHash, got)
	}
	bounds := task.Input.Region.Bounds
	owns := func(actor sim.EntityID) error {
		c, ok := snapshot.Creatures[actor]
		switch {
		case !ok || !c.IsAlive():
			return reject("intent for creature %d, which is not alive in S_t", actor)
		case c.Controller != sim.NoPlayer:
			return reject("intent for creature %d, which player %d controls", actor, c.Controller)
		case !bounds.Contains(c.Position):
			return reject("intent for creature %d at %+v, outside the region %+v", actor, c.Position, bounds)
		}
		return nil
	}
	for _, m := range result.Intents.Move {
		if err := owns(m.ActorID); err != nil {
			return err
		}
	}
	for _, f := range result.Intents.Feed {
		if err := owns(f.ActorID); err != nil {
			return err
		}
	}
	for _, r := range result.Intents.Reproduce {
		if err := owns(r.ParentID); err != nil {
			return err
		}
	}
	return nil
}
