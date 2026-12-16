# Control API

`cmd/simworld-server` serves an HTTP API for creating, running and inspecting worlds under `/v1/`, and a browser viewer at `/` (`internal/web`) that draws the grid and drives worlds through this same API. It adds no simulation behavior: a world driven over HTTP passes through exactly the states of a world stepped directly, and its hashes match `cmd/simworld -trace` for the same config and seed.

```bash
go run ./cmd/simworld-server -addr localhost:8080
curl -XPOST localhost:8080/v1/worlds -d '{"id":"demo","config":{"seed":3}}'
curl -XPOST localhost:8080/v1/worlds/demo/step -d '{"ticks":100}'
curl -XPOST localhost:8080/v1/worlds/demo/start -d '{"until_tick":1000}'
curl localhost:8080/v1/worlds/demo
curl localhost:8080/v1/worlds/demo/checkpoint > demo.json
```

## Concurrency model

Each world is owned by one `scheduler.Runner` (`internal/scheduler`), which runs a single goroutine. Every request becomes a command on that goroutine and runs **between ticks**, so:

- commands and ticks are totally ordered, and no handler touches a `World`;
- every read (status, state, checkpoint) observes one committed state;
- how a world was driven (steps, runs, pauses, reads, in any mix) cannot change which states it passes through. `TestControlCommandsDoNotChangeOutcome` checks this against an uninterrupted run.

While a world is running at full speed, the goroutine checks for a command before every tick, so a command waits at most one tick.

A failed tick leaves the committed state unchanged (as `Step` guarantees), pauses a running world, and is reported in `last_error` until the next successful tick.

## Endpoints

| Method and path | Purpose | Notes |
| --- | --- | --- |
| `GET /v1/worlds` | List worlds | `{"worlds": [status...]}`, sorted by ID |
| `POST /v1/worlds` | Create a world | 201 with status; see below |
| `GET /v1/worlds/{id}` | Status | |
| `DELETE /v1/worlds/{id}` | Stop and remove | 204 |
| `GET /v1/worlds/{id}/state` | Full committed state | status, `next_entity`, creatures, plants and structures in ID-slice order |
| `POST /v1/worlds/{id}/step` | Advance while paused | body `{"ticks": n}`, default 1, at most 100000; returns after the ticks commit |
| `POST /v1/worlds/{id}/start` | Run | body `{"interval_ms": 0, "until_tick": 0}`, both optional; `/resume` is an alias |
| `POST /v1/worlds/{id}/pause` | Pause at a tick boundary | idempotent |
| `GET /v1/worlds/{id}/checkpoint` | Download a checkpoint | the `internal/checkpoint` file format; allowed while running |
| `POST /v1/worlds/{id}/restore` | Replace the world with a checkpoint | body is a checkpoint file; paused only; keeps the path's ID |

A status is:

```json
{"id":"demo","config":{"width":80,"height":80,"region_width":80,"region_height":80,
 "initial_plants":1200,"initial_herbivores":320,"initial_predators":48,"seed":3},
 "tick":100,"hash":"46a7…","running":false,"interval_ms":0,
 "until_tick":1000,"last_error":"…",
 "census":{"plants":1346,"herbivores":3808,"predators":39,
           "plant_energy":40933,"herbivore_energy":116966,"predator_energy":1777}}
```

`config` is the world's `sim.WorldConfig`, so clients can size the grid. `until_tick` and `last_error` are omitted when unset. `hash` is the canonical state hash (`sim.WorldState.Hash`).

### Creating a world

From parameters, every part optional:

```json
{"id": "demo",
 "config": {"width": 80, "height": 80, "initial_plants": 1200, "initial_herbivores": 320,
            "initial_predators": 48, "seed": 3},
 "rules": {"Environment": {"PlantGrowth": 1}},
 "behavior": {"SenseRadius": 3},
 "initial_energy": {"plant": 10, "herbivore": 15, "predator": 60}}
```

Each part is overlaid on `sim.DefaultExperiment`, so omitted fields keep their defaults. `region_width` and `region_height` default to the world's size. `rules` and `behavior` use the Go field names, as in checkpoint files. Width times height is capped at `api.MaxCells`. Without `id` the server picks `w1`, `w2`, ..., skipping taken IDs.

From a checkpoint: `{"id": "copy", "checkpoint": <checkpoint file>}`. Nothing else may be sent with it, because the checkpoint fixes the config, rules and behavior. The checkpoint's own world ID is replaced.

Checkpoints are verified as `checkpoint.Load` does: format version, hash, then `sim.Restore` validation.

## Errors

Errors are `{"error": "..."}`.

| Status | When |
| --- | --- |
| 400 | Malformed or unknown JSON fields, invalid config or behavior, bad step count, `until_tick` not ahead, bad or tampered checkpoint |
| 404 | No such world |
| 409 | Duplicate ID; step, start or restore while running |
| 422 | A tick failed during `step` (for example, invalid `rules`, which are checked when their phase runs). The body also has `status`, showing ticks that committed before the failure |
| 503 | The request was cancelled before its command finished |

## Not yet

- Server-side checkpoint storage. Checkpoints are downloaded and uploaded by the client.
- Streaming updates (WebSockets). The viewer polls `/state` while a world runs, so it samples ticks rather than showing every one, and persistence of worlds across server restarts.
- Authentication. The server listens on localhost by default.
