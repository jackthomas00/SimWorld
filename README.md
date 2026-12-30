# SimWorld

A deterministic ecosystem simulator in Go, built to grow from one process into a distributed system of simulation workers.

The ecosystem (plants, herbivores, predators on a grid) is the workload. The engineering goals are these:

- deterministic, atomic ticks;
- reproducible runs;
- checkpoints and recovery;
- eventually, a world partitioned across workers that still produces the same results as a single process.

## Running

```bash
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
| `internal/checkpoint` | Versioned JSON checkpoint files: hash-verified load, atomic save |
| `internal/scheduler` | One goroutine per world that serializes control commands and ticks |
| `internal/api` | HTTP control API over the scheduler |
| `cmd/simworld` | CLI for seed sweeps, with checkpoint save and resume |
| `cmd/simworld-server` | Serves the control API |
| `internal/rl`, `cmd/simworld-rl`, `python` | Reinforcement learning: an agent learns to forage |

## Docs

| Doc | Read it for |
| --- | ----------- |
| [docs/roadmap.md](docs/roadmap.md) | Where the project is and what comes next |
| [docs/tick-semantics.md](docs/tick-semantics.md) | The spec: what one tick does, in what order, and what is guaranteed |
| [docs/control-api.md](docs/control-api.md) | HTTP endpoints and the scheduler's concurrency model |
| [docs/ecosystem-tuning.md](docs/ecosystem-tuning.md) | How the default rules were tuned, and the open ecosystem problems (parked) |
| [docs/rl.md](docs/rl.md) | The reinforcement learning task, how to train on it, and results |
| [docs/design.md](docs/design.md) | Long-range design reference: distributed protocol, persistence, partitioning |
