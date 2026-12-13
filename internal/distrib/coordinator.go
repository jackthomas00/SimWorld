package distrib

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackthomas00/simworld/internal/sim"
)

// Defaults for Options.
const (
	DefaultDeadline    = 10 * time.Second
	DefaultMaxAttempts = 3
)

// Options configures a Coordinator.
type Options struct {
	// WorldID names the world in every task. Results for another world are
	// rejected.
	WorldID string
	// RegionWidth and RegionHeight size the grid of regions. Zero uses the
	// world config's RegionWidth and RegionHeight.
	RegionWidth, RegionHeight int32
	// Executors compute the tasks. A region's first attempt in a tick goes
	// to executor (region index mod len(Executors)); each retry goes to the
	// next executor that has not failed this tick.
	Executors []Executor
	// Deadline is how long one attempt may take. Zero means
	// DefaultDeadline.
	Deadline time.Duration
	// MaxAttempts is how many attempts one region gets per tick, the first
	// included, before the tick fails. Zero means DefaultMaxAttempts.
	MaxAttempts int
	// Live, when set, is asked at the start of every tick which executors
	// to use (by index); executors it reports down are only used when no
	// live one is left. Remote workers' health checks plug in here.
	Live func() []bool
}

// Errors that fail a tick. The world's committed state is unchanged.
var (
	// ErrRetriesExhausted: a region got MaxAttempts attempts and no usable
	// result.
	ErrRetriesExhausted = errors.New("distrib: retries exhausted")
	// ErrConflict: two results for the same assignment disagree.
	ErrConflict = errors.New("distrib: conflicting results")
)

// Stats counts what the coordinator has seen since it was created.
type Stats struct {
	Ticks       uint64 // ticks whose intents were generated
	FailedTicks uint64 // calls to Generate that failed
	Tasks       uint64 // region tasks, one per region per tick
	Attempts    uint64 // tasks sent to an executor, retries included
	Retries     uint64 // attempts after a region's first in a tick
	Timeouts    uint64 // attempts that passed their deadline
	Errors      uint64 // attempts whose executor returned an error
	Stale       uint64 // results for an assignment that is not current, ignored
	Duplicates  uint64 // results identical to one already accepted, ignored
	Conflicts   uint64 // results that disagree with one already accepted
	Malformed   uint64 // results for the current assignment that failed Check
}

// Coordinator generates a world's intents through executors. Use its
// Generate method as the world's sim.BehaviorExecutor. A coordinator serves
// one world: Step calls Generate under the world's lock, one tick at a time.
type Coordinator struct {
	opts Options

	mu      sync.Mutex // held for a whole Generate
	layout  layoutKey
	regions []sim.Region
	// epochs is each region's assignment epoch. It only grows, across ticks
	// and layouts, so an epoch names one assignment for the coordinator's
	// lifetime.
	epochs []uint64

	inboxMu sync.Mutex // guards run and stats
	run     *tickRun   // the tick being generated, nil between ticks
	stats   Stats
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
	if opts.Deadline < 0 || opts.MaxAttempts < 0 {
		return nil, fmt.Errorf("distrib: deadline %v and max attempts %d must be non-negative", opts.Deadline, opts.MaxAttempts)
	}
	if opts.Deadline == 0 {
		opts.Deadline = DefaultDeadline
	}
	if opts.MaxAttempts == 0 {
		opts.MaxAttempts = DefaultMaxAttempts
	}
	return &Coordinator{opts: opts}, nil
}

// Stats returns the coordinator's counters.
func (c *Coordinator) Stats() Stats {
	c.inboxMu.Lock()
	defer c.inboxMu.Unlock()
	return c.stats
}

// message is one event for the tick being generated.
type message struct {
	kind   messageKind
	region int    // index, for attemptDone and deadline
	epoch  uint64 // the attempt's epoch, for attemptDone and deadline
	result Result // for attemptDone without err, and delivered
	err    error  // for attemptDone
}

type messageKind int

const (
	attemptDone messageKind = iota // an executor returned
	deadline                       // an attempt's deadline passed
	delivered                      // a result arrived through Deliver
)

// tickRun is the part of one Generate call that other goroutines touch: an
// unbounded inbox, so a sender never blocks and nothing posted while the
// tick runs is lost.
type tickRun struct {
	tick   sim.Tick
	notify chan struct{} // capacity 1: the queue may be non-empty

	mu     sync.Mutex
	queue  []message
	closed bool
}

// post queues m for the tick, or reports false if the tick is over.
func (r *tickRun) post(m message) bool {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return false
	}
	r.queue = append(r.queue, m)
	r.mu.Unlock()
	select {
	case r.notify <- struct{}{}:
	default:
	}
	return true
}

// take waits for and returns the queued messages, in order.
func (r *tickRun) take() []message {
	for {
		r.mu.Lock()
		q := r.queue
		r.queue = nil
		r.mu.Unlock()
		if len(q) > 0 {
			return q
		}
		<-r.notify
	}
}

// close ends the tick and returns what was still queued.
func (r *tickRun) close() []message {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	q := r.queue
	r.queue = nil
	return q
}

// Deliver hands the coordinator a result that arrived outside the reply to
// a request: a duplicate, or a late answer, as an unreliable network
// delivers them. It is checked like any other result. A result for a tick
// that is no longer being generated is counted as stale and dropped.
func (c *Coordinator) Deliver(r Result) {
	c.inboxMu.Lock()
	run := c.run
	c.inboxMu.Unlock()
	if run == nil || run.tick != r.ID.Tick || !run.post(message{kind: delivered, result: r}) {
		c.count(func(s *Stats) { s.Stale++ })
	}
}

func (c *Coordinator) count(f func(*Stats)) {
	c.inboxMu.Lock()
	f(&c.stats)
	c.inboxMu.Unlock()
}

// regionState is one region's progress within a tick, owned by Generate.
// A region is done once a result is accepted and its current attempt has
// replied or passed its deadline: a result can arrive through Deliver before
// the attempt's own reply, and that reply must still be compared with it.
type regionState struct {
	task     Task
	attempts int
	executor int // index of the executor on the current attempt
	cancel   context.CancelFunc
	timer    *time.Timer
	replied  bool // the current attempt replied or passed its deadline
	accepted bool
	result   Result
	done     bool
}

// Generate computes the intents for snapshot S_t. It implements
// sim.BehaviorExecutor. Any failure, including a rejected result, is an
// error, and the world's tick then fails with its state unchanged.
func (c *Coordinator) Generate(config sim.WorldConfig, rules sim.BehaviorRules, snapshot sim.WorldState) (sim.Intents, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	intents, err := c.generate(config, rules, snapshot)
	c.count(func(s *Stats) {
		if err != nil {
			s.FailedTicks++
		} else {
			s.Ticks++
		}
	})
	return intents, err
}

func (c *Coordinator) generate(config sim.WorldConfig, rules sim.BehaviorRules, snapshot sim.WorldState) (sim.Intents, error) {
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

	run := &tickRun{tick: snapshot.Tick, notify: make(chan struct{}, 1)}
	c.inboxMu.Lock()
	c.run = run
	c.stats.Tasks += uint64(len(inputs))
	c.inboxMu.Unlock()

	regions := make([]regionState, len(inputs))
	defer func() {
		c.inboxMu.Lock()
		c.run = nil
		c.inboxMu.Unlock()
		for _, m := range run.close() {
			if m.kind == delivered || (m.kind == attemptDone && m.err == nil) {
				c.count(func(s *Stats) { s.Stale++ })
			}
		}
		for i := range regions {
			stopAttempt(&regions[i])
		}
	}()

	live := c.liveExecutors()
	for i, in := range inputs {
		regions[i].task = Task{
			Version: ProtocolVersion,
			ID: WorkID{
				WorldID:   c.opts.WorldID,
				Tick:      snapshot.Tick,
				Region:    in.Region.ID,
				InputHash: sim.HashRegionTask(config, rules, in),
			},
			Config: config,
			Rules:  rules,
			Input:  in,
		}
		regions[i].executor = -1
		if err := c.attempt(run, regions, i, live); err != nil {
			return sim.Intents{}, err
		}
	}

	pending := len(regions)
	settle := func(r *regionState) {
		if r.accepted && r.replied && !r.done {
			r.done = true
			stopAttempt(r)
			pending--
		}
	}
	for pending > 0 {
		for _, m := range run.take() {
			if err := c.handle(run, regions, m, snapshot, live, settle); err != nil {
				return sim.Intents{}, err
			}
		}
	}

	parts := make([]sim.Intents, len(regions))
	for i := range regions {
		parts[i] = regions[i].result.Intents
	}
	return sim.MergeIntents(parts), nil
}

// handle processes one message of the tick.
func (c *Coordinator) handle(run *tickRun, regions []regionState, m message, snapshot sim.WorldState, live []bool, settle func(*regionState)) error {
	if m.kind == delivered {
		i, ok := c.regionIndex(m.result.ID.Region)
		if !ok {
			c.count(func(s *Stats) { s.Stale++ })
			return nil
		}
		r := &regions[i]
		if _, err := c.receive(r, m.result, snapshot); err != nil {
			return err
		}
		settle(r)
		return nil
	}

	r := &regions[m.region]
	current := m.epoch == r.task.ID.Epoch && !r.replied
	switch {
	case m.kind == attemptDone && m.err == nil:
		ok, err := c.receive(r, m.result, snapshot)
		if err != nil {
			return err
		}
		if !current {
			return nil // an earlier attempt's answer: counted by receive
		}
		r.replied = true
		if ok || r.accepted {
			settle(r)
			return nil
		}
		// The current attempt answered other work, so it failed.
	case !current:
		return nil // an earlier attempt's error or deadline
	case r.accepted:
		// Accepted through Deliver; the attempt's own reply failed or is
		// late, which no longer matters.
		r.replied = true
		settle(r)
		return nil
	case m.kind == attemptDone:
		c.count(func(s *Stats) { s.Errors++ })
	default:
		c.count(func(s *Stats) { s.Timeouts++ })
	}

	// The current attempt failed: retry elsewhere under a new epoch.
	live[r.executor] = false
	return c.attempt(run, regions, m.region, live)
}

// receive handles a result for region r. It reports whether the result
// answers r's current assignment (accepted now, or a duplicate of the
// accepted result), and fails the tick for a malformed or conflicting one.
// A result for another assignment is counted as stale.
func (c *Coordinator) receive(r *regionState, res Result, snapshot sim.WorldState) (bool, error) {
	if res.Version == ProtocolVersion && res.ID != r.task.ID {
		c.count(func(s *Stats) { s.Stale++ })
		return false, nil
	}
	if r.accepted {
		if res.Version == ProtocolVersion && res.ResultHash == r.result.ResultHash && sim.HashIntents(res.Intents) == res.ResultHash {
			c.count(func(s *Stats) { s.Duplicates++ })
			return true, nil
		}
		c.count(func(s *Stats) { s.Conflicts++ })
		return false, fmt.Errorf("%w: %v: result %s, then %s", ErrConflict, r.task.ID, r.result.ResultHash, res.ResultHash)
	}
	if err := Check(r.task, res, snapshot); err != nil {
		c.count(func(s *Stats) { s.Malformed++ })
		return false, err
	}
	r.accepted, r.result = true, res
	return true, nil
}

// attempt sends region i's task to an executor under a new epoch.
func (c *Coordinator) attempt(run *tickRun, regions []regionState, i int, live []bool) error {
	r := &regions[i]
	stopAttempt(r)
	r.replied = false
	if r.attempts == c.opts.MaxAttempts {
		return fmt.Errorf("%w: %v after %d attempts", ErrRetriesExhausted, r.task.ID, r.attempts)
	}
	r.executor = c.nextExecutor(i, r.executor, live)
	r.attempts++
	c.epochs[i]++
	r.task.ID.Epoch = c.epochs[i]
	c.count(func(s *Stats) {
		s.Attempts++
		if r.attempts > 1 {
			s.Retries++
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	task, epoch, ex := r.task, r.task.ID.Epoch, c.opts.Executors[r.executor]
	// The deadline is posted as a message rather than taken from the
	// context, so the coordinator has moved to a new epoch before the
	// attempt's context is cancelled, and anything the attempt sends after
	// that is stale.
	r.timer = time.AfterFunc(c.opts.Deadline, func() {
		run.post(message{kind: deadline, region: i, epoch: epoch})
	})
	go func() {
		res, err := ex.Compute(ctx, task)
		if !run.post(message{kind: attemptDone, region: i, epoch: epoch, result: res, err: err}) && err == nil {
			c.count(func(s *Stats) { s.Stale++ })
		}
	}()
	return nil
}

func stopAttempt(r *regionState) {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

// nextExecutor picks the executor for region i's next attempt: on the first
// attempt (prev < 0) executor i mod n, else the one after prev, skipping
// executors that are down while any is live.
func (c *Coordinator) nextExecutor(i, prev int, live []bool) int {
	n := len(c.opts.Executors)
	start := i % n
	if prev >= 0 {
		start = (prev + 1) % n
	}
	for k := range n {
		if j := (start + k) % n; live[j] {
			return j
		}
	}
	return start
}

func (c *Coordinator) liveExecutors() []bool {
	live := make([]bool, len(c.opts.Executors))
	var reported []bool
	if c.opts.Live != nil {
		reported = c.opts.Live()
	}
	for i := range live {
		live[i] = i >= len(reported) || reported[i]
	}
	return live
}

func (c *Coordinator) regionIndex(id sim.RegionID) (int, bool) {
	// GridRegions numbers regions from 0 in order.
	if int(id) < len(c.regions) && c.regions[id].ID == id {
		return int(id), true
	}
	return 0, false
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
	var top uint64
	for _, e := range c.epochs {
		top = max(top, e)
	}
	c.layout, c.regions = key, regions
	c.epochs = make([]uint64, len(regions))
	for i := range c.epochs {
		c.epochs[i] = top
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
