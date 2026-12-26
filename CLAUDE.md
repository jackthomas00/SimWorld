# CLAUDE.md

SimWorld is a game about a small living world: villages of NPCs farm, trade, go hungry and fight over what they need, and one to eight players are people in it who can change how it goes. It is written in Go, with a browser client. Read [docs/game.md](docs/game.md) first. The next work is the two-village prototype in [docs/villages-plan.md](docs/villages-plan.md).

**The goal is a fun game.** The project began as a deterministic, distributed simulation engine. That work is finished and is what the game runs on, but its guarantees are no longer goals. Don't defend them for their own sake, and don't propose engine or infrastructure work the game has no need for.

## How to work on the game

- **Judge a feature by two questions:** does it make the villages more interesting to watch, or give the player a new way to affect them? If neither, say so before building it.
- **Smallest playable version first.** Get something on screen, look at it, then decide. Remove what turns out dull.
- **No spec, replay, hash or distributed-run work for new mechanics.** Ordinary tests of what the mechanic does are enough.
- **NPCs and players follow the same rules**, through the same inputs.
- **Simple rules before clever AI.** Villagers must be able to show what they are doing and why.

## Commands

```bash
go test ./...                     # full suite, about 2 minutes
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
go run ./cmd/simworld-game -addr localhost:8090      # game server and client at http://localhost:8090/; records to game-data/<timestamp>/; ten villagers live in each of the two villages, -villagers 0 leaves it empty
go run ./cmd/simworld-bots -hz 2,5,10 -bots 10,100 -ticks 100   # load test: in-process server per run, results as table rows
go run ./cmd/simworld -resume game-data/<run>/checkpoint-00000000.json -log game-data/<run>/inputs.jsonl -ticks 0 -trace  # replay a game session
```

Standard library only so far (`go 1.25`); the client gets server-sent events and sends POSTs. Ask before adding a dependency.

## Where things are

- [docs/game.md](docs/game.md): **the direction**. What the game is, the order things come in, and open decisions.
- [docs/villages-plan.md](docs/villages-plan.md): the current plan.
- [docs/game-history.md](docs/game-history.md): how the existing mechanics work and the measurements behind their settings. Its goals are out of date.
- [docs/tick-semantics.md](docs/tick-semantics.md): what a tick does, in detail. Useful to look things up in; it describes the engine as of December 2026.
- From the engine project, for reference only: [docs/roadmap.md](docs/roadmap.md), [docs/control-api.md](docs/control-api.md), [docs/design.md](docs/design.md), [docs/ecosystem-tuning.md](docs/ecosystem-tuning.md). Finished or superseded game plans: [docs/g2-plan.md](docs/g2-plan.md), [docs/g3-plan.md](docs/g3-plan.md).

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
| `work.go` | gathering wood and stone, building walls, doors, beds and hearths, seeds and planting, harvesting food from plants, tools and stores: `WorkRules` and the work phase, resolved in a drawn order |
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

`internal/checkpoint` holds versioned JSON checkpoint files: `Save` is atomic (temp file, fsync, rename, dir fsync), and `Load` validates the state and verifies its hash. `dir.go` keeps a directory of them, one per tick, and `LoadNewest` returns the newest usable one, skipping truncated or corrupt files. `internal/inputlog` stores input logs as JSON Lines (a header, then one record per tick); a torn last line is dropped on load, and when to `Sync` is the caller's choice. `internal/scheduler` runs one goroutine per world that executes every command between ticks; nothing else touches the `World`. `internal/api` is the HTTP layer over it and `cmd/simworld-server` serves it. `internal/game` is the game server: sessions, inputs queued until the next tick, SSE pushes, idle expiry, and an input log plus checkpoints for every session. Each player is sent only a window around their creature, as changes after the first event (`view.go`: one shared view built per tick, one window cut and diffed per stream, exact energy only near the player). The browser client sends which keys are held and what the pointer presses on (a cell, or food by ID), and `hold.go` turns them into a move, a feed and a gather, build or plant each tick. `homes.go` remembers each player's bed and picks the cell their next person joins at. `village.go` builds the two villages into a new world, finds them again from the seed, and drops inputs that would change them. `villagers.go` holds the people the server plays: a `crew` per village shares a store, hands out jobs by what it is short of and sets its price for stone from its stock, its traders swap goods at the other village's store, its keeper minds the storehouse and trades with players (`standing.go`), each villager has a session nobody can log in to, and `decide` fills in its inputs every tick and says what they are doing and why; `route.go` finds their way. The server also serves that client (`internal/game/static/index.html`). `cmd/simworld-game` runs it, and `cmd/simworld -resume ... -log ...` replays its recordings. `internal/game/bots` are simulated players that use only the HTTP and SSE API; `cmd/simworld-bots` runs them as load tests, and the server reports its side at `/game/stats`. `internal/web` is the browser viewer (one embedded `static/index.html`, canvas with 8x8 pixel-art sprites); it only talks to the API. `cmd/simworld` is the seed-sweep CLI; `-save`/`-resume` write and continue checkpoint files, and `sim.RunWorld` samples on absolute ticks so resumed traces line up with uninterrupted ones.

## Engine and game

- Game code (`internal/game`, `cmd/simworld-game`) imports engine code (`internal/sim` and the rest), never the reverse.
- What physically happens in the world (moving, eating, building, handing things over) belongs in `internal/sim`. Who decides to do it, and why, belongs in `internal/game`, villagers included.
- Change the engine freely when the game needs it. `internal/distrib`, `internal/scheduler`, `internal/api`, `internal/web` and `cmd/simworld-worker` are not used by the game. Keep them compiling; if that gets in the way, propose removing them.

## Tick pipeline

`Step` takes the write lock, deep-copies the committed state into a **snapshot** (for intent generation) and a **working** copy (for mutation), then runs: external inputs (`StepWith` only: checked against the snapshot, control changes applied to working), aging, then environment (growth, seeding, sprouting, immigration, tree and outcrop growth), then metabolism and people's healing, then intent generation (reads the snapshot S_t, not the post-environment state; generated intents for controlled creatures are dropped and accepted player intents merged in), then movement, feeding, reproduction, work (people's gathering, building and planting), `removeDead`, `Tick+1`, `validateState`, and finally publishes with a single assignment. Any error leaves the committed state untouched.

## What to keep working

- **A tick finishes or changes nothing.** `Step` works on a copy, and any error leaves the committed state as it was.
- **Checkpoints save and load the whole world.** A new state field needs handling in `clone`, `validateState` and the checkpoint JSON. `Load` also checks the state's hash, so add the field in `hash.go` too.
- **Randomness comes from the seed.** In `internal/sim` use `NewDecisionRandom` with a new decision kind, not `math/rand`, and go over `CreatureIDs` / `PlantIDs` or sorted IDs rather than Go maps. This costs little and makes bugs repeatable. Code in `internal/game` may be looser.
- **Amounts are conserved.** Wood, stone, seeds and food go somewhere or are lost by a rule; they never appear or vanish by accident. Overflow is an error.
- **Locks:** `Step` must not call the public getters, because they take the same lock. `behavior` is read by several goroutines when `WithParallelism` is set, so it stays read-only after `newBehavior`.

## Old guarantees, and when their tests fail

The suite still checks exact replay, pinned hashes, and parallel and distributed runs that match sequential ones. Leave those tests alone while they pass. When game work breaks one:

- A pinned value, such as `TestStateHashGolden`: update it, and say so in the commit.
- A test that only guards replay, the input log, or parallel and distributed runs: don't bend the game to satisfy it. Propose dropping the test, or the feature behind it, and do so once the user agrees.
- A test of rollback, checkpoints, validation or a game rule: treat it as a real bug until shown otherwise.

## Conventions

- Update `docs/game.md` when the direction changes or an open decision is made, and the current plan when a step lands. Don't add to the history, roadmap or old plans. If a change makes `docs/tick-semantics.md` wrong, fix the lines that are wrong; new mechanics need no section there.
- Rules are validated when their phase runs, so invalid rules make `Step` fail rather than panic.
- Worlds built with `WithIntentGenerator` cannot be checkpointed. Use `WithBehavior` for anything that must be saved.
- `DefaultRules` and `DefaultBehaviorRules` belong to the engine's experiments. Tune the game in `internal/game/world.go` instead.
- Commit messages: short imperative subject ("Add checkpoint files with hash-verified load and atomic save"), then at most a short paragraph on what changed and why. Plain text only: git and GitHub's commit view don't render HTML or Markdown, so no `<details>` in commits.
- Pull request descriptions: one or two sentences saying what the PR does, then everything else (how it works, test results, follow-ups) inside a collapsed block:

  ```markdown
  Adds checkpoint directories so a crashed coordinator resumes from the newest good checkpoint.

  <details>
  <summary>Details</summary>

  ...

  </details>
  ```

  Keep the blank lines around the content inside `<details>`, or GitHub won't render the Markdown in it. The template is `.github/pull_request_template.md`.
