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

The goal is to move intent generation into separate worker processes and prove that this cannot change a run: a world driven by N workers, including workers that crash, stall, or answer twice or late, has the same hash at every tick as a single-process run. The long-range design is in [design.md](design.md) §5-7. This section is the part that gets built now.

### Scope decisions

- **Only intent generation is distributed.** The coordinator keeps the committed state and runs the environment, the resolvers, validation and commit, exactly as `Step` does today. Intents are the only phase where each creature's result depends only on S_t and its own random streams. The other phases have global tie-breaks that cross any region boundary: lowest actor ID wins a cell, IDs are allocated in global order, and sprouting shares one stream. Distributing them would need a cross-region conflict protocol, and that is a separate milestone if profiling ever justifies it.
- **Workers are stateless.** Each request carries everything needed to compute one region for one tick: config, behavior rules, and the region's entities plus a halo. A worker holds no world state between requests, so a failed request can be sent to any other worker, and "ownership" means only the coordinator's current assignment of a region to a worker. Stateful workers that receive deltas are a later bandwidth optimization.
- **The coordinator builds the observations** (design §7's first option). The halo is `SenseRadius` cells wide: a creature reads nothing farther away than that, and it reads cells at distance 1 for free neighbors. The tests in 5.1 check this, not just the argument.
- **Standard library only.** The design doc suggests gRPC and PostgreSQL. The project has no external dependencies, so workers use HTTP (`net/http`) with `encoding/gob` bodies, and durability uses the existing atomic checkpoint files. The `Executor` interface keeps transport out of the protocol, so gRPC could be added later without changing it.
- **The plan does not promise a speedup.** At 320² the sequential part of a tick (clones, environment, resolvers, validation) is about 55 of 119 ms, and the network adds serialization on top. Results are measured against the sequential and parallel baselines (design §9, layer 4) and not assumed to be faster.

### Steps

1. **Region-local intent generation** (done; `internal/sim/region.go`, in process, no transport yet). The behavior index learns to cover a window of the world (a region plus its halo) instead of the whole grid. Add `GenerateRegion(config, rules, input)`, which returns intents for the living creatures whose S_t position lies inside the region, in ascending ID order. The sequential and parallel generators become the special case of one window covering the world, so only one implementation can drift.
   - *Exit:* for regular region grids (1x1, sizes that do not divide the world, a region larger than the world), merging every region's output with `mergeIntents` equals the sequential intents at every tick. A test with a halo one cell too narrow must diverge, which shows the halo width is the real bound.
   - Met. `TestRegionIntentsMatchSequential` covers seven layouts from 1x1 to larger than the world, seeds 1-4 over 150 ticks, plus a sense radius of 6 to show the halo follows the rules. `TestRegionIntentsDivergeWithNarrowHalo` and `TestGenerateRegionRejectsMalformedInput` cover the rest. The windowed index leaves sequential intent generation as fast as before (about 63 ms at 320²). On a 48² world, regions of 7x5 to 48x48 cost 1.3-2.4x the sequential generator in total, mostly in building per-region maps; one-cell regions cost about 20x.
2. **Work protocol and the local executor** (done; `internal/distrib`, `sim.WithBehaviorExecutor`). A new package (`internal/distrib`) gets plain-data `RegionInput` and `RegionResult` types. Each piece of work is identified by (world ID, tick, region ID, assignment epoch, input hash). The input hash is SHA-256 over the region's entities in the canonical `hash.go` encoding, and the result hash covers the intents. Add an `Executor` interface, a `LocalExecutor`, and a coordinator that partitions S_t, fans the inputs out, checks each result, and merges. The checks: the identity matches the current assignment, and every intent's actor is a living creature inside that region in S_t, so a buggy worker cannot act for creatures it does not own. The coordinator plugs in as the world's intent generator. Like `WithParallelism`, distribution is an execution setting: it is kept out of the config, the hash and checkpoints, so distributed worlds can still be checkpointed.
   - *Exit:* the hash tests and checkpoint resume tests pass for distributed runs across region sizes and executor counts, and also when a run switches between sequential, parallel and distributed at a checkpoint.
   - Met. `TestDistributedHashesMatchSequentialEveryTick` runs seeds 1-4 for 150 ticks with regions of 1x1, 7x5, 13x13, 10x30 and larger than the world, each on 1, 2 and 4 executors, and checks every executor got its share. `TestDistributedCheckpointResume` and `TestGenerationModeCanChangeAtCheckpoints` (six legs: distributed, sequential, distributed, parallel, distributed, sequential) match an uninterrupted sequential run. `TestDistributedWithPlayersMatchesSequential` adds players, and `TestTamperedResultsFailTheTick` covers eleven kinds of bad result, each failing the tick with the full committed state unchanged. Two choices beyond the text above: the input hash covers the config and behavior rules as well as the region input (`sim.HashRegionTask`), because they decide the intents too; and the coordinator does not recompute results, so a worker that runs the rules wrongly for its own creatures is not caught. That is the boundary design §5 draws between a buggy worker and a wrong one.
3. **Failures, fencing and retries** (done; `internal/distrib/coordinator.go`, `fault.go`), with a fault-injecting executor driven by a deterministic script. Each request has a deadline. If a worker fails, the region gets a new epoch and goes to another executor. A late result from an old epoch is rejected. A duplicate with the same result hash is ignored, and a duplicate with a different result hash fails the tick visibly. A malformed result also fails the tick. Either way the committed state is untouched, because `Step` already rolls back when the generator fails. If retries run out, the tick fails as well, and no partial tick is ever committed.
   - *Exit:* every worker-side row of design §9's layer 3 table has a test (drop, delay, duplicate, conflicting duplicate, old epoch, crashed worker). A property test runs random fault schedules over hundreds of ticks and must match the sequential hashes at every tick. Rollback tests compare the full committed state after each failed tick.
   - Met. `TestRecoverableFaults` covers drop, delay, duplicate, stale epoch and a failed request; `TestLateAnswerAfterTheTick`, `TestConflictingDuplicateFailsTheTick`, `TestConflictWithTheLastRegionIsCaught`, `TestRetriesExhaustedFailsTheTick`, `TestCrashedWorker` and `TestRetriesSkipExecutorsThatFailedThisTick` cover the rest, each failed tick compared on the full state. `TestRandomFaultSchedules` runs three schedules for 300 ticks with about 10% of attempts faulted: roughly a tenth of ticks fail and are stepped again, and every committed tick matches the sequential hash. The policy as built:
     - All of a tick's messages (replies, deadlines, and results handed to `Coordinator.Deliver`, the path for out-of-band duplicates) go through one unbounded inbox, handled by one goroutine in arrival order.
     - A result whose work ID is not the region's current assignment is stale: counted and ignored. If it came back as the current attempt's reply, that attempt has failed. A result for the current assignment that fails `Check` fails the tick. So does a second result for it with a different hash; one with the same hash is counted and ignored.
     - A failed attempt (error, deadline, or stale reply) gives the region a new epoch and goes to the next executor not yet failed this tick, up to `MaxAttempts` (default 3), after which the tick fails. Epochs only grow for the coordinator's lifetime. The deadline is posted to the inbox before the attempt's context is cancelled, so anything a given-up attempt sends afterwards is stale.
     - A region is done only when a result is accepted *and* its current attempt has replied or passed its deadline. Without that, a conflicting result delivered just before the honest reply could commit when its region finishes the tick last; `TestConflictWithTheLastRegionIsCaught` fails without it.
4. **Remote workers** (done; `internal/distrib/remote.go`, `cmd/simworld-worker`). `cmd/simworld-worker` serves `ComputeRegion` and `Health` over HTTP with bounded request sizes and a protocol version in every message. A `RemoteExecutor` talks to it, and workers come from a static address list (`-worker-addrs`) with health checks. Discovery and registration are deferred.
   - *Exit:* `cmd/simworld -seeds 1-4 -worker-addrs ...` against four worker processes on localhost prints the same trace hashes as a sequential run. An integration test starts real worker processes, kills one mid-run, and the run still matches.
   - Met. `TestRemoteWorkersMatchSequentialTrace` (`cmd/simworld`) builds the worker, starts four processes and compares the whole output of `-seeds 1-4 -trace` with a sequential run. `TestKilledWorkerDoesNotChangeTrace` kills one with SIGKILL after its 100th task and the output is unchanged. By hand, the default 80x80 world for 300 ticks matched byte for byte (2.0 s sequential, 3.9 s on four workers with 32x32 regions). The API: `POST /v1/compute` takes a gob `Task` and returns a gob `Result`; `GET /v1/health` returns JSON with the protocol version and tasks served. Both directions carry a `Simworld-Protocol` header, checked before any body is decoded, and request bodies are bounded (`-max-request-bytes`, default 256 MB). Status codes: 400 for a wrong protocol or undecodable body, 413 for too large, 422 for a task that fails its checks. A `HealthMonitor` checks every worker each second and feeds `Options.Live`, so a dead worker gets no first attempts. A request in flight to a worker that dies fails at once, and one to a worker that hangs is cancelled at the deadline (`-deadline`, default 10 s). The CLI refuses to start when no worker answers its health check.
5. **Coordinator crash recovery** (done; `checkpoint.LoadNewest`, `cmd/simworld -checkpoint-dir -recover`). Because ticks are deterministic, recovery is replay: the coordinator writes a checkpoint every K ticks with the existing atomic `Save`. After a restart it loads the newest checkpoint that passes validation and its hash check, skipping corrupt ones, and recomputes from there. A tick that is not in a durable checkpoint may be recomputed, and it recomputes to the same state, so no committed tick is ever applied with a different result (design §6's recovery contract).
   - *Exit:* a test kills the coordinator process mid-run, restarts it from the checkpoint directory, and gets the same hash at every tick as an uninterrupted run, including when the newest checkpoint is truncated or corrupt.
   - Met. `TestCoordinatorRecoversAfterKill` (`cmd/simworld`) runs the coordinator as its own process, generating intents on three worker processes. It is SIGKILLed once it has checkpointed tick 200 of 800, then recovered three ways: from the newest checkpoint, from the one before when the newest is truncated, and from the third newest when the two newest have a changed digit. Every tick's hash after recovery matches an uninterrupted sequential run. `TestLoadNewestSkipsBadCheckpoints` (`internal/checkpoint`) adds a stray temporary file and a file whose name disagrees with its tick. The details:
     - `-checkpoint-dir DIR` writes `DIR/seed-N/checkpoint-<tick>.json` with the atomic `Save` at tick 0 and every `-checkpoint-every` ticks (default 100).
     - `-recover` restores each seed from `checkpoint.LoadNewest`, the newest file that loads, matches its hash, passes the commit checks and is named for its own tick; it lists what it skipped. A seed with no checkpoint starts fresh, and a checkpoint of a world built with other flags is refused. `-ticks` then means the tick to reach, so the recovered run ends where the uninterrupted one would.
     - Ticks after the last durable checkpoint are recomputed, to the same states, so no tick is ever committed twice with different results.
     - Nothing prunes old checkpoints yet.
6. **Measurement.** Extend `BenchmarkStep` with distributed runs over the local executor and over localhost workers. Report time per phase on the coordinator, bytes per tick on the wire, halo overhead per region size, and the time to recover from one lost worker.
   - *Exit:* a table here comparing sequential, parallel and distributed execution (local and remote) at 160², 320² and 640², and a short note on where the time goes.

### Not in this milestone

Distributed resolvers or environment, stateful workers or halo deltas, dynamic repartitioning or load balancing, more than one coordinator per world, PostgreSQL, gRPC, auth or TLS between coordinator and workers, and exposing distribution through the HTTP control API. These follow, in roughly that order of likelihood, once the steps above show the protocol is correct.

## Game track

A separate track builds an MMO on the engine; see [game.md](game.md). Its first slice, G1 (two players in one world), comes next, ahead of milestone 5 step 2. The two do not depend on each other: milestone 5 changes where the AI's intents come from, and G1 adds player intents next to whatever generator is in use. They share an idea (never trust an intent's source), and whichever lands second reuses the first one's validation. The rules for player inputs are specified in [tick-semantics.md](tick-semantics.md#external-inputs).

G1 step 1, the engine side, is done: creature controllers, ticks that take player inputs, and an input log that replays to the same hash at every tick. G1 steps 2 and 3, the game server (`cmd/simworld-game`) and its browser client, are done too, so G1 is complete. [game.md](game.md#g1-two-players-in-one-world) lists what the first playtest showed.
