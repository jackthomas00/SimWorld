# Roadmap

The ecosystem is a workload, not the goal. Each milestone must leave the simulation provably deterministic, so the next one has a reference to check against.

## 1. Simulation core: done

- Creature and plant state behind a `World` with an atomic `Step` that runs on a private working copy, validates it, and then publishes it.
- Fixed phase order: environment (aging, growth, seeding and sprouting, metabolism), intents, movement, feeding, reproduction, cleanup. Deterministic conflict resolution throughout.
- Counter-based randomness keyed by (seed, tick, actor, decision kind, ordinal).
- Rule-based herbivore and predator behavior, an experiment harness, and a seed-sweep CLI.
- Integration tests for rollback, determinism and concurrent access.
- Ecosystem tuning reached about 70-80% coexistence over 4000 ticks and is **parked**; see [ecosystem-tuning.md](ecosystem-tuning.md).

## 2. Hashing, checkpoints and replay: done

The goal is to prove that two runs are identical, and that a run can stop and resume without changing its outcome.

1. **Canonical state hash** (done). Encode `WorldState` in a fixed binary layout: tick, `NextEntity`, then every creature and plant in ID-slice order (that order drives phase iteration, so it is part of the state), field by field. Hash the result with SHA-256. Do not hash JSON or map iteration order.
   - *Exit:* two runs from the same seed produce the same hash at every tick for 1000 ticks. A golden-hash test pins the hash for one seed at one tick, so any change to the rules or to determinism fails it.
2. **Checkpoint save and load** (done; `internal/checkpoint`). Use a versioned JSON snapshot holding the schema version, world ID, config, `Rules`, `BehaviorRules`, the full `WorldState` and its hash.
   - On load, run `validateState`, recompute the hash, and reject any mismatch.
   - The intent generator is a func, so a checkpoint must store `BehaviorRules` and rebuild the generator from them. Worlds built with `WithBehavior` can be checkpointed. Worlds built with a custom `WithIntentGenerator` are refused.
   - *Exit:* run N ticks, save, load into a fresh `World` and run M more ticks. The hashes must match an uninterrupted N+M run at every tick.
3. **CLI support** (done). `-trace` prints the state hash of every sample. `-save PATH` writes each run's final state to a checkpoint (`{seed}` in the path is replaced by the seed), and `-resume PATH` continues a saved run for `-ticks` more ticks.
   - Samples fall on absolute ticks, so a resumed run's trace lines match an uninterrupted run's line for line.
4. **Event log (optional).** The movement, feeding and reproduction resolvers already return outcomes and rejections, and these could become a per-tick event record. Defer this until replay or debugging needs it.

## 3. Control API: done

See [control-api.md](control-api.md).

- A single scheduler goroutine owns each world (`internal/scheduler`). Every command runs between ticks, so reads see committed states only and the way a world is driven cannot change its outcome.
- HTTP endpoints (`internal/api`, `cmd/simworld-server`) for create, list, inspect, full state, step, start/resume (with an optional pace and stop tick), pause, delete, checkpoint download, and restore or create from a checkpoint.
- *Exit:* worlds driven over HTTP, and through random mixes of steps, runs, pauses and reads, match direct runs hash for hash. Checkpoints downloaded from the API resume identically.
- Deferred: server-side checkpoint storage, streaming updates, auth.

## 4. Parallel execution: done

- Profile, then compute intents per region on goroutines and merge them deterministically.
- Profiling (done): `BenchmarkStep` and `BenchmarkStepPhases` in `internal/sim/bench_test.go` time a tick, and each phase, on worlds of 80² to 640² at default densities. Intent generation took 83-93% of a tick, mostly in map lookups by position.
- Grid index (done): the behavior generator indexes the snapshot in per-cell arrays instead of maps. With results unchanged, intent generation became 5-7x faster and a full tick 3-5x faster (320²: 401 ms to 117 ms). Intents are now about 50-60% of a tick, so parallelizing them alone has a ceiling of about 2x; the clones, resolvers and validation are the rest.
- Parallel intents (done): `WithParallelism` / `NewParallelBehaviorGenerator` generate intents per tile on a worker pool and merge them into exactly the sequential output. `TestParallelIntentsMatchSequential` compares intents every tick across worker counts and tile sizes (1x1, sizes that do not divide the world, larger than the world), and the hash and checkpoint tests show parallel runs and runs that switch settings at a checkpoint match sequential ones. The CLI takes `-workers` and `-tile`; the scheduler keeps a world's setting across restore.
- *Exit:* the same state hashes as sequential execution, plus a benchmark of the speedup. Met. `BenchmarkStepParallel`, 16 workers on a 16-core Threadripper 3960X, against one worker:

  | World | Intents | Full tick |
  | --- | --- | --- |
  | 160² | 13.9 → 4.4 ms (3.2x) | 25.7 → 16.8 ms (1.5x) |
  | 320² | 64 → 17 ms (3.8x) | 119 → 75 ms (1.6x) |
  | 640² | 386 → 107 ms (3.6x) | 746 → 476 ms (1.6x) |

  Tile sizes from 8 to 64 make little difference. Two limits remain. At 320², about 11 of the 17 ms of parallel intent generation still runs on the calling goroutine (building the index, about 5 ms; merging, about 4 ms; tiling, about 2 ms). And the rest of the tick (two clones, environment, resolvers, validation) is sequential, about 55 ms.
- Not done: the HTTP API creates worlds with sequential generation; exposing parallelism there is a later option.

## 5. Distributed workers

- Region ownership, a coordinator, barrier-based ticks and worker failure recovery.
- See [design.md](design.md) §5-7.
