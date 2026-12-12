# Game track

SimWorld has two tracks. The **engine** is everything [roadmap.md](roadmap.md) describes: atomic ticks, reproducible runs, checkpoints and replay, and a world partitioned across workers that matches a single process. The **game** is an MMO built on that engine. Its purpose is to learn the system design tradeoffs real-time multiplayer forces on you, such as latency against consistency, what each player gets sent, and how much progress a crash may lose.

The direction is set (see [Vision and cap](#vision-and-cap)), but the detailed mechanics are not. The first version is picked to exercise the infrastructure: each player controls one creature in the live ecosystem. Nothing in this track is built yet.

## Vision and cap

The long-range goal is a sandbox where players can do almost anything: survive in the ecosystem, build, settle together and govern. Games like this get there through a few deep systems that combine, not through many separate features, so players invent the activities themselves. The ecosystem already works that way. **The cap is on the number of systems, not on the number of activities.**

The systems form a ladder. Each rung has to be fun in playtests before work on the next one starts.

1. **Survive.** A player is a creature in the ecosystem (G1).
   - Quests are generated from world state, such as a predator boom, a collapsing grassland or a species near extinction. They live in the game layer and cost the engine nothing.
   - Progression could live on the player's account (game layer), on the creature (engine state, so death matters), or in a lineage where offspring inherit traits through the existing reproduction phase. That choice is open.
2. **Shape the land.** Gather, build and plant: walls that block predators, farms that feed herds.
   - Structures are a new entity kind that occupies cells and blocks movement. This is the first substantial engine change, and the point at which entity storage probably becomes generic.
   - Structures outlive sessions, so world persistence starts to matter to players.
3. **Settle together.** Shared ownership of structures and territory.
4. **Govern.** Players set rules for a territory, such as "no hunting in this valley" or "only members may build here".
   - A law is a filter on which intents are accepted in a region. That is the same validation that player inputs already need, so governance can be mostly game-layer data that drives intent validation, not a new simulation system.

**The cap.** Rungs 1-2 are the game being built. Rungs 3-4 are the direction it is headed. Nothing is built for rungs 3-4 until players are building things on rung 2.

### AI-controlled NPCs

- **Now:** the rule-based creatures are the NPCs. Deepening them (needs, memory, simple goals) is cheap and stays deterministic.
- **Not in any early build:** NPCs driven by a language model, even a local one. Model output is not bit-reproducible across GPUs, drivers or batch sizes, so rerunning the model during replay would break the hashes.
- **If they come later:** an LLM NPC is treated as a player that is a program. Its decisions arrive as external inputs and go into the input log, and replay reads the log instead of calling the model, so the design for players already covers it. A model takes seconds per decision and a tick takes 100-500 ms. The model would therefore make slow, high-level decisions (goals, plans, dialogue, a governance vote), and the rule-based generator would make the per-tick actions.

## Boundaries

- **Dependency direction.** Game code imports engine code, never the reverse. No engine package may import anything under `internal/game`.
- **Layout.** Game code lives in `internal/game/...`, with the server in `cmd/simworld-game`. Everything stays in one Go module until something forces a split. Packages stay under `internal/` until a second module needs to import them.
- **The engine's guarantees do not weaken.** The determinism rules in CLAUDE.md and the spec in [tick-semantics.md](tick-semantics.md) apply unchanged. Looser choices made for the game, such as input deadlines, dropped inputs or pacing, live in the game layer, on top of `Step`, never inside it.
- **Engine changes the game needs go through the engine's process:** spec and implementation details updated in the same change, a roadmap entry, and the hash, checkpoint and rollback tests.
- **The engine does not become generic in advance.** The ecosystem is the game world for now. A piece moves out of ecosystem-specific code only when the game needs something the ecosystem cannot express.

## Where the tracks meet: player intents

Players are another source of intents. A player's command becomes a `MoveIntent`, `FeedIntent` or `ReproductionIntent` for their creature and goes through the same resolvers as the AI's. One rule does not carry over as is. "Lowest actor ID wins" is fine for AI creatures, but between players it means the same player wins every tie forever. Contested outcomes that involve players need a fairer deterministic rule: resolve them together where that makes sense (both attacks land), or break the tie with a random draw keyed by tick. That is an open decision for the first player-against-player mechanic. G1 keeps the existing rule for two players who contest the same cell or plant, and accepts that unfairness for now.

This works the same way as milestone 5's distributed intent generation. Workers there are untrusted producers of intents that may be late, duplicated or wrong, and the coordinator checks every result before it uses it. Player clients are the same thing with a human behind them.

What the engine needs to support this:

- **Player-controlled creatures.** A new creature field records which player, if any, controls the creature. The behavior generator skips controlled creatures. Random streams are keyed by actor, so skipping one creature does not shift the draws of any other.
  - This is a state layout change. It needs the `hash.go` encoding plus a domain-tag version bump, `clone`, `validateState` and the checkpoint JSON. The golden hash changes because the layout changes, not the rules, and the commit should say so.
- **External intents per tick.** The caller supplies player intents for tick T as data. Before any phase runs, the engine checks that each intent's actor exists, is alive and is controlled by the submitting player. It then merges the player intents with the generator's intents in actor-ID order. Duplicate intents and failed actions are then rejected by the resolvers, exactly as for AI intents. A rejected input is reported to the caller and does not fail the tick.
- **Joins as inputs.** A join names no creature. The engine assigns the player a free herbivore by a seeded draw, so two players joining at once never contend for one. Leaving releases the creature back to the AI. Joins and releases are inputs applied at a tick boundary, just like intents. Taking over existing herbivores avoids spawning in the first version, so the game never allocates entity IDs. When a player's creature dies, the player joins again.
- **An input log.** Every tick's submitted external inputs (joins, releases, intents) are recorded, rejected ones included. A checkpoint plus the log from its tick onward must replay to the same hash at every tick. Unlike a `WithIntentGenerator` func, these inputs are plain data, so worlds with players can still be checkpointed.

Late input is a game-layer decision. The game server collects inputs for tick T until a deadline, then calls the engine with whatever has arrived. A missing input means "no action". The engine never waits on a player.

## Tradeoffs to explore

| Concern | Engine | Game | What to measure |
| --- | --- | --- | --- |
| Late participant | The tick fails and rolls back | The tick proceeds and the input counts as "no action" | Inputs that miss the deadline, by network delay |
| Correctness | Identical hash to a single process | Responsive first | Desyncs a client sees, prediction errors |
| What is sent | A region plus its halo, every tick | Only what a player can see, as changes since the last update | Bytes per player per tick, full state against deltas |
| Persistence | A checkpoint every K ticks, replay on recovery | How much player progress a crash may lose | Recovery time, checkpoint cost against interval |
| Tick rate | As fast as it computes | A fixed pace, which sets the floor on input latency | End-to-end input latency at 2, 5 and 10 Hz |
| Scale | Regions on stateless workers | Players crossing region boundaries, one world against shards | Players per process, cost of a boundary crossing |

## G1: two players in one world

The first slice. Nothing in it is optimized. It exists to prove that player input fits the determinism model.

G1 comes before milestone 5 step 2. The two are independent: milestone 5 changes where the AI's intents come from, and G1 adds player intents next to whatever generator is in use.

1. **Engine: controlled creatures, external inputs and the input log**, as described above and specified in [tick-semantics.md](tick-semantics.md#external-inputs). The work lands in this order, one commit each:
   1. The movement adjacency rule. Done: the golden hash did not change.
   2. The `Controller` field, a state layout change with no rule changes. Done: hash layout v2, checkpoint format 2, and the generator skips controlled creatures. The golden run's state is unchanged.
   3. Ticks that take inputs, with joins, releases, input checks and the rejection report. Done: `World.StepWith` and `TickReport`. The scheduler and HTTP API do not take inputs yet; that comes with the game server.
   4. The input log and replay. Done: `World.StepRecorded`, `sim.Replay` and the `internal/inputlog` file format.
   - *Exit met:*
     - `TestStateHashGolden` did not move except for the layout version.
     - `TestReplayReproducesSession` replays a scripted session (joins, player moves and feeds, releases, deaths, re-joins and invalid inputs) to the same hash at every tick, from the start and from a checkpoint taken at tick 60.
     - `TestCheckpointPlusLogReplaysRun` does the same through checkpoint and log files on disk.
     - Invalid inputs are covered by `inputs_test.go`.
   - *Exit:* a world with no players produces the same simulation results as before, so only the layout version moves the golden hash. A scripted session (joins, intents, a release, a death and a re-join) replays from checkpoint plus log to the same hash at every tick, including from a checkpoint taken mid-session. Invalid inputs (wrong player, dead creature, two moves in one tick) are rejected and leave the state as if they had not been sent.
2. **Game server** (`internal/game`, `cmd/simworld-game`). Done. One goroutine owns the world and ticks at a fixed pace (`-hz`, 5 by default). It does not use the scheduler: the scheduler has no inputs, and the game server needs nothing else from it. It provides:
   - `POST /game/join`, which issues a session token (no real auth yet). The player has no creature until the next tick, when the server sends a join input; after their creature dies it sends one every tick until a herbivore is free.
   - `POST /game/input` (bearer token) with an optional move, feed and reproduce. The input deadline is the tick itself: what arrives before a tick runs goes into it, a later input into the next one. A newer input of a kind replaces a queued one, so the last move sent before the tick wins.
   - `POST /game/leave`, which releases the creature at the next tick and ends the session.
   - `GET /game/events?token=`: server-sent events. After every tick, a `tick` event with the whole world and a `you` event with the player's creature and the results of their inputs. A new stream starts with the latest tick. A slow reader never holds up the tick: it skips to the newest event.
   - `GET /game/session` (bearer token): the player and creature, or 401 once the session has ended. A reloaded page uses it to tell whether its saved token still works.
   - `GET /game/state`, the latest tick as JSON.
   - Idle expiry: a session with no open event stream and no input for 150 ticks (`Options.IdleTicks`) leaves, releasing its creature. Without it a closed tab would hold a creature, and take a new one after every death, forever.
   - Blocked moves: the engine's `TickReport` covers only the input checks, so a move that passes them and then loses in the movement phase (the cell stayed taken, or a lower ID moved in first) is not in it. The server reports such a move as `blocked` when the creature is not where it asked to go. Feeds and births that fail in their phase are not reported yet; doing that properly means the engine reporting each player's phase outcomes.
   - On disk, in `-dir`: the input log (`inputs.jsonl`, synced every `-sync-every` ticks) and a checkpoint at the start and every `-checkpoint-every` ticks. A failed tick stops the server, since it would fail again every tick.
   - *Exit met:* `internal/game` tests cover join, input, leave, re-join after death, the event stream and a race-checked run with concurrent clients. `TestSessionReplaysFromServerFiles` replays the server's own log from each of its checkpoints to the live world's hash. A live run of `cmd/simworld-game` driven with curl replayed 739 ticks from its files with every hash matching.
3. **Client.** Done: `internal/game/static/index.html`, served at `/` by the game server. It borrows the viewer's sprites; the viewer stays a separate engine tool. WASD or the arrow keys move (two held keys make a diagonal), Space eats the best plant within reach of where the creature will be after its queued move, and R gives birth into a free neighbor. The player's creature is outlined and labelled "you", other players' creatures "P2", "P3" and so on, and rejected or blocked inputs appear in a "What happened" list. The session token is kept in `sessionStorage`, so each tab is its own player and keeps it across reloads. `cmd/simworld -resume <checkpoint> -log <inputs.jsonl>` replays a recorded session and checks every tick's hash.
   - *Exit:* two browser tabs each control a creature and see the other move. A tab that reloads gets its session back. The recorded session replays offline (`cmd/simworld -resume` plus the log) to the same hashes as the live run.
   - *Exit met:* two tabs in the desktop app's browser joined as players 1 and 2, and each saw the other's moves at the same tick. The reloaded tab came back as player 2. `cmd/simworld -resume -log` replayed the 700-tick session from tick 0 and from the tick-500 checkpoint with every hash matching. `TestResumeReplaysInputLog` covers the CLI side, including a tampered log.
   - *What the first playtest showed* (inputs for the next slice, not fixed here):
     - Most moves in a herd are blocked: 5 of 6 tries in one dense spot. Lowest ID wins, so a player loses every contest with an older AI creature. This is the tie-break unfairness from the tradeoffs table, now measured.
     - Players die often. A controlled creature with no input stands still, predators catch it, and the random assignment can hand out an old herbivore or a 5-energy newborn. Over 700 ticks the two players re-joined five times.
     - On the 40x40 default the predators boomed (423 against 165 herbivores at tick 700), which makes the previous point worse.

## Later, roughly in order

- **Interest management.** Send each player only the window around their creature, as deltas against what they already have.
- **Bot clients and load tests.** Many simulated players with injected latency, to put numbers in the tradeoffs table.
- **Persistence of player data** outside world snapshots: accounts, and which creature or progress belongs to whom.
- **Auth and rate limiting** on the game server.
- **Region crossings** once milestone 5 distributes intent generation: a player's creature moving between workers mid-session.
- **Client prediction and reconciliation**, if the tick rate makes input latency noticeable.
- **One world against shards**, and what moving a player between them costs.

## Open decisions

- **Transport.** Decided for G1: standard library only, server-sent events for state and POST for input. One request per input costs more than a WebSocket frame, and SSE is one-way, but neither matters at G1's tick rates. Revisit with numbers from the bot load tests; a WebSocket dependency would still be confined to the game layer.
- **What the game is, in detail.** The direction is set in [Vision and cap](#vision-and-cap). The mechanics within rung 1 (quest shapes, where progression lives, whether combat comes first) are decided after G1 playtests.
