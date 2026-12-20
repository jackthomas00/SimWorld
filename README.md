# SimWorld

A game about a small living world, written in Go and played in the browser. The aim is villages of NPCs that farm, trade, go hungry and fight over what they need, with you as one person who can change how it goes.

Today it is a multiplayer world of animals, day and night, where people hunt, farm and build homes, with two villages of NPCs that farm and trade with each other. See [docs/game.md](docs/game.md) and the [current plan](docs/villages-plan.md).

It runs on a deterministic simulation engine, which was the project's first goal: atomic ticks, reproducible runs, checkpoints and replay, and work spread over several processes with the same results as one.

## Running

```bash
go run ./cmd/simworld-game -addr localhost:8090   # the game, at http://localhost:8090/
go test ./...                     # full suite (about 30s); -short skips the long ecosystem test
go test -race ./...               # includes concurrent Step/reader tests
go run ./cmd/simworld -seeds 1-8  # run the default ecosystem across seeds
go run ./cmd/simworld -seeds 3 -trace -every 50   # census and state hash per sample
go run ./cmd/simworld -seeds 3 -ticks 1000 -save run.json
go run ./cmd/simworld -resume run.json -ticks 1000 -trace -every 50
go run ./cmd/simworld-server -addr localhost:8080  # HTTP control API, see docs/control-api.md
```

## Layout

| Path | Contents |
| ---- | -------- |
| `internal/sim` | World state, the tick pipeline (`transition.go`), per-phase resolvers, validation, decision randomness, behavior and experiment harness |
| `internal/game` | The game server and its browser client |
| `internal/checkpoint` | Versioned JSON checkpoint files: hash-verified load, atomic save |
| `internal/scheduler` | One goroutine per world that serializes control commands and ticks |
| `internal/api` | HTTP control API over the scheduler |
| `cmd/simworld-game` | Runs the game |
| `cmd/simworld` | CLI for seed sweeps, with checkpoint save and resume |
| `cmd/simworld-server` | Serves the control API |

## Docs

| Doc | Read it for |
| --- | ----------- |
| [docs/game.md](docs/game.md) | What the game is and where it is going |
| [docs/villages-plan.md](docs/villages-plan.md) | The current plan: two villages of NPCs |
| [docs/game-history.md](docs/game-history.md) | How the existing game mechanics work, with measurements |
| [docs/roadmap.md](docs/roadmap.md) | The engine milestones, all done |
| [docs/tick-semantics.md](docs/tick-semantics.md) | The spec: what one tick does, in what order, and what is guaranteed |
| [docs/control-api.md](docs/control-api.md) | HTTP endpoints and the scheduler's concurrency model |
| [docs/ecosystem-tuning.md](docs/ecosystem-tuning.md) | How the default rules were tuned, and the open ecosystem problems (parked) |
| [docs/design.md](docs/design.md) | Long-range design reference: distributed protocol, persistence, partitioning |
