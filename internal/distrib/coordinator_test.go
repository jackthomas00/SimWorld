package distrib

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/jackthomas00/simworld/internal/sim"
)

// scaledConfig is the default experiment scaled to a size x size world.
func scaledConfig(size int32, seed uint64) (sim.WorldConfig, sim.Experiment) {
	e := sim.DefaultExperiment()
	config := e.Config
	scale := func(n int) int { return n * int(size) * int(size) / int(config.Width*config.Height) }
	config.InitialPlants = scale(config.InitialPlants)
	config.InitialHerbivores = scale(config.InitialHerbivores)
	config.InitialPredators = scale(config.InitialPredators)
	config.Width, config.Height, config.RegionWidth, config.RegionHeight = size, size, size, size
	config.Seed = seed
	return config, e
}

func newWorld(t testing.TB, size int32, seed uint64, opts ...sim.WorldOption) *sim.World {
	t.Helper()
	config, e := scaledConfig(size, seed)
	all := append([]sim.WorldOption{sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior)}, opts...)
	w, err := sim.NewPopulatedWorld(fmt.Sprintf("distrib-%d", seed), config, e.Initial, all...)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// countingExecutor counts the tasks it computes.
type countingExecutor struct {
	mu    sync.Mutex
	tasks int
}

func (e *countingExecutor) Compute(ctx context.Context, task Task) (Result, error) {
	e.mu.Lock()
	e.tasks++
	e.mu.Unlock()
	return LocalExecutor{}.Compute(ctx, task)
}

func coordinator(t testing.TB, worldID string, rw, rh int32, executors ...Executor) *Coordinator {
	t.Helper()
	c, err := New(Options{WorldID: worldID, RegionWidth: rw, RegionHeight: rh, Executors: executors})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func locals(n int) ([]Executor, []*countingExecutor) {
	var all []Executor
	var counts []*countingExecutor
	for range n {
		c := &countingExecutor{}
		all, counts = append(all, c), append(counts, c)
	}
	return all, counts
}

// regionSizes cover one-cell regions (every creature alone), sizes that do
// not divide the world, non-square regions, and one region bigger than the
// world.
var regionSizes = [][2]int32{{1, 1}, {7, 5}, {13, 13}, {10, 30}, {1000, 1000}}

func TestDistributedHashesMatchSequentialEveryTick(t *testing.T) {
	const size = 30
	ticks := 150
	seeds := []uint64{1, 2, 3, 4}
	if testing.Short() {
		ticks, seeds = 40, seeds[:1]
	}
	for _, seed := range seeds {
		sequential := newWorld(t, size, seed)
		var worlds []*sim.World
		var names []string
		var counts [][]*countingExecutor
		for _, rs := range regionSizes {
			for _, n := range []int{1, 2, 4} {
				executors, c := locals(n)
				co := coordinator(t, "distrib", rs[0], rs[1], executors...)
				worlds = append(worlds, newWorld(t, size, seed, sim.WithBehaviorExecutor(co.Generate)))
				names = append(names, fmt.Sprintf("seed %d regions %dx%d executors %d", seed, rs[0], rs[1], n))
				counts = append(counts, c)
			}
		}
		for tick := 1; tick <= ticks; tick++ {
			if err := sequential.Step(); err != nil {
				t.Fatal(err)
			}
			want := sequential.StateHash()
			for i, w := range worlds {
				if err := w.Step(); err != nil {
					t.Fatalf("%s tick %d: %v", names[i], tick, err)
				}
				if got := w.StateHash(); got != want {
					t.Fatalf("%s: hash diverged at tick %d", names[i], tick)
				}
			}
		}
		// Region i goes to executor i mod n, so every executor with a
		// region index below the region count gets work every tick.
		for i, c := range counts {
			rs := regionSizes[i/3]
			regions := int(((size + rs[0] - 1) / rs[0]) * ((size + rs[1] - 1) / rs[1]))
			for j, e := range c {
				if want := ticks * (regions/len(c) + min(1, max(0, regions%len(c)-j))); e.tasks != want {
					t.Errorf("%s: executor %d computed %d tasks, want %d", names[i], j, e.tasks, want)
				}
			}
		}
	}
}

// Distribution is an execution setting: checkpoints leave it out, so a run
// can switch between sequential, parallel and distributed generation at any
// checkpoint, in any order, without changing its outcome.
func TestGenerationModeCanChangeAtCheckpoints(t *testing.T) {
	const size, seed, legs, perLeg = 30, 3, 6, 25
	uninterrupted := newWorld(t, size, seed)
	for range legs * perLeg {
		if err := uninterrupted.Step(); err != nil {
			t.Fatal(err)
		}
	}

	executors, _ := locals(3)
	modes := []struct {
		name string
		opt  func() sim.WorldOption
	}{
		{"distributed 7x5", func() sim.WorldOption {
			return sim.WithBehaviorExecutor(coordinator(t, "distrib", 7, 5, executors...).Generate)
		}},
		{"sequential", func() sim.WorldOption { return sim.WithParallelism(sim.Parallelism{}) }},
		{"distributed 1x1", func() sim.WorldOption {
			return sim.WithBehaviorExecutor(coordinator(t, "distrib", 1, 1, executors[0]).Generate)
		}},
		{"parallel", func() sim.WorldOption { return sim.WithParallelism(sim.Parallelism{Workers: 4, TileSize: 6}) }},
		{"distributed 16x16", func() sim.WorldOption {
			return sim.WithBehaviorExecutor(coordinator(t, "distrib", 16, 16, executors...).Generate)
		}},
		{"sequential again", func() sim.WorldOption { return sim.WithParallelism(sim.Parallelism{}) }},
	}

	w := newWorld(t, size, seed)
	for _, mode := range modes {
		cp, err := w.Checkpoint()
		if err != nil {
			t.Fatalf("checkpoint before %s: %v", mode.name, err)
		}
		if w, err = sim.Restore(cp, mode.opt()); err != nil {
			t.Fatal(err)
		}
		for range perLeg {
			if err := w.Step(); err != nil {
				t.Fatalf("%s: %v", mode.name, err)
			}
		}
	}
	if got, want := w.StateHash(), uninterrupted.StateHash(); got != want {
		t.Fatalf("switching modes changed the outcome: %s != %s", got, want)
	}
}

// A distributed world checkpointed and resumed, distributed or not, matches
// an uninterrupted sequential run.
func TestDistributedCheckpointResume(t *testing.T) {
	const size, seed, before, after = 30, 2, 60, 60
	uninterrupted := newWorld(t, size, seed)
	for range before + after {
		if err := uninterrupted.Step(); err != nil {
			t.Fatal(err)
		}
	}
	executors, _ := locals(2)
	distributed := func() sim.WorldOption {
		return sim.WithBehaviorExecutor(coordinator(t, "distrib", 8, 8, executors...).Generate)
	}
	w := newWorld(t, size, seed, distributed())
	for range before {
		if err := w.Step(); err != nil {
			t.Fatal(err)
		}
	}
	cp, err := w.Checkpoint()
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []sim.WorldOption{distributed(), sim.WithParallelism(sim.Parallelism{})} {
		r, err := sim.Restore(cp, opt)
		if err != nil {
			t.Fatal(err)
		}
		for range after {
			if err := r.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if got, want := r.StateHash(), uninterrupted.StateHash(); got != want {
			t.Fatalf("resumed run diverged: %s != %s", got, want)
		}
	}
}

// Players' creatures are left out of the generated intents, in every mode,
// and their inputs are merged in the same way.
func TestDistributedWithPlayersMatchesSequential(t *testing.T) {
	const size, seed, ticks = 30, 4, 120
	executors, _ := locals(4)
	sequential := newWorld(t, size, seed)
	distributed := newWorld(t, size, seed, sim.WithBehaviorExecutor(coordinator(t, "distrib", 6, 6, executors...).Generate))

	players := []sim.PlayerID{1, 2, 3}
	for tick := 1; tick <= ticks; tick++ {
		in := inputsFor(sequential.State(), players, tick)
		wantReport, err := sequential.StepWith(in)
		if err != nil {
			t.Fatal(err)
		}
		gotReport, err := distributed.StepWith(in)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotReport, wantReport) {
			t.Fatalf("tick %d: reports differ:\n%+v\n%+v", tick, gotReport, wantReport)
		}
		if sequential.StateHash() != distributed.StateHash() {
			t.Fatalf("hash diverged at tick %d", tick)
		}
	}
	controlled := 0
	for _, c := range sequential.State().Creatures {
		if c.Controller != sim.NoPlayer {
			controlled++
		}
	}
	if controlled == 0 {
		t.Fatal("no creature was controlled at the end; the test exercised nothing")
	}
}

// inputsFor joins every player without a creature and walks each controlled
// creature in a fixed pattern.
func inputsFor(s sim.WorldState, players []sim.PlayerID, tick int) sim.TickInputs {
	var in sim.TickInputs
	owned := map[sim.PlayerID]sim.Creature{}
	for _, id := range s.CreatureIDs {
		if c := s.Creatures[id]; c.IsAlive() && c.Controller != sim.NoPlayer {
			owned[c.Controller] = c
		}
	}
	steps := []sim.Position{{X: 1}, {Y: 1}, {X: -1}, {Y: -1}}
	for i, p := range players {
		c, ok := owned[p]
		if !ok {
			in.Joins = append(in.Joins, sim.Join{Player: p})
			continue
		}
		d := steps[(tick+i)%len(steps)]
		in.Move = append(in.Move, sim.PlayerMove{Player: p, Intent: sim.MoveIntent{
			ActorID: c.ID, To: sim.Position{X: c.Position.X + d.X, Y: c.Position.Y + d.Y},
		}})
	}
	return in
}

// tamperExecutor computes honestly and then changes the result. Each test
// fixes the result hash afterwards when it wants a later check to catch it.
// It reads only the task's window: it runs inside Step, under the world's
// lock.
type tamperExecutor struct {
	tamper   func(task Task, r *Result) bool // false: leave alone
	armed    bool                            // tamper only once armed
	tampered bool
	mu       sync.Mutex
}

func (e *tamperExecutor) Compute(ctx context.Context, task Task) (Result, error) {
	r, err := LocalExecutor{}.Compute(ctx, task)
	if err != nil {
		return r, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.armed && !e.tampered && e.tamper(task, &r) {
		e.tampered = true
	}
	return r, nil
}

// A result with bad content for the current assignment fails the tick. A
// result that answers other work is stale: it is ignored and the region is
// retried, so the tick succeeds.
func TestTamperedResults(t *testing.T) {
	const size, seed = 30, 1
	rehash := func(r *Result) { r.ResultHash = sim.HashIntents(r.Intents) }
	// creature finds a creature in the task's window matching keep.
	creature := func(task Task, keep func(sim.Creature) bool) (sim.Creature, bool) {
		for _, c := range task.Input.Creatures {
			if keep(c) {
				return c, true
			}
		}
		return sim.Creature{}, false
	}
	tests := []struct {
		name   string
		stale  bool
		tamper func(task Task, r *Result) bool
	}{
		{"intent for a creature in another region", false, func(task Task, r *Result) bool {
			c, ok := creature(task, func(c sim.Creature) bool { return !task.Input.Region.Bounds.Contains(c.Position) })
			if !ok {
				return false
			}
			r.Intents.Move = append(r.Intents.Move, sim.MoveIntent{ActorID: c.ID, To: c.Position})
			rehash(r)
			return true
		}},
		{"intent for a creature that does not exist", false, func(task Task, r *Result) bool {
			r.Intents.Feed = append(r.Intents.Feed, sim.FeedIntent{ActorID: 1 << 40, TargetID: 1, Amount: 1})
			rehash(r)
			return true
		}},
		{"intent for a player's creature", false, func(task Task, r *Result) bool {
			c, ok := creature(task, func(c sim.Creature) bool {
				return c.Controller != sim.NoPlayer && task.Input.Region.Bounds.Contains(c.Position)
			})
			if !ok {
				return false
			}
			r.Intents.Reproduce = append(r.Intents.Reproduce, sim.ReproductionIntent{ParentID: c.ID, To: c.Position})
			rehash(r)
			return true
		}},
		{"result hash does not match", false, func(task Task, r *Result) bool {
			r.ResultHash[0] ^= 1
			return true
		}},
		{"intents changed after hashing", false, func(task Task, r *Result) bool {
			if len(r.Intents.Move) == 0 {
				return false
			}
			r.Intents.Move[0].To.X++
			return true
		}},
		{"answers another epoch", true, func(task Task, r *Result) bool {
			r.ID.Epoch++
			return true
		}},
		{"answers another tick", true, func(task Task, r *Result) bool {
			r.ID.Tick++
			return true
		}},
		{"answers another region", true, func(task Task, r *Result) bool {
			r.ID.Region++
			return true
		}},
		{"answers another world", true, func(task Task, r *Result) bool {
			r.ID.WorldID += "x"
			return true
		}},
		{"answers another input", true, func(task Task, r *Result) bool {
			r.ID.InputHash[0] ^= 1
			return true
		}},
		{"another protocol version", false, func(task Task, r *Result) bool {
			r.Version++
			return true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ex := &tamperExecutor{tamper: tt.tamper}
			co := coordinator(t, "distrib", 10, 10, ex)
			w := newWorld(t, size, seed, sim.WithBehaviorExecutor(co.Generate))
			// One player, so a controlled creature exists.
			if _, err := w.StepWith(sim.TickInputs{Joins: []sim.Join{{Player: 1}}}); err != nil {
				t.Fatal(err)
			}
			ex.mu.Lock()
			ex.armed = true
			ex.mu.Unlock()
			for range 50 {
				before := w.State()
				err := w.Step()
				ex.mu.Lock()
				tampered := ex.tampered
				ex.mu.Unlock()
				if !tampered {
					if err != nil {
						t.Fatal(err)
					}
					continue
				}
				if tt.stale {
					if err != nil {
						t.Fatalf("stale result failed the tick: %v", err)
					}
					if st := co.Stats(); st.Stale != 1 || st.Retries != 1 || st.Malformed != 0 {
						t.Fatalf("stats %+v, want one stale result and one retry", st)
					}
					return
				}
				if !errors.Is(err, ErrRejected) {
					t.Fatalf("tampered tick: err = %v, want ErrRejected", err)
				}
				if after := w.State(); !reflect.DeepEqual(after, before) {
					t.Fatal("a failed tick changed the committed state")
				}
				return
			}
			t.Fatal("never found a result to tamper with")
		})
	}
}

func TestComputeRejectsBadTasks(t *testing.T) {
	w := newWorld(t, 30, 1)
	config, e := scaledConfig(30, 1)
	region := sim.Region{ID: 3, Bounds: sim.Rect{MinX: 10, MinY: 0, MaxX: 20, MaxY: 10}}
	in, err := sim.NewRegionInput(config, w.State(), region, sim.HaloWidth(e.Behavior))
	if err != nil {
		t.Fatal(err)
	}
	good := Task{
		Version: ProtocolVersion,
		ID:      WorkID{WorldID: "w", Tick: in.Tick, Region: 3, Epoch: 1, InputHash: sim.HashRegionTask(config, e.Behavior, in)},
		Config:  config, Rules: e.Behavior, Input: in,
	}
	if _, err := Compute(good); err != nil {
		t.Fatalf("good task: %v", err)
	}
	for name, mutate := range map[string]func(*Task){
		"version":        func(t *Task) { t.Version++ },
		"input hash":     func(t *Task) { t.ID.InputHash[0] ^= 1 },
		"tick":           func(t *Task) { t.ID.Tick++ },
		"region":         func(t *Task) { t.ID.Region++ },
		"changed input":  func(t *Task) { t.Input.Creatures = t.Input.Creatures[1:] },
		"changed rules":  func(t *Task) { t.Rules.SenseRadius++ },
		"changed config": func(t *Task) { t.Config.Seed++ },
		"narrow window but hash matches": func(t *Task) {
			t.Input.Window = t.Input.Region.Bounds
			t.ID.InputHash = sim.HashRegionTask(t.Config, t.Rules, t.Input)
		},
	} {
		task := good
		task.Input.Creatures = append([]sim.Creature(nil), good.Input.Creatures...)
		mutate(&task)
		if _, err := Compute(task); !errors.Is(err, ErrBadTask) {
			t.Errorf("%s: err = %v, want ErrBadTask", name, err)
		}
	}
}

type executorFunc func(context.Context, Task) (Result, error)

func (f executorFunc) Compute(ctx context.Context, task Task) (Result, error) { return f(ctx, task) }

func TestNewRejectsBadOptions(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Error("no executors accepted")
	}
	if _, err := New(Options{Executors: []Executor{LocalExecutor{}}, RegionWidth: -1}); err == nil {
		t.Error("negative region size accepted")
	}
}

// Structures block the same way on workers: a world scattered with trees and
// walls, its regions cut at every size, matches a sequential run.
func TestDistributedAmongStructuresMatchesSequential(t *testing.T) {
	const size = 30
	ticks := 100
	if testing.Short() {
		ticks = 30
	}
	scattered := func(opts ...sim.WorldOption) *sim.World {
		config, e := scaledConfig(size, 2)
		config.Water = sim.WaterRules{Scale: 16, Lakes: 180, Rivers: 40, Reach: 450}
		w, err := sim.NewPopulatedWorld("scattered", config, e.Initial, append([]sim.WorldOption{sim.WithRules(e.Rules), sim.WithBehavior(e.Behavior)}, opts...)...)
		if err != nil {
			t.Fatal(err)
		}
		held := map[sim.Position]bool{}
		wet, err := sim.Water(config)
		if err != nil {
			t.Fatal(err)
		}
		lakes := 0
		for i, under := range wet {
			if under {
				held[sim.Position{X: int32(i % size), Y: int32(i / size)}] = true
				lakes++
			}
		}
		if lakes == 0 {
			t.Fatal("the world has no water")
		}
		for _, c := range w.CreatureList() {
			held[c.Position] = true
		}
		for _, p := range w.PlantList() {
			held[p.Position] = true
		}
		free := 0
		for y := range int32(size) {
			for x := range int32(size) {
				p := sim.Position{X: x, Y: y}
				if held[p] {
					continue
				}
				if free++; free%4 == 0 {
					st := sim.Structure{Kind: sim.StructureKind(1 + free/4%6), Position: p, Wood: 2}
					if st.Kind == sim.StructureOutcrop {
						st.Wood, st.Stone = 0, 2
					}
					w.AddStructure(st)
				}
			}
		}
		return w
	}
	sequential := scattered()
	var worlds []*sim.World
	for _, rs := range regionSizes {
		executors, _ := locals(2)
		worlds = append(worlds, scattered(sim.WithBehaviorExecutor(coordinator(t, "distrib", rs[0], rs[1], executors...).Generate)))
	}
	for tick := 1; tick <= ticks; tick++ {
		if err := sequential.Step(); err != nil {
			t.Fatal(err)
		}
		want := sequential.StateHash()
		for i, w := range worlds {
			if err := w.Step(); err != nil {
				t.Fatalf("regions %v tick %d: %v", regionSizes[i], tick, err)
			}
			if w.StateHash() != want {
				t.Fatalf("regions %v diverged at tick %d", regionSizes[i], tick)
			}
		}
	}
	if len(sequential.CreatureList()) == 0 {
		t.Fatal("everything died, so the test compared little")
	}
}
