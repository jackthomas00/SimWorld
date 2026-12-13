// Command simworld runs population experiments with the default rules and
// reports how each population fared across seeds.
//
// A run can be saved to a checkpoint file with -save and continued later with
// -resume. Sampling uses absolute ticks and -trace prints the state hash of
// every sample, so a resumed run can be checked against an uninterrupted one
// line by line.
//
// A game session (see cmd/simworld-game) replays with -resume on one of its
// checkpoints plus -log on its input log: every logged tick is replayed and
// its hash checked before any further -ticks run.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/jackthomas00/simworld/internal/checkpoint"
	"github.com/jackthomas00/simworld/internal/distrib"
	"github.com/jackthomas00/simworld/internal/inputlog"
	"github.com/jackthomas00/simworld/internal/sim"
)

// seedPlaceholder in a -save path is replaced by each run's seed.
const seedPlaceholder = "{seed}"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main without the process exit, so tests can drive it. It returns the
// exit status: 0 on success, 1 when a run fails, 2 for bad usage.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("simworld", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		width       = fs.Int("width", 80, "world width")
		height      = fs.Int("height", 80, "world height")
		plants      = fs.Int("plants", 1200, "initial plants")
		herbivores  = fs.Int("herbivores", 320, "initial herbivores")
		predators   = fs.Int("predators", 48, "initial predators")
		seeds       = fs.String("seeds", "1-8", "seeds to run: a list (1,4,9) or a range (1-8)")
		ticks       = fs.Int("ticks", 2000, "ticks per run (with -resume, ticks to run after the checkpoint)")
		every       = fs.Int("every", 0, "with -trace, print a sample every N ticks (default ticks/10)")
		trace       = fs.Bool("trace", false, "print each run's samples with their state hashes")
		parallel    = fs.Int("parallel", runtime.GOMAXPROCS(0), "seeds to run at once")
		workers     = fs.Int("workers", 1, "goroutines generating each world's intents (results are identical for any value)")
		tile        = fs.Int("tile", sim.DefaultTileSize, "with -workers, edge in cells of the tiles that intent work is split into")
		save        = fs.String("save", "", "write each run's final state to this checkpoint file; with several seeds the path must contain "+seedPlaceholder)
		resume      = fs.String("resume", "", "continue the run saved in this checkpoint file instead of starting new worlds")
		workerAddrs = fs.String("worker-addrs", "", "comma-separated host:port list of simworld-worker processes to generate intents on (results are identical)")
		region      = fs.String("region", "32", "with -worker-addrs, the size of a region of work: N or WxH cells")
		deadline    = fs.Duration("deadline", distrib.DefaultDeadline, "with -worker-addrs, how long one request to a worker may take before it is retried elsewhere")
		cpDir       = fs.String("checkpoint-dir", "", "write a checkpoint of each run every -checkpoint-every ticks into DIR/seed-N, for -recover")
		cpEvery     = fs.Int("checkpoint-every", 100, "with -checkpoint-dir, ticks between checkpoints")
		recoverRun  = fs.Bool("recover", false, "with -checkpoint-dir, continue each seed's run from its newest valid checkpoint (skipping corrupt ones) up to tick -ticks; seeds with none start fresh")
		logPath     = fs.String("log", "", "with -resume, replay this input log (from cmd/simworld-game) after the checkpoint, checking every tick's hash, before running -ticks more")
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usage := func(format string, a ...any) int {
		fmt.Fprintf(stderr, format+"\n", a...)
		return 2
	}
	if fs.NArg() > 0 {
		return usage("unexpected arguments: %v", fs.Args())
	}
	if *ticks < 0 {
		return usage("-ticks must be non-negative: %d", *ticks)
	}
	if *every < 0 {
		return usage("-every must be non-negative: %d", *every)
	}
	if *tile < 1 || *tile > math.MaxInt32 {
		return usage("-tile must be between 1 and %d: %d", math.MaxInt32, *tile)
	}
	parallelism := sim.Parallelism{Workers: *workers, TileSize: int32(*tile)}
	if err := parallelism.Validate(); err != nil {
		return usage("-workers: %v", err)
	}

	// A checkpoint fixes the world's config and seed, so flags that would
	// set them are refused rather than silently ignored.
	if *resume != "" {
		var conflicts []string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "width", "height", "plants", "herbivores", "predators", "seeds":
				conflicts = append(conflicts, "-"+f.Name)
			}
		})
		if len(conflicts) > 0 {
			return usage("-resume takes the world from the checkpoint; remove %s", strings.Join(conflicts, ", "))
		}
	}

	// distribute, when workers are given, returns the option that sends a
	// world's intent generation to them. Each world gets its own
	// coordinator; the workers and their health checks are shared.
	var distribute func(worldID string) sim.WorldOption
	if *workerAddrs != "" {
		if *workers != 1 {
			return usage("-workers and -worker-addrs are alternatives; use one")
		}
		rw, rh, err := parseRegion(*region)
		if err != nil {
			return usage("-region: %v", err)
		}
		if *deadline <= 0 {
			return usage("-deadline must be positive: %v", *deadline)
		}
		var remotes []*distrib.RemoteExecutor
		var executors []distrib.Executor
		for _, addr := range strings.Split(*workerAddrs, ",") {
			if addr = strings.TrimSpace(addr); addr != "" {
				r := distrib.NewRemoteExecutor(addr, nil)
				remotes, executors = append(remotes, r), append(executors, r)
			}
		}
		if len(remotes) == 0 {
			return usage("-worker-addrs lists no workers")
		}
		monitor := distrib.NewHealthMonitor(remotes, time.Second, 2*time.Second)
		defer monitor.Close()
		live := 0
		for i, err := range monitor.Check() {
			if err != nil {
				fmt.Fprintf(stderr, "worker %s is down: %v\n", remotes[i].Addr(), err)
			} else {
				live++
			}
		}
		if live == 0 {
			fmt.Fprintln(stderr, "no worker is up")
			return 1
		}
		distribute = func(worldID string) sim.WorldOption {
			co, err := distrib.New(distrib.Options{WorldID: worldID, RegionWidth: rw, RegionHeight: rh,
				Executors: executors, Deadline: *deadline, Live: monitor.Live})
			if err != nil {
				panic(err) // the options were checked above
			}
			return sim.WithBehaviorExecutor(co.Generate)
		}
	}

	if *logPath != "" && *resume == "" {
		return usage("-log needs -resume with a checkpoint of the same session")
	}
	if *cpEvery < 1 {
		return usage("-checkpoint-every must be positive: %d", *cpEvery)
	}
	if *recoverRun && *cpDir == "" {
		return usage("-recover needs -checkpoint-dir")
	}
	if *cpDir != "" && *resume != "" {
		return usage("-checkpoint-dir runs seeds; it cannot be combined with -resume")
	}

	sampleEvery := *every
	if sampleEvery == 0 {
		sampleEvery = max(*ticks/10, 1)
	}

	// Each job yields a world, built lazily so world construction runs in
	// parallel with the other runs.
	type job struct {
		seed  uint64
		world func() (*sim.World, error)
	}
	var jobs []job
	if *resume != "" {
		cp, err := checkpoint.Load(*resume)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		var records []sim.TickRecord
		if *logPath != "" {
			log, err := inputlog.Load(*logPath)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			if log.WorldID != cp.ID {
				fmt.Fprintf(stderr, "input log is for world %q, checkpoint for %q\n", log.WorldID, cp.ID)
				return 1
			}
			if log.Torn {
				fmt.Fprintln(stderr, "input log: dropped a torn last line")
			}
			records = log.Records
		}
		jobs = append(jobs, job{seed: cp.Config.Seed, world: func() (*sim.World, error) {
			opts := []sim.WorldOption{sim.WithParallelism(parallelism)}
			if distribute != nil {
				opts = append(opts, distribute(cp.ID))
			}
			w, err := sim.Restore(cp, opts...)
			if err != nil || records == nil {
				return w, err
			}
			from := w.Tick()
			n, err := sim.Replay(w, records)
			if err != nil {
				return nil, fmt.Errorf("replay %s: %w", *logPath, err)
			}
			fmt.Fprintf(stderr, "replayed ticks %d to %d from %s: every hash matched\n", from, from+sim.Tick(n), *logPath)
			return w, nil
		}})
	} else {
		seedList, err := parseSeeds(*seeds)
		if err != nil {
			return usage("%v", err)
		}
		exp := sim.DefaultExperiment()
		exp.Config.Width, exp.Config.Height = int32(*width), int32(*height)
		exp.Config.RegionWidth, exp.Config.RegionHeight = int32(*width), int32(*height)
		exp.Config.InitialPlants = *plants
		exp.Config.InitialHerbivores = *herbivores
		exp.Config.InitialPredators = *predators
		exp.Parallelism = parallelism
		for _, seed := range seedList {
			jobs = append(jobs, job{seed: seed, world: func() (*sim.World, error) {
				if *recoverRun {
					w, err := recoverWorld(seedDir(*cpDir, seed), exp, seed, parallelism, distribute, stderr)
					if w != nil || err != nil {
						return w, err
					}
				}
				if distribute == nil {
					return exp.NewWorld(seed)
				}
				// exp.NewWorld, with intents generated on the workers.
				config := exp.Config
				config.Seed = seed
				return sim.NewPopulatedWorld("experiment", config, exp.Initial,
					sim.WithRules(exp.Rules), sim.WithBehavior(exp.Behavior), distribute("experiment"))
			}})
		}
	}
	// With -recover, -ticks is the tick to reach, so a recovered run ends
	// where the uninterrupted one would have.
	runTicks := func(w *sim.World) int { return *ticks }
	if *recoverRun {
		runTicks = func(w *sim.World) int { return max(*ticks-int(w.Tick()), 0) }
	}
	var after func(seed uint64) func(*sim.World) error
	if *cpDir != "" {
		after = func(seed uint64) func(*sim.World) error {
			dir := seedDir(*cpDir, seed)
			return func(w *sim.World) error {
				if int(w.Tick())%*cpEvery != 0 {
					return nil
				}
				return saveInDir(dir, w)
			}
		}
	}

	if *save != "" && len(jobs) > 1 && !strings.Contains(*save, seedPlaceholder) {
		return usage("-save path must contain %s when running %d seeds", seedPlaceholder, len(jobs))
	}

	// Runs are independent and deterministic, so they can execute in any
	// order; results are printed in seed order.
	trials := make([]sim.Trial, len(jobs))
	saved := make([]string, len(jobs))
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	slots := make(chan struct{}, max(*parallel, 1))
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			var each func(*sim.World) error
			if after != nil {
				each = after(j.seed)
			}
			trials[i], saved[i], errs[i] = runJob(j.seed, j.world, runTicks, sampleEvery, *save, each)
		}()
	}
	wg.Wait()

	out := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	defer out.Flush()
	fmt.Fprintln(out, "seed\tplants\therbivores\tpredators\tresult\t")
	coexisted := 0
	for i, j := range jobs {
		trial, err := trials[i], errs[i]
		if err != nil {
			out.Flush()
			fmt.Fprintln(stderr, err)
			return 1
		}
		result := describe(trial)
		if result == "coexisted" {
			coexisted++
		}
		f := trial.Final
		fmt.Fprintf(out, "%d\t%d\t%d\t%d\t%s\t\n", j.seed, f.Plants, f.Herbivores, f.Predators, result)
		if *trace {
			for _, s := range trial.Samples {
				fmt.Fprintf(out, "  t=%d\t%d\t%d\t%d\t%s\t\n", s.Tick, s.Plants, s.Herbivores, s.Predators, s.Hash)
			}
		}
		if saved[i] != "" {
			fmt.Fprintf(stderr, "seed %d: saved tick %d to %s\n", j.seed, f.Tick, saved[i])
		}
	}
	fmt.Fprintf(out, "\t\t\t\t%d/%d coexisted\t\n", coexisted, len(jobs))
	return 0
}

// runJob builds a world, runs it and, if savePattern is set, saves its final
// state. It returns the trial and the path it saved to.
func runJob(seed uint64, build func() (*sim.World, error), ticks func(*sim.World) int, sampleEvery int, savePattern string, after func(*sim.World) error) (sim.Trial, string, error) {
	w, err := build()
	if err != nil {
		return sim.Trial{}, "", fmt.Errorf("seed %d: %w", seed, err)
	}
	if after != nil && w.Tick() == 0 {
		// The starting state, so a run that crashes early has a checkpoint.
		if err := after(w); err != nil {
			return sim.Trial{}, "", fmt.Errorf("seed %d: %w", seed, err)
		}
	}
	trial, err := sim.RunWorldEach(w, ticks(w), sampleEvery, after)
	if err != nil || savePattern == "" {
		return trial, "", err
	}
	cp, err := w.Checkpoint()
	if err != nil {
		return trial, "", fmt.Errorf("seed %d: %w", seed, err)
	}
	path := strings.ReplaceAll(savePattern, seedPlaceholder, strconv.FormatUint(seed, 10))
	if err := checkpoint.Save(path, cp); err != nil {
		return trial, "", fmt.Errorf("seed %d: %w", seed, err)
	}
	return trial, path, nil
}

func describe(t sim.Trial) string {
	var parts []string
	if t.PlantsExtinctAt > 0 {
		parts = append(parts, fmt.Sprintf("plants extinct @%d", t.PlantsExtinctAt))
	}
	if t.HerbivoresExtinctAt > 0 {
		parts = append(parts, fmt.Sprintf("herbivores extinct @%d", t.HerbivoresExtinctAt))
	}
	if t.PredatorsExtinctAt > 0 {
		parts = append(parts, fmt.Sprintf("predators extinct @%d", t.PredatorsExtinctAt))
	}
	// A population that was already gone when the trial began, such as one
	// that died out before a checkpoint, is not marked extinct by the trial.
	start := t.Samples[0]
	if start.Plants == 0 {
		parts = append(parts, "no plants")
	}
	if start.Herbivores == 0 {
		parts = append(parts, "no herbivores")
	}
	if start.Predators == 0 {
		parts = append(parts, "no predators")
	}
	if len(parts) == 0 {
		return "coexisted"
	}
	return strings.Join(parts, ", ")
}

func parseSeeds(s string) ([]uint64, error) {
	if lo, hi, isRange := strings.Cut(s, "-"); isRange {
		a, errA := strconv.ParseUint(lo, 10, 64)
		b, errB := strconv.ParseUint(hi, 10, 64)
		if errA != nil || errB != nil || a > b {
			return nil, fmt.Errorf("invalid seed range %q", s)
		}
		var seeds []uint64
		for seed := a; ; seed++ {
			seeds = append(seeds, seed)
			if seed == b {
				break
			}
		}
		return seeds, nil
	}
	var seeds []uint64
	for _, part := range strings.Split(s, ",") {
		seed, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid seed %q", part)
		}
		seeds = append(seeds, seed)
	}
	return seeds, nil
}

// parseRegion parses a region size: N (square) or WxH.
func parseRegion(s string) (int32, int32, error) {
	w, h, square := strings.Cut(s, "x")
	if !square {
		h = w
	}
	rw, err1 := strconv.ParseInt(w, 10, 32)
	rh, err2 := strconv.ParseInt(h, 10, 32)
	if err1 != nil || err2 != nil || rw < 1 || rh < 1 {
		return 0, 0, fmt.Errorf("%q is not N or WxH with positive sizes", s)
	}
	return int32(rw), int32(rh), nil
}

func seedDir(root string, seed uint64) string {
	return filepath.Join(root, "seed-"+strconv.FormatUint(seed, 10))
}

func saveInDir(dir string, w *sim.World) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cp, err := w.Checkpoint()
	if err != nil {
		return err
	}
	_, err = checkpoint.SaveInDir(dir, cp)
	return err
}

// recoverWorld restores seed's run from the newest valid checkpoint in dir.
// It returns a nil world, and no error, when dir has none, so the run starts
// fresh. A checkpoint of a different world (other flags) is an error.
func recoverWorld(dir string, exp sim.Experiment, seed uint64, p sim.Parallelism,
	distribute func(string) sim.WorldOption, stderr io.Writer) (*sim.World, error) {
	cp, path, skipped, err := checkpoint.LoadNewest(dir)
	for _, s := range skipped {
		fmt.Fprintf(stderr, "seed %d: skipped %s: %v\n", seed, s.Path, s.Err)
	}
	if errors.Is(err, checkpoint.ErrNoCheckpoint) {
		fmt.Fprintf(stderr, "seed %d: no checkpoint in %s, starting fresh\n", seed, dir)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("seed %d: recover: %w", seed, err)
	}
	want := exp.Config
	want.Seed = seed
	if cp.Config != want || cp.Rules != exp.Rules || cp.Behavior == nil || *cp.Behavior != exp.Behavior {
		return nil, fmt.Errorf("seed %d: %s is a checkpoint of a different world; run -recover with the flags it was started with", seed, path)
	}
	opts := []sim.WorldOption{sim.WithParallelism(p)}
	if distribute != nil {
		opts = append(opts, distribute(cp.ID))
	}
	w, err := sim.Restore(cp, opts...)
	if err != nil {
		return nil, fmt.Errorf("seed %d: recover: %w", seed, err)
	}
	fmt.Fprintf(stderr, "seed %d: recovered tick %d from %s\n", seed, cp.State.Tick, path)
	return w, nil
}
