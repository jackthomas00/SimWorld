# CLAUDE.md

SimWorld is a deterministic ecosystem simulator in Go (plants, herbivores, predators on a grid). The ecosystem is only the workload. The real goals are atomic ticks, reproducible runs, checkpoints and replay, and eventually a world partitioned across workers that gives the same results as a single process.

There are two tracks: the **engine** (everything above, tracked in the roadmap) and a **game**, an MMO built on the engine to learn real-time multiplayer system design. The game track is planned in [docs/game.md](docs/game.md). G1, the first slice, is built: the engine side (creature controllers, player inputs, an input log with replay), the game server and its browser client. G2, people who gather and build, is in progress; see [docs/g2-plan.md](docs/g2-plan.md). G3, doors, farming, terrain, homes and a beginner village, is in progress: doors, planting, water, stone, beds, the beginner village and cooking are in; keeping the world across restarts is next; see [docs/g3-plan.md](docs/g3-plan.md).

## Commands

```bash
go test ./...                     # full suite, about 50s
go test -short ./...              # skips the long ecosystem and 1000-tick hash tests
go test -race ./...               # needed for the concurrent Step/reader tests
go test ./internal/sim -run TestStateHashGolden
go run ./cmd/simworld -seeds 1-8                # seed sweep with default rules
go run ./cmd/simworld -seeds 3 -trace -every 50 # census and state hash per sample
go run ./cmd/simworld -seeds 3 -width 320 -height 320 -plants 19200 -herbivores 5120 -predators 768 -workers 16 -ticks 200  # parallel intents
go test ./internal/sim -run '^$' -bench 'BenchmarkStep'   # tick, phase and parallel benchmarks (several minutes)
go test ./internal/distrib -run '^$' -bench . -benchtime 10x   # sequential vs parallel vs distributed, halo overhead, lost workers
go run ./cmd/simworld -seeds 1-4 -ticks 1000 -save 'run-{seed}.json'
go run ./cmd/simworld -resume run-3.json -ticks 1000 -trace
go run ./cmd/simworld-worker -addr localhost:8101   # a stateless intent worker; start several
go run ./cmd/simworld -seeds 1-4 -trace -worker-addrs localhost:8101,localhost:8102 -region 32   # intents on the workers, same output
go run ./cmd/simworld -seeds 3 -ticks 2000 -checkpoint-dir runs -checkpoint-every 100   # after a crash, rerun with -recover to continue
go run ./cmd/simworld-server -addr localhost:8080   # HTTP control API, viewer at http://localhost:8080/
go run ./cmd/simworld-game -addr localhost:8090      # game server and client at http://localhost:8090/; records to game-data/<timestamp>/
go run ./cmd/simworld-bots -hz 2,5,10 -bots 10,100 -ticks 100   # load test: in-process server per run, results as table rows
go run ./cmd/simworld -resume game-data/<run>/checkpoint-00000000.json -log game-data/<run>/inputs.jsonl -ticks 0 -trace  # replay a game session
```

No external dependencies; standard library only (`go 1.25`). The engine stays that way. The game layer is stdlib-only too for now: it uses server-sent events and POST rather than WebSockets (see [docs/game.md](docs/game.md#open-decisions)).

## Where things are

- [docs/roadmap.md](docs/roadmap.md): current milestone and what comes next. Read it first.
- [docs/tick-semantics.md](docs/tick-semantics.md): **the spec**. Phase order, conflict resolution, RNG algorithm, hash and checkpoint guarantees. Each phase has an "Implementation details" section that must match the code.
- [docs/control-api.md](docs/control-api.md): HTTP endpoints and the scheduler's concurrency model.
- [docs/ecosystem-tuning.md](docs/ecosystem-tuning.md): how the default rules were chosen. Tuning is parked.
- [docs/design.md](docs/design.md): long-range design (distributed protocol, partitioning). This is reference material, not what is built today.
- [docs/game.md](docs/game.md): the game track. Boundaries with the engine, how player input becomes intents, the first slice (G1), and open decisions.

Code:

| File (`internal/sim`) | Role |
| --- | --- |
| `world.go` | `World` (mutex-guarded), `WorldState`, options (`WithRules`, `WithBehavior`, `WithIntentGenerator`), `clone` |
| `transition.go` | `World.Step` / `World.StepWith`: the tick pipeline and commit |
| `replay.go` | `TickRecord`, `World.StepRecorded`, `Replay`: a checkpoint plus the record of every tick's inputs reproduces a run with players |
| `inputs.go` | external (player) inputs: joins, releases, player intents, their checks against S_t, `TickReport`, and the merge with generated intents |
| `people.go` | `PersonRules`, where joining players' people are placed, and healing |
| `environment.go` | aging, plant growth, seeding and sprouting, metabolism |
| `fertility.go` | optional fertility map derived from the seed: limits where plants are placed; not state, so neither hashed nor saved |
| `water.go` | optional lakes and rivers derived from the seed (`WorldConfig.Water`): they keep everything out and never cut land apart; not state, so neither hashed nor saved |
| `rock.go` | optional rocky ground derived from the seed (`FertilityRules.Rock`): nothing grows there by itself and outcrops stand only there; not state |
| `mapcache.go` | remembers the water and rock maps of the last worlds used |
| `immigration.go` | optional population floors: creatures arrive while their kind is below its floor |
| `work.go` | gathering wood and stone, building walls, doors, beds and hearths, and seeds and planting: `WorkRules` and the work phase, resolved in a drawn order |
| `rooms.go` | `Rooms`: closed spaces no animal can walk out of, derived from structures and water; immigrants stay out of them and the game lets players wake up in them |
| `structures.go` | trees, walls, doors, beds, hearths and outcrops: the corner rule every phase shares, and optional growth of trees and outcrops |
| `movement.go`, `feeding.go`, `reproduction.go` | per-phase resolvers; each returns outcomes and rejections |
| `behavior.go` | `BehaviorRules` and the rule-based intent generator |
| `random.go` | counter-based PCG stream per (seed, tick, actor, decision kind, ordinal) |
| `validate.go` | `validateState`, run at every commit and on restore |
| `hash.go` | canonical SHA-256 state hash |
| `restore.go` | `World.Checkpoint` / `sim.Restore` (in memory) |
| `experiment.go` | `NewPopulatedWorld`, `DefaultExperiment`, trial runner |
| `rules.go` | `Rules` and `DefaultRules` |
| `parallel.go` | `Parallelism`, `NewParallelBehaviorGenerator`: per-tile intent generation merged into the sequential order |
| `region.go` | `GridRegions`, `RegionInput`, `HaloWidth`, `GenerateRegion`: intents for one region from its window (region plus halo), the unit of work for distributed workers |
| `region_hash.go` | `HashRegionTask`, `HashIntents`: canonical digests that identify distributed work and its results |

`internal/distrib` distributes intent generation (milestone 5): `Task`/`Result` with a `WorkID` (world, tick, region, epoch, input hash), the `Executor` interface and `LocalExecutor`, and a `Coordinator` whose `Generate` is plugged in with `sim.WithBehaviorExecutor`. It cuts S_t into region tasks, fans them out, and merges with `sim.MergeIntents`. Each attempt has a deadline; a failed one is retried on another executor under a new epoch, stale results are ignored, and a malformed or conflicting result fails the tick (policy in the roadmap's step 3). `fault.go` has `FaultExecutor` and `RandomSchedule` for scripted drops, delays, duplicates, stale epochs and crashes. `remote.go` is the HTTP transport: `Worker` (served by `cmd/simworld-worker`), `RemoteExecutor` and `HealthMonitor`; `cmd/simworld -worker-addrs` uses them.

`internal/checkpoint` holds versioned JSON checkpoint files: `Save` is atomic (temp file, fsync, rename, dir fsync), and `Load` validates the state and verifies its hash. `dir.go` keeps a directory of them, one per tick, and `LoadNewest` returns the newest usable one, skipping truncated or corrupt files. `internal/inputlog` stores input logs as JSON Lines (a header, then one record per tick); a torn last line is dropped on load, and when to `Sync` is the caller's choice. `internal/scheduler` runs one goroutine per world that executes every command between ticks; nothing else touches the `World`. `internal/api` is the HTTP layer over it and `cmd/simworld-server` serves it. `internal/game` is the game server: sessions, inputs queued until the next tick, SSE pushes, idle expiry, and an input log plus checkpoints for every session. Each player is sent only a window around their creature, as changes after the first event (`view.go`: one shared view built per tick, one window cut and diffed per stream, exact energy only near the player). The browser client sends which keys are held and what the pointer presses on (a cell, or food by ID), and `hold.go` turns them into a move, a feed and a gather, build or plant each tick. `homes.go` remembers each player's bed and picks the cell their next person joins at. `village.go` builds the beginner village into a new world, finds it again from the seed, and drops inputs that would change it. The server also serves that client (`internal/game/static/index.html`). `cmd/simworld-game` runs it, and `cmd/simworld -resume ... -log ...` replays its recordings. `internal/game/bots` are simulated players that use only the HTTP and SSE API; `cmd/simworld-bots` runs them as load tests, and the server reports its side at `/game/stats`. `internal/web` is the browser viewer (one embedded `static/index.html`, canvas with 8x8 pixel-art sprites); it only talks to the API. `cmd/simworld` is the seed-sweep CLI; `-save`/`-resume` write and continue checkpoint files, and `sim.RunWorld` samples on absolute ticks so resumed traces line up with uninterrupted ones.

## Engine and game

- Game code (`internal/game`, `cmd/simworld-game`) imports engine code, never the reverse. No engine package may import `internal/game`.
- The determinism rules below apply to the engine unchanged. Game-layer choices (input deadlines, dropped inputs, pacing, what each client is sent) live on top of `Step`, never inside it.
- An engine change the game needs follows the engine's conventions: spec, roadmap, and the hash, checkpoint and rollback tests.
- Don't make the engine generic ahead of need. The ecosystem is the game world for now, and code moves out of ecosystem-specific types only when the game needs something they cannot express.

## Tick pipeline

`Step` takes the write lock, deep-copies the committed state into a **snapshot** (for intent generation) and a **working** copy (for mutation), then runs: external inputs (`StepWith` only: checked against the snapshot, control changes applied to working), aging, then environment (growth, seeding, sprouting, immigration, tree and outcrop growth), then metabolism and people's healing, then intent generation (reads the snapshot S_t, not the post-environment state; generated intents for controlled creatures are dropped and accepted player intents merged in), then movement, feeding, reproduction, work (people's gathering, building and planting), `removeDead`, `Tick+1`, `validateState`, and finally publishes with a single assignment. Any error leaves the committed state untouched.

## Determinism rules (do not break)

- Never let Go map iteration order affect results. Iterate `CreatureIDs` / `PlantIDs`, or sort first (`sortedIDs`). ID-slice order is part of the state and is hashed.
- No `math/rand` or global randomness in simulation code (tests may use it to shuffle inputs). Use `NewDecisionRandom(seed, tick, actor, kind, ordinal)`. Decision-kind IDs in `random.go` are stable; add new ones, never renumber. Actor `0` is the world itself.
- Each decision consumes a fixed, documented number of draws, whatever the outcome.
- Resolvers sort intents explicitly (actor ID, then target or destination) and make every tie-break explicit. Lowest actor ID wins conflicts, except in the work phase, where a draw per actor and tick decides so that no player always wins.
- Rejected births and seedlings do not consume IDs. ID allocation is fully checked before any mutation.
- Overflow (energy, IDs, tick) is an error that aborts the tick; it must never wrap.
- `Step` must not call the public getters, because they take the same lock.
- Intent generation runs on several goroutines when `WithParallelism` is set. `behavior` must stay read-only after `newBehavior`; any cache or scratch buffer must belong to one `generateFor` call, never to the shared index.

## Tests that guard determinism

- `TestStateHashGolden` (`hash_test.go`) pins one hash. **Any change to simulation results fails it.** Update the golden value only for an intended rule change, and say so in the commit.
- `TestStateHashCoversEveryField`: a new field on `Creature`/`Plant`/`WorldState` must be added to the encoding in `hash.go`, and the hash domain tag's version must be bumped when the layout changes. New state fields also need to be handled in `clone`, `validateState` and the checkpoint JSON in `internal/checkpoint`.
- `TestDefaultEcosystemCoexists` pins seeds 1, 2, 3 and 5 coexisting with the default rules.
- Checkpoint resume tests: save after N ticks, load, run M more; the hashes must equal an uninterrupted N+M run.
- Replay tests (`replay_test.go`, `internal/inputlog`): a session with players replays from a checkpoint plus its input log to the same hash at every tick, and tampered, missing or repeated records are detected.
- Rollback tests compare the full committed state, not just the tick.
- `TestControlCommandsDoNotChangeOutcome` (`internal/scheduler`) and the `internal/api` tests check that worlds driven through the scheduler or HTTP match direct runs hash for hash.

## Conventions

- When behavior changes, update `docs/tick-semantics.md` (the spec and the implementation details) in the same change. Update `docs/roadmap.md` when a milestone item lands, and `docs/game.md` when a game-track item lands or an open decision there is made.
- Rules are validated when their phase runs, so invalid rules make `Step` fail rather than panic. `BehaviorRules.Validate` covers the behavior rules.
- Worlds built with `WithIntentGenerator` cannot be checkpointed. Use `WithBehavior` for anything that must be saved.
- Don't re-tune ecosystem weights (`DefaultRules`, `DefaultBehaviorRules`) unless asked. Milestones 2 (hashing, checkpoints, replay), 3 (control API), 4 (parallel intent generation) and 5 (distributed workers) are done; see the roadmap for what is next.
- Commit messages: short imperative subject ("Add checkpoint files with hash-verified load and atomic save"), then at most a short paragraph on what changed and why. Plain text only: git and GitHub's commit view don't render HTML or Markdown, so no `<details>` in commits.
- Pull request descriptions: one or two sentences saying what the PR does, then everything else (how it works, test and benchmark results, spec and roadmap changes, follow-ups) inside a collapsed block:

  ```markdown
  Adds checkpoint directories so a crashed coordinator resumes from the newest good checkpoint.

  <details>
  <summary>Details</summary>

  ...

  </details>
  ```

  Keep the blank lines around the content inside `<details>`, or GitHub won't render the Markdown in it. The template is `.github/pull_request_template.md`.
