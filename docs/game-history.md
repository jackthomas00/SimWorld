# Game history (G1 to G3)

**This is a record, not the current direction.** It holds the design and measurements of the game as it was built up to December 2026, when it was an MMO meant for learning system design on a deterministic engine. The goal has changed since; see [game.md](game.md). Where the two disagree, game.md wins. How the mechanics work, and the numbers behind their settings, are still accurate here.


SimWorld has two tracks. The **engine** is everything [roadmap.md](roadmap.md) describes: atomic ticks, reproducible runs, checkpoints and replay, and a world partitioned across workers that matches a single process. The **game** is an MMO built on that engine. Its purpose is to learn the system design tradeoffs real-time multiplayer forces on you, such as latency against consistency, what each player gets sent, and how much progress a crash may lose.

The direction is set (see [Vision and cap](#vision-and-cap)), but the detailed mechanics are not. The first version is picked to exercise the infrastructure: each player controls one creature in the live ecosystem. G1 is built; see [G1](#g1-two-players-in-one-world). In G1 that creature was a herbivore. Now it is a person (see [People](#people)), who will soon gather and build; see [Next slice](#next-slice-a-person-who-builds).

## Vision and cap

The long-range goal is a sandbox where players can do almost anything: survive in the ecosystem, build, settle together and govern. Games like this get there through a few deep systems that combine, not through many separate features, so players invent the activities themselves. The ecosystem already works that way. **The cap is on the number of systems, not on the number of activities.**

**The player is a person**, not an animal. People eat plants, hunt, carry things and build. The ecosystem is the world they live in: herds are food or livestock, predators are a reason to build walls, and grass makes location matter. Depth comes from systems that combine with the ecosystem, not from adding more species.

The systems form a ladder. Rungs 1 and 2 are tested together, because moving, eating and avoiding predators is not enough of a game alone. After that, each rung has to be fun in playtests before work on the next one starts.

1. **Survive.** A person finds food, hunts and avoids predators. G1 built the foundation, with the player as a herbivore.
   - Progression could live on the player's account (game layer), on the creature (engine state, so death matters), or in a lineage where offspring inherit traits. That choice is open.
2. **Shape the land.** Gather, build and plant: walls that block predators, farms that feed herds.
   - Structures are a new entity kind that occupies cells and blocks movement. This is the first substantial engine change, and the point at which entity storage probably becomes generic.
   - Structures outlive sessions, so world persistence starts to matter to players.
3. **Settle together.** Shared ownership of structures and territory.
4. **Govern.** Players set rules for a territory, such as "no hunting in this valley" or "only members may build here".
   - A law is a filter on which intents are accepted in a region. That is the same validation that player inputs already need, so governance can be mostly game-layer data that drives intent validation, not a new simulation system.

**The cap.** Rungs 1-2 are the game being built. Rungs 3-4 are the direction it is headed. Nothing is built for rungs 3-4 until players are building things on rung 2.

### Next slice: a person who builds

In progress; the plan and its status are in [g2-plan.md](g2-plan.md). The smallest version worth playing is to gather one material, build one kind of wall from it, and have the wall block movement. Shelters, pens and traps should all be possible from that without designing any of them separately.

It needs these engine changes, each through the engine's process (see [Boundaries](#boundaries)):

- **A person kind.** Done; see [People](#people).
- **A material and an inventory.** Done: wood, from trees ([spec](tick-semantics.md#work)).
- **Walls.** Done: they fill a cell and block every creature. Players gather and build from the client; see [Building](#building).

### Quests

Quests wait until building works. Teaching quests written now would teach systems that are about to change, and world quests need players to have several ways to respond. Quests are optional: they suggest what to do, and the sandbox has to be a full game without them. They live in the game layer. There are two kinds:

- **Teaching quests** are written by hand and introduce the systems, such as "eat before your energy runs out" or "build a wall that closes a gap".
- **World quests** are generated from what is happening in the simulation. If predators multiply and the herds shrink, the server might ask players to help the herd in the north meadow recover. Players could wall it off, hunt the predators or plant food. The result stays in the world and can lead to the next quest. Population floors mean no kind goes extinct for good, so these quests are about recovery, not last chances.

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

Players are another source of intents. A player's command becomes a `MoveIntent` or `FeedIntent` for their creature and goes through the same resolvers as the AI's. Gathering and building, which only players do, have a phase of their own. One rule does not carry over as is. "Lowest actor ID wins" is fine for AI creatures, but between players it means the same player wins every tie forever. Contested outcomes that involve players need a fairer deterministic rule: resolve them together where that makes sense (both attacks land), or break the tie with a random draw keyed by tick. Gathering and building use the second: a [draw each tick](tick-semantics.md#work) decides who goes first. Fighting between players is still open. Moving and eating keep the existing rule, also between two players, and accept that unfairness for now.

This works the same way as milestone 5's distributed intent generation. Workers there are untrusted producers of intents that may be late, duplicated or wrong, and the coordinator checks every result before it uses it. Player clients are the same thing with a human behind them.

What the engine needs to support this:

- **Player-controlled creatures.** A new creature field records which player, if any, controls the creature. The behavior generator skips controlled creatures. Random streams are keyed by actor, so skipping one creature does not shift the draws of any other.
  - This is a state layout change. It needs the `hash.go` encoding plus a domain-tag version bump, `clone`, `validateState` and the checkpoint JSON. The golden hash changes because the layout changes, not the rules, and the commit should say so.
- **External intents per tick.** The caller supplies player intents for tick T as data. Before any phase runs, the engine checks that each intent's actor exists, is alive and is controlled by the submitting player. It then merges the player intents with the generator's intents in actor-ID order. Duplicate intents and failed actions are then rejected by the resolvers, exactly as for AI intents. A rejected input is reported to the caller and does not fail the tick.
- **Joins as inputs.** A join names no creature. The engine assigns the player a free herbivore by a seeded draw, so two players joining at once never contend for one. Leaving releases the creature back to the AI. Joins and releases are inputs applied at a tick boundary, just like intents. Taking over existing herbivores avoids spawning in the first version, so the game never allocates entity IDs. When a player's creature dies, the player joins again. (This describes G1. Since G2 a join [places a new person](#people) and leaving removes it.)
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
   - `POST /game/input` (bearer token) with an optional move, feed and reproduce. The input deadline is the tick itself: what arrives before a tick runs goes into it, a later input into the next one. A newer input of a kind replaces a queued one, so the last move sent before the tick wins. The browser client sends held keys instead; see [Responsiveness](#responsiveness).
   - `POST /game/leave`, which releases the creature at the next tick and ends the session.
   - `GET /game/events?token=`: server-sent events. After every tick, a `tick` event (in G1 the whole world; since [interest management](#interest-management), the player's window) and a `you` event with the player's creature and the results of their inputs. A new stream starts with the latest tick. A slow reader never holds up the tick: it skips to the newest event.
   - `GET /game/session` (bearer token): the player and creature, or 401 once the session has ended. A reloaded page uses it to tell whether its saved token still works.
   - `GET /game/state`, the latest tick as JSON.
   - `GET /game/rules`, what clients need of the world's rules: bite size, birth cost and crowd limit, upkeep and step cost, and the energy levels used for drawing. Added with [Pace](#pace); the client and the bots keep no copies of these.
   - Idle expiry: a session with no open event stream and no input for 150 ticks (`Options.IdleTicks`) leaves, releasing its creature. Without it a closed tab would hold a creature, and take a new one after every death, forever.
   - Action results: each input gets one result, taken from the engine's `TickReport`: it happened, or the reason it did not, whether that came from the input checks or from the phase (a cell that stayed taken, a plant someone else ate, a crowded birth). G1 first guessed at blocked moves from the creature's position and did not report failed feeds and births; step 1 of [G2](g2-plan.md#steps) replaced that.
   - On disk, in `-dir`: the input log (`inputs.jsonl`, synced every `-sync-every` ticks) and a checkpoint at the start and every `-checkpoint-every` ticks. A failed tick stops the server, since it would fail again every tick.
   - *Exit met:* `internal/game` tests cover join, input, leave, re-join after death, the event stream and a race-checked run with concurrent clients. `TestSessionReplaysFromServerFiles` replays the server's own log from each of its checkpoints to the live world's hash. A live run of `cmd/simworld-game` driven with curl replayed 739 ticks from its files with every hash matching.
3. **Client.** Done: `internal/game/static/index.html`, served at `/` by the game server. It borrows the viewer's sprites; the viewer stays a separate engine tool. WASD or the arrow keys move (two held keys make a diagonal), Space eats the best plant within reach of where the creature will be after its queued move, and R gives birth into a free neighbor. The player's creature is outlined and labelled "you", other players' creatures "P2", "P3" and so on, and rejected or blocked inputs appear in a "What happened" list. The session token is kept in `sessionStorage`, so each tab is its own player and keeps it across reloads. `cmd/simworld -resume <checkpoint> -log <inputs.jsonl>` replays a recorded session and checks every tick's hash.
   - *Exit:* two browser tabs each control a creature and see the other move. A tab that reloads gets its session back. The recorded session replays offline (`cmd/simworld -resume` plus the log) to the same hashes as the live run.
   - *Exit met:* two tabs in the desktop app's browser joined as players 1 and 2, and each saw the other's moves at the same tick. The reloaded tab came back as player 2. `cmd/simworld -resume -log` replayed the 700-tick session from tick 0 and from the tick-500 checkpoint with every hash matching. `TestResumeReplaysInputLog` covers the CLI side, including a tampered log.
   - *What the first playtest showed* (inputs for the next slice, not fixed here):
     - Most moves in a herd are blocked: 5 of 6 tries in one dense spot. Lowest ID wins, so a player loses every contest with an older AI creature. This is the tie-break unfairness from the tradeoffs table, now measured.
     - Players die often. A controlled creature with no input stands still, predators catch it, and the random assignment can hand out an old herbivore or a 5-energy newborn. Over 700 ticks the two players re-joined five times.
     - On the 40x40 default the predators boomed (423 against 165 herbivores at tick 700), which makes the previous point worse.

## Load tests

`cmd/simworld-bots` runs simulated players (`internal/game/bots`) against the game server, either a running one (`-url`) or a fresh in-process server per run. Each bot joins, reads the event stream and keeps one input in flight: after a tick it eats if hungry and a plant is in reach, otherwise steps to a random free neighbor, and waits for that input's outcome before deciding again. `-latency` and `-jitter` add delay in each direction. Latency is measured end to end, from the bot deciding to it seeing the outcome. The server reports its side at `GET /game/stats`: time per tick spent stepping, persisting and pushing, late ticks, and events dropped for slow readers.

```bash
go run ./cmd/simworld-bots -hz 2,5,10 -bots 10,100,300,1000 -ticks 100
go run ./cmd/simworld-bots -hz 5,10 -bots 100 -ticks 150 -latency 40ms -jitter 80ms
```

### First results (2026-12-12)

The setup: the default 40x40 world (seed 3), each run covering ticks 0 to 100, with the server and the bots in one process on a 16-thread Threadripper 3960X over loopback. "Missed a tick" counts inputs whose outcome came two or more ticks after the decision.

| Tick rate | Bots | Latency (one way) | KB/bot/tick | MB/s out | p50 | p99 | Missed a tick | Step µs | Push µs | Late ticks |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 2 Hz | 10 | 0 | 56.9 | 1.1 | 496 ms | 499 ms | 0% | 1630 | 520 | 0 |
| 2 Hz | 1000 | 0 | 51.0 | 101.9 | 498 ms | 538 ms | 0% | 1249 | 1786 | 0 |
| 5 Hz | 10 | 0 | 55.6 | 2.8 | 197 ms | 199 ms | 0% | 1401 | 401 | 0 |
| 5 Hz | 300 | 0 | 51.1 | 76.7 | 198 ms | 214 ms | 0% | 1013 | 872 | 0 |
| 5 Hz | 1000 | 0 | 51.0 | 254.8 | 198 ms | 238 ms | 0% | 1235 | 2053 | 0 |
| 10 Hz | 10 | 0 | 56.4 | 5.6 | 97 ms | 99 ms | 0% | 1415 | 458 | 0 |
| 10 Hz | 300 | 0 | 51.0 | 153.0 | 97 ms | 114 ms | 0% | 1044 | 773 | 0 |
| 10 Hz | 1000 | 0 | 51.0 | 510.0 | 97 ms | 142 ms | 0% | 1218 | 2071 | 0 |
| 5 Hz | 100 | 40–120 ms | 54.8 | 27.4 | 203 ms | 414 ms | 26% | 983 | 488 | 0 |
| 10 Hz | 100 | 40–120 ms | 55.3 | 55.2 | 202 ms | 313 ms | 99.8% | 973 | 525 | 0 |

What this says:

- **Bandwidth is the limit, not the server.** At 1000 bots and 10 Hz the server spends about 3.5 ms of each 100 ms tick, with no late ticks and no dropped events. But each player receives the whole world, about 51 KB a tick: about 4 Mbit/s per player at 10 Hz, and 510 MB/s for 1000 players. Loopback carries that; a real uplink does not. That is the case for interest management, the next item below.
- **A player who reacts to what they see waits a full tick, not half of one.** A bot decides right after a tick arrives, so its input waits nearly the whole interval for the next tick: the median is the tick interval at every load. Tick rate sets the floor on latency directly.
- **Under real latency, a faster tick rate stops helping.** With 40–120 ms each way, a decision plus its input takes more than 100 ms to reach the server, so at 10 Hz almost every input misses the next tick and the median is the same 200 ms as at 5 Hz. Past the point where a tick is shorter than the round trip, more ticks only cost bandwidth.
- **Copying cost was the first hot spot.** The server first copied the shared tick event once per subscriber while holding its lock. Push time at 300 bots and 10 Hz was 5.1 ms; sending the shared event uncopied made it 0.8 ms.
- Caveats: the bots and the server share one machine, so p99 at 1000 bots partly measures the bots' own JSON decoding. Bots only step to cells they see as free, so the blocked-move rate here is not the playtest's.

## Interest management

Each player is sent only the window around their creature, 15x15 by default (`Options.ViewRadius`), and after a stream's first event only what changed in it. The code and the wire format are in [internal/game/view.go](../internal/game/view.go).

- **One shared view per tick, one window per stream.** Once per tick the server builds an immutable view of the committed state: every entity's JSON encoded once, and an index from cell to entities (several plants may share a cell). Each stream's goroutine cuts its window from that view and encodes it outside the tick, so the work runs in parallel and a slow reader costs nothing but its own events.
- **Changes need no sequence numbers.** A stream diffs against what it actually sent, not against the previous tick. An SSE stream is ordered and either delivers or disconnects, so a stream that skipped ticks (the server replaces an unread event with a newer one) still diffs correctly, and a reconnect is a new stream that starts with a full window. A change event lists entities that entered the window or changed, and the IDs that left, died or were eaten.
- **Level of detail, because almost everything changes every tick.** Plants grow every tick and predators burn energy every tick, so with exact energy everywhere a change event was 98% the size of a full window. Now a player gets exact energy only for their own creature and plants within 2 cells of it (what they can eat now or after one move). Every other plant is sent as a growth stage (the three sprite sizes) and every other creature with a `weak` flag (low energy). The thresholds scale with the world's rules. In a small, busy test window change events are then 64% of full windows; in the default window under bot load, 14%.
- `TestChangeEventsRebuildTheWindow` applies change events as a client would, over 150 ticks of a walking, dying and re-joining player with skipped ticks, and checks after every event that the client holds exactly the window, at the right level of detail, worked out from the state.

Results at 10 Hz on the same setup as the load tests above (each run ticks 0 to 100, server and bots in one process):

| View | Bots | KB/bot/tick | MB/s out | p99 | Encode µs/event | Push µs | Dropped events | Late ticks |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Whole world, full, exact (before) | 1000 | 51.0 | 510.0 | 142 ms | (one shared frame) | 2071 | 0 | 0 |
| Whole world, full | 100 | 47.7 | 47.7 | 117 ms | 2828 | 153 | 0 | 0 |
| Whole world, full | 1000 | 45.9 | 341.5 | 1009 ms | 33562 | 6977 | 14832 | 14 |
| Whole world, changes | 1000 | 4.9 | 49.0 | 141 ms | 334 | 1415 | 91 | 0 |
| 15x15, full | 1000 | 6.9 | 68.4 | 124 ms | 666 | 1868 | 63 | 0 |
| 15x15, changes | 100 | 1.5 | 1.5 | 103 ms | 59 | 167 | 0 | 0 |
| 15x15, changes | 1000 | 0.96 | 9.6 | 112 ms | 50 | 1573 | 0 | 0 |

What this says:

- **Window plus changes is 53 times smaller** than the G1 baseline: about 1 KB per player per tick, roughly 77 kbit/s at 10 Hz, against 4 Mbit/s before. That fits a real connection.
- **Per-player views move the cost from bandwidth to server CPU.** Before, one frame was encoded per tick and copied to everyone. Now every stream encodes its own, so encoding grows with players: about 50 µs per player per tick for windows of changes, which at 1000 players and 10 Hz is about half a core. Encoding the whole world per player is the worst of both: at 1000 bots the server fell behind (14 late ticks, 14832 dropped events, p99 of a second).
- **Windows and changes each pay off, and they multiply.** Changes alone cut the whole world 9 times, the window alone 7 times, and both together 50 times.
- Caveats as before: encode times are wall-clock time on a machine shared with 1000 bots, so they include waiting for a CPU. What changes save depends on the ecosystem: here, how many entities change every tick, which is why level of detail mattered more than the diffing itself.

## Client motion

The first playtest showed you could hardly tell you were moving. The camera was locked on your creature, every creature jumped a whole cell when a tick arrived, and the ground was nearly flat, so almost nothing on screen moved. The client (`internal/game/static/index.html`) now draws every frame, and none of this touches the server or the engine:

- **Interpolation.** Each creature slides from where it is drawn to its new cell over one tick interval, measured from the arrival times of tick events, so at 5 Hz a held key reads as walking. A tick that arrives mid-slide carries on from the drawn position, and a jump of more than two cells (a reconnect, skipped ticks) snaps. Moving creatures hop slightly over a ground shadow, and lower rows are drawn in front.
- **A camera that follows.** The camera eases after your creature with a 110 ms time constant and snaps on a respawn. The canvas shows two cells fewer than the server's window, which covers the camera's lag (at most about 0.7 cells, measured), and the edges fade so creatures entering and leaving the window do not pop.
- **Ground with landmarks.** The ground is a pure function of the cell: broad patches of sand, dry soil and moss from value noise, with stones, pebbles, tufts and cracks scattered by hash. It is the same for every player and drawable outside the window.
- Removed creatures and plants fade out where they were drawn. A player is marked by a ring on the ground instead of a square outline.

Drawing a frame takes about 2 ms with 130 creatures in view. The same session showed the next problem plainly: in the default 40x40 world a player is often boxed in on all eight sides, and by tick 200 one corner was solid herbivores. A sparser game world comes next.

## A sparser world

The game was crowded because nothing in the rules stopped populations growing until the map was full: a herbivore gives birth whenever it has the energy and a free neighbor, and plants grew everywhere.

**The principle: floors and ceilings, not balance.** Players will disturb any balance tuned without them, and the quests in [Vision and cap](#vision-and-cap) come from the ecosystem's swings. So the world is not tuned to an equilibrium. It gets mechanisms that bound it: floors so no kind is ever gone for good, ceilings so none fills the map, and free swings in between. These are tested as guarantees, not tuned as curves.

Four engine rules, all off by default so the engine's `DefaultRules`, its golden hash and its parked tuning are unchanged, provide them (spec in [tick-semantics.md](tick-semantics.md#reproduction-and-ids) and the environment's implementation details):

- **A fertility map** (`EnvironmentRules.Fertility`), a ceiling on plants. A fixed map, derived from the seed, of patches about `Scale` cells wide. Seedlings and sprouts go only on cells whose fertility reaches `Threshold`, and so do initial plants, so plants form meadows with barren land between. The map is not state: it is not hashed or saved.
- **Crowd limits on births** (`BirthRules.CrowdLimit`), a ceiling on creatures. A parent with at least that many living neighbors cannot give birth.
- **Immigration** (`Rules.Immigration`), a floor. While fewer than `Floor` creatures of a kind are alive, up to `PerTick` arrive each tick on random free cells. It is the ecological version of an MMO's respawn, and does for animals what sprouting does for plants.
- **Herbivore spacing** (`BehaviorRules.HerbivoreSpacing`). An AI herbivore with at least that many neighbors steps to its least crowded free neighbor, and eats what it can reach there, instead of grazing in place. It opens up the inside of a herd, which the ceilings do not.

The game's settings live in `internal/game/world.go` (`WorldSettings`, `DefaultWorldSettings`): a 64x64 world, fertility scale 10 and threshold 500 (about half the cells fertile), herbivore spacing of 3, crowd limits of 1 for herbivores (they breed only when alone) and 3 for predators (spacing is now 1; see [Loose herds](#loose-herds)), and floors of 10 herbivores and 2 predators per 1000 cells (40 and 8 on 64x64; predators are now 5, see [A slower life](#a-slower-life)), with at most 4 herbivores and 1 predator arriving per tick. The client checks the crowd limit before sending a birth, so the player hears at once rather than a tick later.

Measured on 64x64 worlds, seeds 1-6 (`SWEEP=1 go test ./internal/game -run TestSweep -v` prints averages):

| Settings | Cells occupied | Herbivores boxed in | Free neighbors (of 8) | Both kinds alive |
| --- | --- | --- | --- | --- |
| Engine defaults (before) | 19-47% | 26-57% | 1.1-1.3 | 4/6 seeds at tick 1500 |
| Fertility and herbivore crowd limit | 8% | 0.5-1.4% | 3.9-4.7 | 2/6 seeds at tick 1500 |
| Plus floors, no predator limit | at most 13-18% | at most 2-11% | | 6/6, every tick to 3000 |
| Plus a predator limit of 3 | at most 12-17% | at most 3-6% | | 6/6, every tick to 3000 |

The last two rows are the worst value of each seed, sampled every 100 ticks over 3000. With floors on, predators never fell below 5 and herbivores below 27, and a kind below its floor was back above it within 17 ticks. Before floors, a predator crowd limit made predators die out more often; with floors it only trims their booms (peaks of 356-606 against 429-737). Populations still swing widely, which is what quests need.

### Spreading herds out

The table hides what a player feels: the map was open, but herds were not. Every herbivore headed for the same plants and stood still to eat, so 43% of the cells next to a herbivore were taken. That is roughly how often a step in a random direction from inside the population is blocked. Averages over 3000 ticks, sampled every 100:

| Settings | Seeds | Neighboring cells taken | Herbivores with 5+ neighbors | Boxed in (worst) | Herbivores | Longest below floor |
| --- | --- | --- | --- | --- | --- | --- |
| No spacing, birth limit 3 (before) | 1-6 | 43% | 24% | 5.6% | 206 | 17 ticks |
| Spacing 3, birth limit 3 | 1-6 | 35% | 21% | 26.4% | 346 | 6 ticks |
| No spacing, birth limit 1 | 1-6 | 24% | 5% | 2.8% | 135 | 7 ticks |
| Spacing 3, birth limit 1 | 1-6 | 20% | 1.3% | 2.2% | 185 | 14 ticks |
| Same, on seeds not used to choose it | 7-12 | 19% | 1.0% | 0.8% | 162 | 72 ticks |
| Same, 4 herbivore arrivals per tick (before [Pace](#pace)) | 1-12 | 19% | 1.1% | 2.2% | 172 | 16 ticks |

The last column counts either kind, except in the last row, which counts herbivores only.

- **Spacing needs a tighter birth limit.** Spread-out herbivores no longer hit a limit of 3, so spacing alone let the population grow by about 70% and made the worst moments worse.
- **The birth limit does most of the work.** On its own it takes 43% down to 24%. Spacing adds the rest, clears the dense knots (5% to 1% with five or more neighbors), and does it with more herbivores in the world.
- **Arrivals have to outpace predators.** After a predator boom, herbivores arriving one per tick were eaten as they came, and one world stayed below its floor for 72 ticks.

Three tests pin this: `TestDefaultWorldIsDeterministicInEveryMode` (sequential, parallel and distributed runs of this world match hash for hash after a checkpoint file), `TestDefaultWorldIsSparse` (at most 5% boxed in, 15% occupied and 28% of neighboring cells taken, trees included, over 600 ticks) and `TestDefaultWorldKeepsBothKinds` (neither kind ever absent, never below its floor for more than 50 ticks, over 1500 ticks).

Still open: a player loses every contest for a cell to a creature with a lower ID (see [Where the tracks meet](#where-the-tracks-meet-player-intents)), which now matters less because contests are rarer.

### Pace

The rules were tuned for populations, not for someone playing one animal. At 5 ticks a second, sitting still was free, 40 energy bought 8 seconds of walking, and every herbivore died of old age within 80 seconds, players included. The test for a setting is now how long it lasts in player time.

- **Finer energy.** Energy is whole numbers and a step already cost the minimum of 1, so the game multiplies the engine's energy amounts by 10 (`EnergyScale`; 75 since [A slower life](#a-slower-life)) instead of adding fractions.
- **Being alive costs energy, walking a little more.** A herbivore pays 1 a tick, plus 1 for each step. A well-fed one (400) lasts 80 seconds sitting still or 40 walking, about 200 cells. Predators kept paying 10 a tick, as before in the new units (now 8), but their steps dropped from 10 to 1.
- **Players do not die of old age.** What kills a player should be something they could have avoided. (People do not age at all, so the rule this first needed, `AgingRules.SpareControlled`, is gone.)
- **Births cost 300, not 100.** Cheaper walking feeds AI herbivores better, and at the old price their booms were bigger and denser.

Averages over 3000 ticks on 64x64 worlds, sampled every 100. The settings were chosen on seeds 1-12 and checked on 13-24:

| Settings | Seeds | Neighboring cells taken | Boxed in (worst) | Herbivores (average, peak) | Predators (average, peak) | Longest below herbivore floor | Herbivores moving |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Before | 1-12 | 19% | 2.2% | 172, 498 | 65, 576 | 16 ticks | 21% |
| New costs, births at 100 | 1-12 | 20% | 12.5% | 164, 1035 | 106, 946 | 46 ticks | 34% |
| New costs, births at 300 | 1-12 | 18% | 2.6% | 139, 533 | 81, 660 | 28 ticks | 32% |
| Before | 13-24 | 19% | 2.1% | 169, 613 | 60, 652 | 3 ticks | 21% |
| New costs, births at 300 | 13-24 | 17% | 2.1% | 130, 560 | 71, 715 | 50 ticks | 32% |

- **The cost is longer lows.** Herbivores are fewer and stay under their floor for longer, up to 50 ticks (10 seconds). They never fell below 15. Faster arrivals (6 or 8 a tick) did not shorten this.
- **Energy had no ceiling** (fixed in [Loose herds](#loose-herds)). AI herbivores averaged about 1400, far above the 400 at which they would breed, because the crowd limit stopped them breeding while they kept eating. A player could hoard the same way.

`TestPlayerPace` pins the two lifetimes and the old-age exemption.

### Loose herds

Herds should stay together and still leave gaps to walk through. Two new engine rules, both off by default, and four settings do that:

- **Full** (`BehaviorRules.HerbivoreSatedAt`, 400 in the game). A herbivore stops eating there, and a player's feeding is refused. It ends hoarding.
- **Shared alarm** (`BehaviorRules.HerbivoreAlarmRadius`, 2 in the game). A herbivore also flees when one near it has a predator in sight. A herd that bolts is a warning a player can see.
- **Spacing of 1, not 3.** Herbivores step apart as soon as they touch, and still eat what they can reach.
- **Plants grow 2 a tick, not 10.** One plant used to feed about five herbivores forever, so only predators limited them. With alarm making prey harder to catch, herbivores filled over a quarter of the map at times. Slower grass bounds them by food.
- **Predators breed at 500 for 400, not at 800 for 500, and pay 8 a tick.** They stop hunting at 300, so with prey worth about 400 they could no longer reach 800 and never bred.

Averages over 3000 ticks on 64x64 worlds, sampled every 100. Touching means at least one creature in a neighboring cell, company at least two herbivores within 3 cells. Settings were chosen on seeds 1-12 and checked on 13-24:

| Settings | Seeds | Company | Touching | Neighboring cells taken | Boxed in (worst) | Herbivores (average, peak) | Predators (average, peak) | Longest below a floor |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Before | 1-12 | 84% | 86% | 18% | 2.6% | 139, 533 | 81, 660 | 28 ticks |
| Now | 1-12 | 87% | 55% | 13% | 3.7% | 282, 749 | 23, 194 | 4 ticks |
| Before | 13-24 | 83% | 84% | 17% | 2.1% | 130, 560 | 71, 715 | 50 ticks |
| Now | 13-24 | 87% | 55% | 14% | 8.0% | 277, 740 | 26, 262 | 5 ticks |

- **No rule pulls herbivores together.** One was built, stepping toward the middle of the herd while grazing, and removed: it did not raise company or clumping. Meadows already gather them.
- **There are twice as many herbivores and a third as many predators.** Predator booms are much smaller, so the world is calmer and less dangerous. Alarm is part of that: without it there are about 40 predators instead of 23.
- **The worst moments are a little tighter.** One sample on the checking seeds had 8% of herbivores boxed in. The average is 0.2%.

### Trees

Trees are the first structures: they fill their cell and block everything (rules in [tick-semantics.md](tick-semantics.md#structures-and-wood)). There are 30 per 1000 cells, all on the barren ground between meadows, and each holds 10 wood for the building step to come. One that is used up is replaced somewhere else, at most one per tick.

Averages over 3000 ticks on 64x64 worlds, sampled every 100. Neighboring cells taken now counts trees as well as creatures:

| Trees per 1000 cells | Seeds | Neighboring cells taken | Boxed in (average, worst) | Herbivores | Predators | Longest below a floor |
| --- | --- | --- | --- | --- | --- | --- |
| 0 | 1-12 | 13.1% | 0.14%, 3.7% | 282 | 23 | 4 ticks |
| 15 | 1-12 | 15.0% | 0.25%, 6.9% | 301 | 25 | 5 ticks |
| **30** | 1-12 | 15.5% | 0.19%, 8.0% | 288 | 25 | 6 ticks |
| 60 | 1-12 | 18.9% | 0.24%, 7.2% | 299 | 36 | 7 ticks |
| 0 | 13-24 | 13.8% | 0.21%, 8.0% | 277 | 26 | 5 ticks |
| **30** | 13-24 | 15.4% | 0.27%, 11.9% | 267 | 29 | 6 ticks |

Trees hardly change the ecosystem. The cost is tighter worst moments: one sample on the checking seeds had 12% of herbivores boxed in, against 8% without trees.

### People

Players are people now, not borrowed herbivores (`Rules.People`, rules in [tick-semantics.md](tick-semantics.md#external-inputs)). You appear on a free cell with no predator within 6 cells, start with 300 energy and are full at 400. You eat plants, 30 at a bite (10 since [Hearts and meals](#hearts-and-meals)), and herbivores, whole. Predators hunt you, herbivores run when you come within 2 cells, and you cannot fight back. When you die you start over somewhere else at the next tick. When you leave, your person is gone. Nobody gives birth any more.

Scripted players on 64x64 worlds, seeds 1-12, 2000 ticks, four players at a time. All but the careless one run from predators within 4 cells. Runs vary a good deal, so read these as rough:

| Player | Lives for | Killed by a predator | Herbivores eaten per 1000 ticks |
| --- | --- | --- | --- |
| Stands still | 137 ticks | 88% | 0 |
| Eats plants, ignores predators | 104 ticks | 97% | 0 |
| Eats plants, runs | 500-800 ticks | 77-89% | 0 |
| Hunts, runs | about 1000 ticks | 96% | 8 |

- **Predators are the danger, not hunger.** Someone who watches for them lives 2 to 3 minutes at 5 ticks a second, and someone who does not about 20 seconds. That is what a shelter is for.
- **Hunting in the open works, which was not the plan.** Herbivores run as fast as people, but get caught at the world's edge, against each other, or between a person and a predator, and one that is already next to you cannot get away. A kill takes about 18 ticks of chasing (5 if herbivores ignore people, 27 if they run at 3 cells), and one meal fills you. So there is no need to build a pen yet. (Kills are quicker since [Simpler controls](#simpler-controls).) The numbers stay until the [playtest](g2-plan.md#what-the-playtest-should-answer).
- **People feed predators.** Each new person brings 300 energy into the world. Predators went from 24 to about 30-37 with 4 players, and to 51 with 20. At 60 players herbivores also fell from 277 to 209.

### Responsiveness

Playing felt laggy, moves got lost, and it took a lot of key presses. The server was on time. The client was the problem: it sent one move per `keydown`, and so relied on the keyboard's auto-repeat, which starts after half a second and follows only the last key pressed. Measured in the browser with key events timed like a Linux desktop, at 5 ticks a second:

| | Before | Now |
| --- | --- | --- |
| Cells walked in 1 s of holding a key (5 is the most) | 3-4 | 5 |
| Cells walked in 0.8 s after brushing a second key while still holding the first | 0-1 | 4 |
| Key press to visible movement | 159 ms (median) | 35 ms |
| Requests per second while walking | 17 | 2 (press and release) |
| Bites from holding Space | 1 | 1 per tick |

- **The client sends what is held, not steps** (`hold` in `POST /game/input`, `internal/game/hold.go`). Each tick the server turns it into an ordinary move and feed from where the person then stands. The input log records those, so replay is unchanged. A tap between two ticks still counts as exactly one step. Requests are numbered, because a press that arrives after its release would leave you walking.
- **You walk around animals and trees.** A straight step into one becomes a diagonal past it. Walls still stop you.
- **The first step is predicted.** From a standstill the client starts the slide at once, timed so that it runs into the next step without a pause. If the step fails, the next tick slides you back. Later steps are not predicted: you would overshoot whenever you let go. Turning while walking therefore still waits for the next tick, 100 ms on average.
- With 120 ms added each way, walking stayed smooth and never slid backwards.

### Hearts and meals

Dying and eating both happened inside one tick. A predator two cells away could step up and eat you 200 ms later, and a meal from 300 energy to full took 4 bites with nothing to see but the bar. The rule now: **nothing that matters to a player finishes in one tick.** Actions are small steps repeated over ticks, and progress lives in the world (your hearts, the plant's energy) and not in timers.

- **People have health and energy; animals only have energy.** Health is injury, energy is hunger. They meet in healing: a heart comes back every 10 seconds, but only at 200 energy or more.
- **A bite takes one of three hearts and feeds the predator nothing.** A predator bites every 4th tick, so a lone one needs 1.6 seconds from its first bite to the kill, and it eats only then. Herbivores still die in one bite, also yours: the chase is the effort.
- **Grazing takes standing still**, at 10 energy a bite instead of 30: from half full to full in about 4 seconds. The server enforces it for named inputs too. A herbivore can still be caught on the run.
- **The client shows it.** A hungry predator that can see you has a "!", the view flashes and shakes at a bite, hurt people have hearts under them, corners mark what Space would do, and the plant shrinks while a number counts the meal. The server sends who bit you, what a meal brought, and why you died.
- **You wait 2 seconds for a new person** (`Options.RespawnTicks`), and read what killed you meanwhile.

Scripted players, seeds 1-12, 2000 ticks, four at a time (`TestSurvival`, with `SURVIVAL=1`). They are not the players of the table under [People](#people), so compare only within this one. All but the first two act 2 ticks late, as a person does:

| Player | Lives for, one bite kills | Lives for, hearts | Killed by a predator, hearts |
| --- | --- | --- | --- |
| Stands still | 137 ticks | 158 ticks | 82% |
| Eats, ignores predators | 136 | 155 | 97% |
| Eats, runs once one is next to them | 115 | 209 | 95% |
| Eats, runs at 4 cells | 246 | 463 | 94% |
| Hunts, runs at 4 cells | 196 | 386 | 99% |

Reacting about doubles a life, and not reacting still ends it. There are 23-28 predators either way, except that one case had 36 before.

Left for later: a **carcass** that takes time to eat, so a kill can be shared or stolen and a feeding predator is a chance to get away (a herbivore is still eaten in one tick); a predator that visibly **winds up** before it bites; and fighting back.

### Building

You gather and build with the mouse. Press on a tree or wall next to you and hold to take its wood, 1 a tick; press on an empty cell to build a wall for 2. The panel shows the wood you carry, a ghost shows where a wall would go, and trees shrink as they are used up.

- **A press is a gather or a build from the moment it starts.** It goes to the server as the pressed cell plus which of the two it is (`press` in `hold`). If the server chose by what is in the cell, holding on a tree would put a wall where it stood, and holding on a new wall would take it down again.
- **Presses queue, one action a tick.** At first the server kept only the last press between two ticks, so clicking quickly around yourself lost walls. Now up to 8 wait their turn, and those with nothing left to do are skipped without costing a tick.
- **Work reaches from where your step lands** and needs no standing still, so you can drop a wall behind you while running.
- **Bots build too:** they fill up at trees, put up a wall about once in 8 decisions, and take one down when boxed in.

At 1000 bots, 10 Hz, 64x64 and 100 ticks, all measured on one day:

| Version | KB/bot/tick | Moves made | Deaths |
| --- | --- | --- | --- |
| People, before hearts | 2.0 | 38,000 | 600-1250 |
| Hearts | 2.8 | 54,000 | 1-6 |
| Hearts and building | 2.8 | 52,000 | 3-4 |
| Health sent only for the hurt | 2.3-2.4 | | |

Building costs nothing measurable. What hearts still add is mostly people who live and walk about where they used to die.

**To watch in the playtest:** trees always grow back to their number and walls never decay, so the wood in the world only goes up. A busy world could fill with walls.

### First playtest

Findings from 2026-12-17: survival is easier, which is good, but everything seems to be dying all the time, you need food every 10 seconds, and you have to leave your shelter to get it. Hunting is easy in a crowd and hard elsewhere, and it is hard to press Space while prey is in reach. Switching between mouse and keys is awkward. Above all, eating and building walls is all there is, and that is boring.

The plan from there: slow life down, simplify the controls, and add day and night, so that walls have a purpose (all done, below), then things that make a home worth keeping, such as planting, storage and doors. The next slice, G3, is planned in [g3-plan.md](g3-plan.md): doors and planting (done, see [Doors](#doors) and [Planting](#planting)), water (done, see [Water](#water)), stone, rooms with beds, a world that survives restarts, a beginner village, and food worth farming.

#### A slower life

Measured on the old settings, a herbivore lived 34 seconds and a predator 11, and something died in a player's window about every 2 seconds. Everything that stores energy now holds 7.5 times as much (`EnergyScale` 75, from 10) while upkeep and steps cost the same, so walking and eating are as fast as before and hunger is slower. `TestPaceSweep` (`PACE=1`) prints these numbers for any settings:

| Over 30 minutes, 12 seeds | Before | Now |
| --- | --- | --- |
| A full stomach, walking | 40 s | 5 min |
| Herbivores: average life | 28 s | 4.5 min |
| Herbivores: deaths a minute in a window | 37 | 5 |
| Predators: average life | 10 s | 20 min |
| Predators: deaths a minute in a window | 13 | 0.06 |
| Herbivores in the world (lowest to highest) | 34-924 | 275-523 |
| Predators in the world (lowest to highest) | 3-334 | 19-24 |

- **Predators no longer give birth** (`PredatorBirthAt` 0). Their number used to be held down by starving. Slow predators rarely starve, so at the new pace they bred to over 300 and ate every herbivore. Making births expensive only worked on a knife's edge: at 600 energy units (before scaling) the herds collapsed, at 675 it was fine. Now `PredatorFloor` (5 per 1000 cells, 20 on 64x64, and later [12](#fewer-herbivores)) is how many there are, and a new one wanders in for each that dies.
- **The price is smaller swings.** Predator booms are gone, and the [world quests](#quests) were meant to come from those. They will need another source, such as an event that raises the floor for a while.
- **Players live longer too.** Scripted players who eat and run from predators 4 cells away last 13 minutes. Those who stand still last 4 and nearly all get eaten, so predators are still what kills you.

#### Simpler controls

- **Space does the most useful thing in reach**: it strikes prey, or else eats a plant, or else takes wood from a tree. Corners mark which. It never touches a wall, so holding it cannot open your shelter.
- **The mouse does the same to what you press on**, and builds on empty ground. A press on prey follows that animal, so you can hold the button, chase it, and strike once it is in reach. A plant is eaten while you have room for a bite, and the right button builds even there.
- **People strike prey two cells away** (`FeedingRules.PersonStrike`), which forgives a late key press. Prey now runs from people at 3 cells instead of 2, or it would never get a head start. For a hunter who reacts 2 ticks late:

| Strike reaches | Prey runs at | Ticks per kill (average, slowest tenth) | Misses per kill |
| --- | --- | --- | --- |
| 1 cell | 2 cells (before) | 10, 22 | 3.9 |
| 1 cell | 3 cells | 13, 30 | 4.0 |
| 2 cells | 2 cells | 3, 6 | 0.3 |
| **2 cells** | **3 cells** | **5, 12** | **2.2** |

- **The panel speaks in time**, not energy: how full you are and how long that lasts.
- **Traffic** at 1000 bots is 2.6 KB per bot per tick, from 2.3-2.4. Nobody died in that run, so more bots were walking around.

### Day and night

A day lasts 4 minutes and the night after it 1 (`WorldSettings.Night`; the rule is in [tick-semantics.md](tick-semantics.md#5-working-state-and-commit-boundary)). It gives walls a purpose and the game a rhythm: by day you eat and gather, and by dark you need to be behind walls.

- **By day predators hunt by sight.** Only hungry ones do, they notice you within 3 cells, and trees and walls hide you.
- **At night they hunt by scent.** They notice you from 6 cells, even through walls, and even fed ones come for you. They wait outside your shelter until morning, then lose interest, because they can no longer see you.
- **The client shows it.** A clock counts down to dark and to morning, dusk warns you 20 seconds ahead, the view closes in around you, predators' eyes shine in the dark, and the death screen counts the nights you lived through.
- **No new state.** The time of day follows from the tick, so replay and the state hash are unaffected.

Scripted players (`SURVIVAL=1 go test ./internal/game -run TestSurvival -v`), 48 of them for 6000 ticks each:

| Player | Killed per day | Killed per night | Average life |
| --- | --- | --- | --- |
| Hunts, runs from predators, no nights in the world | 0.36 | | 11 min |
| The same, out in the open at night | 0.17 | 1.33 | 3.3 min |
| The same, walled in from 10 seconds before dark | 0.36 | 0.09 | 11 min |

Nights do not change the animals: herds, predator numbers and lifespans are the same as without them.

**To watch in the next playtest:**

- Is a minute behind walls tense or dull? There is nothing to do in there yet.
- A shelter costs 8 wood, about 3 seconds at a tree. Is that too cheap to care about, or to come back to?
- Someone who joins, or comes back from death, at night starts in the open without wood, and will probably die again.

### Doors

A door is a wall that lets people through ([g3-plan.md](g3-plan.md), step 1). Animals treat it as a wall, so three walls and a door make a shelter you can leave without taking it apart. It costs 3 wood against a wall's 2, so a shelter with a door still takes one tree.

- **E switches** what a press on empty ground builds, walls or doors, and the panel says which. The press goes to the server as `door` instead of `build` (`pressDoor`), settled when the button goes down like every press.
- **The doorway is the weak point.** You can stand in a door, and a predator beside it can bite you there. Behind the door, you are as safe as behind a wall, also from diagonals: a door and a wall close a corner for animals but not for you.
- **Doors hide you** from a predator's eyes by day, as walls do. By night they smell you through them, as through walls.
- **Doors come down like walls**, with full arms too, and from inside the doorway.
- **Bots** walk through doors, and one build in three is a door when they have the wood.

### Planting

Every whole bite of a plant brings a seed, and a seed can be planted on any free ground next to you ([g3-plan.md](g3-plan.md), step 2). You hold up to 10. A seedling starts with a third of a bite and grows like any other plant, also on barren ground, where its own seedlings cannot spread.

- **E goes round three things** a press on empty ground makes: a wall, a door, a plant. The press goes to the server as `plant`, or as `{"plant": {"x", "y"}}` without held keys. Dragging plants a row.
- **The first seed is explained** in the log, because nothing else on screen says what it is for.
- **Bots** plant about one tick in eight while they have a seed and no predator is near.

`FARM=1 go test ./internal/game -run TestFarms -v` measures farms over 12 seeds and 6 days, in about 20 seconds. Its keeper comes once each morning, plants, and may eat whatever is over the herd's size.

Pens of 5x5 cells, 2 herbivores at the start, plants half a day old when the animals go in:

| Ground | Plants at the start | Seedlings a day | Surplus eaten | Pens with animals after 1, 2, 3 and 6 days | Eaten a day |
| --- | --- | --- | --- | --- | --- |
| Barren | 15 | 0 | yes | 12, 1, 1, 0 | 1.2 |
| Barren | 15 | 10 | no | 12, 4, 2, 2 | – |
| Barren | 15 | 10 | yes | 12, 12, 7, 7 | 4.2 |
| Barren | 21 | 0 | yes | 12, 10, 10, 8 | 7.0 |
| Barren | 21 | 10 | no | 12, 11, 10, 9 | – |
| Barren | 21 | 10 | yes | 12, 12, 12, 12 | 8.3 |
| Meadow | 5 | 0 | no | 12, 12, 12, 12 | – |
| Meadow | 5 | 0 | yes | 12, 12, 12, 12 | 8.6 |

- **On a meadow, a pen looks after itself.** On barren ground it takes work: fill it with plants before the animals go in, replant each morning, and eat what is over.
- **Pens die of too many animals, not too few seeds.** They eat the plants down to nothing, and an eaten plant is gone. Starting with 5 herbivores instead of 2 keeps 5 of 12 pens for 6 days, even planted full and tended. Larger seedlings (74 instead of 25) and five visits a day instead of one did not clearly help.

Someone sealed in by walls with a farm:

| Ground | Free cells | Seeds | Alive after 6 days |
| --- | --- | --- | --- |
| Barren | 1 or 2 | 0 | none; they last 2250 ticks, a day and a half |
| Barren | 1 or 2 | 1 or 10 | all, three quarters full |
| Meadow | 1 or 2 | any | all, three quarters full |

- **A sealed farm makes food too cheap.** (Fixed since: see [Cooking](#cooking).) One seed in one free cell feeds a person for good. A plant grows by 2 a tick and a person uses 1. On a meadow this was already so without seeds.
- **Slower growth on barren ground, the plan's first fix, does not work at half speed.** One plant then still covers one person exactly, and every barren pen is dead by the fourth day. So nothing was changed. Being safe at home is intended; the plan is to give people reasons to leave it and to make food worth farming ([G3 plan](g3-plan.md#safe-at-home-but-food-is-too-cheap)).

### Livelier animals

Predators looked dead by day, and prey near one stood frozen until it got hungry. Both came from the rules. A fed predator rested in place, and predators are fed seven eighths of the time. A herbivore moved only if one step took it farther away, and did nothing else with a predator in sight. Two engine rules change that, both off by default ([spec](tick-semantics.md#5-working-state-and-commit-boundary)):

- **Prey finds a way out** (`BehaviorRules.HerbivoreEscapeSteps`, 7 in the game). Along the map's edge, in a corner or among trees, a herbivore looks up to 7 steps ahead for a way around that never leads nearer to the danger. With no way out it grazes. It also does this around people, so animals in a pen eat while you stand next to it.
- **Fed predators stroll by day** (`BehaviorRules.Stroll`). For 6 seconds at a time they walk at half pace or rest by a tree. They shadow herds from 4 cells, just out of the herd's sight, and never walk up to prey or people. At night they lie still and listen for people, as before: when they strolled at night too, players were eaten 1.9 to 2.5 times a night instead of 1.4.
- **Prey cannot tell a fed predator from a hungry one.** It runs from both. You can, but only when a hungry one sees you: it then has a "!".

Six 64x64 worlds for 2500 ticks each, then scripted players who hunt and run from predators at 4 cells (48 of them for 3000 ticks):

| | Before | Escape only | Both |
| --- | --- | --- | --- |
| Predators standing still by day | 88% | 81% | 60% |
| Herbivores near a predator that neither move nor eat | 32% | 7% | 5% |
| Such freezes of 5 seconds or longer | 377 | 90 | 20 |
| Herbivores | 415 | 407 | 385 |
| Player killed per day | 0.13 | 0.37 | 0.39 |
| Player killed per night | 1.39 | 1.51 | 1.50 |
| Average life | 3.3 min | 2.7 min | 2.6 min |

**Days are more dangerous.** Prey that gets away leaves predators hungry for longer, and hungry predators hunt people. Strolling adds nothing to that. If playtests find it too much, the first thing to try is a lower `PredatorUpkeep`.

### Fewer herbivores

There were about 400 herbivores on a 64x64 world, some 40 in a player's window, and they kept the meadows bare. Two settings changed:

- **A plant that sprouts by itself holds two bites, not five** (`WorldSettings.SproutEnergy`, 150 from 375). Sprouts are most of what herbivores eat, so this sets how many there are. At one bite there were no fewer on average, and booms reached 454.
- **There are 12 predators, not 20** (`PredatorFloor` 3 per 1000 cells, from 5). With less prey, 20 predators turned on people.

The first four rows are averages from 64x64 worlds without players, over 9000 ticks or 30 minutes. Seeds are 1-8 before and 1-12 after, unless noted. The rest are scripted players who hunt and run from predators at 4 cells, 48 of them for 6000 ticks:

| | Before | Smaller sprouts | And fewer predators |
| --- | --- | --- | --- |
| Herbivores (lowest to highest) | 399 (289-484) | 162 (90-312), seeds 13-24 | 176 (109-271) |
| Predators | 20 | 20 | 12 |
| Cells next to a herbivore that are taken | 9% (creatures only) | 6% | 6% |
| Plants | 45 | 102, seeds 1-8 | not measured |
| Player killed per day | 0.36 | 0.58 | 0.39 |
| Player killed per night | 1.46 | 1.72 | 1.25 |
| Strikes at prey per 1000 ticks | 6.9 | 10.6 | 8.9 |

Neither kind came near dying out, and farms and pens did as before ([Planting](#planting)). Other ways to lower the number did worse: slower plant growth hardly changed it, births that cost more than a herbivore has when it breeds stopped them altogether, and higher upkeep works but also makes animals starve sooner.

### Water

Lakes, and rivers that run out of them and dry up, cover about 9% of the map, from the world's seed ([spec](tick-semantics.md#water)). Nobody can enter water, build or plant on it. All land is connected: pockets that water cuts off are flooded, and bigger pieces get a ford, one cell wide, where the crossing is shortest.

- **It is a natural wall.** Water closes corners as walls do, so a shelter on a bank needs fewer walls, and a ford is a place to put a door.
- **Predators do not go around it.** Animals ignore food across water, at night too. A river between you and a predator protects you until it strays across, so the "!" does not show on one over there. Prey runs from you across water all the same, and you cannot strike over it.
- **You walk along a bank** when you walk into it at an angle the server can turn into a step past it, as with trees.
- **Clients fetch it once**, from `GET /game/terrain`: a bit per cell, under 1 KB for 64x64.

12 seeds each. The world is measured over 9000 ticks without players, and players are 48 scripted hunters over 6000 ticks, who run from predators at 4 cells:

| | Without water | With water |
| --- | --- | --- |
| Herbivores (lowest to highest) | 176 (109-271) | 168 (96-251) |
| Predators | 12 | 12 |
| Cells next to a herbivore that are taken | 6% | 6% |
| Player killed per day | 0.39 | 0.42 |
| Player killed per night | 1.25 | 0.82 |
| The same player, sheltering at night: average life | 2284 ticks | 2547 ticks |

**Nights in the open are milder**, because some predators that smell you have water in the way. Walls are still what gets you through them.

### Independent seeds

Every measurement above this section was made with a flaw in the random streams: neighboring seeds had the same fertility map, moved over by one lattice point ([spec](tick-semantics.md#deterministic-randomness)). So "12 seeds" were closer to one map seen 12 times, and it was a barren one. With the flaw fixed (2026-12-18) and the same settings, on 64x64 worlds over 4000 ticks:

| Seeds | Fertile land cells | Herbivores | Herbivores per 1000 fertile cells |
| --- | --- | --- | --- |
| Before, 1-24 | 1234 | 166 | 135 |
| Before, 48 seeds far apart | 1929 | 247 | 128 |
| Now, 1-48 | 1834 | 235 | 128 |

The rules did not change how animals live, only which maps were measured. The opt-in measurements again, before and after the fix, on seeds 1-12 with water:

| | Before | Now |
| --- | --- | --- |
| Herbivores (lowest to highest), `PACE=1` | 168 (96-251) | 226 (104-341) |
| Predators | 12 (11-18) | 12 (11-17) |
| Herbivores: average life | 320 s | 354 s |
| Herbivores: deaths a minute in a window | 1.7 | 2.1 |
| Predators: average life | 17 min | 19 min |
| Cells next to a herbivore that are taken | 6% | 7% |
| Hunter in the open: killed per day, per night, `SURVIVAL=1` | 0.42, 0.82 | 0.34, 0.80 |
| The same: average life | 1214 ticks | 1314 ticks |
| The same, sheltering at night: average life | 2547 ticks | 2617 ticks |
| The same, no nights in the world: average life | 2525 ticks | 3062 ticks |

What changes in the conclusions:

- **A typical world has about 235 herbivores, not 170.** [Fewer herbivores](#fewer-herbivores) aimed for about 175 and got it only on barren maps. Its comparisons were made on similar maps, so smaller sprouts should still mean far fewer animals, but its absolute numbers, and those of every table before it, are low for a typical world. They were not measured again.
- **Worlds differ more from each other.** Fertile land varies by a quarter from seed to seed (a standard deviation of 452 cells), and herbivores by a fifth (49).

What stays:

- **Players:** shelters still double the life of a hunter, running from predators still beats ignoring them, and nights in the open still kill.
- **Farms** (`FARM=1`): the [Planting](#planting) conclusions hold. No row moved by more than 2 of 12 pens after 6 days. At half growth every barren pen is still dead by the fourth day, and everyone sealed in did exactly as before.
- **Floors:** neither kind came near dying out, and the sparse-world and floor tests pass unchanged.

### Stone

About 8% of the dry land is grey, rocky ground, in patches some 10 cells across, from the world's seed ([spec](tick-semantics.md#rock)). No food grows there by itself and no trees stand there. What it has is outcrops, one for about every ten rocky cells.

- **You take stone as you take wood**: hold Space next to an outcrop, or press on it. One outcrop holds 10, which is all you can carry, and it takes 2 seconds. Stone does not take up room for wood.
- **A used-up outcrop is gone**, and another appears on rock somewhere else, as with trees.
- **Nothing is built with it yet.** Beds, the next step, will cost stone.

**How long is the trip?** Measured with `STONE=1 go test ./internal/game -run TestStoneTrips -v`, on seeds 1-12. From a fertile cell, the nearest outcrop is 15 steps away in the middle case and 38 or more for one cell in ten. Seeds differ: the median is 8 steps on one and 47 on another, where a lake and one far patch make stone a real journey.

48 scripted players walk from a meadow to the nearest outcrop, fill up and walk back to any meadow. They run from predators at 4 cells and react 2 ticks late:

| They set out | Trips | Average length | Died on the way |
| --- | --- | --- | --- |
| In the first quarter of a day | 787 | 164 ticks (33 s) | 7% |
| At any time | 1931 | 149 ticks (30 s) | 24%, four in five of them at night |

So the trip is short and fairly safe for someone who watches the clock, and dangerous for someone who does not. If playtests find stone too easy, `Outcrops`, `Rock.Share` and `OutcropStone` are the settings to lower.

**What rock does to the world**, as in [Independent seeds](#independent-seeds):

| | Without stone | With stone |
| --- | --- | --- |
| Herbivores (lowest to highest) | 226 (104-341) | 209 (82-311) |
| Predators | 12 | 12 |
| Hunter in the open: killed per day, per night | 0.34, 0.80 | 0.35, 0.97 |
| The same: average life | 1314 ticks | 1137 ticks |
| The same, sheltering at night: average life | 2690 ticks | 2795 ticks |

Rock takes land from the meadows, so there are fewer herbivores. Nights in the open came out somewhat deadlier; people who shelter were not affected.

### Rooms and beds

A bed costs 4 wood and 8 stone ([g3-plan.md](g3-plan.md), step 6). The bed you built last is yours, and while it stands in a closed room your next person wakes up in it.

- **A room is what no animal can walk out of**: walls, doors, water, trees and the world's edge close it, up to 100 cells ([spec](tick-semantics.md#rooms)). The client says when your bed is in one, when the room is opened and when it is closed again.
- **Someone in your bed** is no problem: you appear on the nearest free cell of the room. With the room full, you appear anywhere, as without a bed.
- **Whose bed it is** is known only to the session. The server sends the engine a join that names a cell, and the recording holds that cell. Beds have no owner, so anyone can lie in yours or take it apart.
- **Animals no longer arrive in closed rooms.** Before this, a herbivore or predator that wandered into the world could land inside a home.
- **E goes round five things** now: wall, door, bed, hearth, plant, and the keys 1 to 5 pick one at once. The panel says how far your bed is and in which direction.
- **Bots** build a bed whenever they carry enough for one.

Dying costs less with a bed: you lose what you carry and a few seconds, and wake up three quarters full. Whether that makes starving at home a way to eat is for the playtest to answer.

### The village

Every new world has a village ([g3-plan.md](g3-plan.md), step 8): three houses with two beds each on a street, and a walled plot with 30 plants. Players without a bed of their own start there, also after a death: in a bed, or else elsewhere indoors, or else in the plot. That is room for 51; when it is full, people appear anywhere, as before.

- **No animal gets in.** The houses and the plot are closed rooms with doors. A new player who does nothing at all lives through the first night.
- **Nobody takes it apart, and nobody builds in it.** The server drops such inputs before the engine sees them and tells the player why (`keepVillage` in `village.go`). It goes by place and not by player, so bots obey it too. Trees that grow there may be cut, and anyone may eat and plant in the plot.
- **Where it is follows from the seed** (`findVillage`): dry ground without rock, with as much meadow as possible and water nearby. Of 40 seeds all have one, 38 within 6 steps of water and 36 on nine tenths meadow. A server that loads a checkpoint finds it again by looking there, so nothing about it is stored. A world too small for one has none.
- **It is built in the game layer**, into the finished world and before the first tick. What was placed on its ground makes way.
- **The client** draws its ground as trodden earth, and the panel says which way it is until you have a bed.
- **Load:** 1000 bots on 200x200 get 1.39 KB each per tick with and without it. 100 bots on 64x64 get about 1.7 KB instead of 1.4, because half of them start on one screen. `simworld-bots -village=false` leaves it out.

### Cooking

A plant used to give a person all of its energy, so one plant fed two people for good. Now a person gets 12% of what they bite off, and 25% next to a hearth ([g3-plan.md](g3-plan.md), step 9; [spec](tick-semantics.md#feeding)). Animals still get everything, so herds and pens did not change, and prey is now by far the most filling food.

- **A hearth costs 4 wood and 6 stone** and blocks like a wall. Whoever eats a plant while standing next to one eats it cooked. Nothing is carried: the hearth belongs in the middle of the field. The village has one in its plot.
- **Bites are three times as big** (225 energy), so that a meal does not take all day: 11 seconds from half full to full on raw plants, 5 at a hearth.
- **A plant too small to feed anyone is left to grow.** The use key skips it and the client says why.

How long someone lives who is sealed in with a field that starts as seedlings, over 12 seeds and 6 days on barren ground (`FARM=1 go test ./internal/game -run TestFarms -v`):

| Plants | 1 | 2 | 3 | 4 | 5 | 6 |
| --- | --- | --- | --- | --- | --- | --- |
| Raw | 1.5 days | 2.5 | 3.8 | all 6, but losing weight | all 6, 75% full | all 6, 76% full |
| With a hearth | 1.5 days | all 6, 75% full | all 6, 76% full | all 6 | all 6 | all 6 |

This is for someone who sits still. Walking costs as much again, so a person who is out half the day needs half as many plants more. On a meadow, one plant fewer does.

- **The village plot** keeps 8 people three quarters full for 3 days, the longest and most that was measured, whether or not they replant (`PLOT=1`, 6 seeds).
- **In the wild**, over 12 seeds with four scripted players each (`SURVIVAL=1`, which compares with the old food as "rich food"), those who eat starve at most 0.02 times a day, as before. A hunter who shelters at night lives 3234 ticks against 3468, and one who does not 1617 against 1654.

## Later, roughly in order

- **Interest management.** Done; see [Interest management](#interest-management). Next, if needed: a minimap on a slower update, and a bigger window for faster creatures.
- **Bot clients and load tests.** Done for G1; see [Load tests](#load-tests). Next: run the bots on another machine than the server, and measure interest management against the full-world baseline above.
- **Persistence of player data** outside world snapshots: accounts, and which creature or progress belongs to whom.
- **Auth and rate limiting** on the game server.
- **Region crossings** once milestone 5 distributes intent generation: a player's creature moving between workers mid-session.
- **More client prediction.** The first step is predicted; see [Responsiveness](#responsiveness). Predicting turns and later steps comes next if real network latency makes them noticeable.
- **One world against shards**, and what moving a player between them costs.

## Open decisions

- **Transport.** Decided for G1: standard library only, server-sent events for state and POST for input. One request per input costs more than a WebSocket frame, and SSE is one-way, but neither matters at G1's tick rates. Revisit with numbers from the bot load tests; a WebSocket dependency would still be confined to the game layer.
- **What the game is, in detail.** The direction is set in [Vision and cap](#vision-and-cap). Decided: the player is a person, rungs 1 and 2 are tested together, gathering and walls come next, and quests wait until building works. Still open: where progression lives, how people fight back (being hurt is settled, see [Hearts and meals](#hearts-and-meals)), and whether hunting should be harder (see [People](#people)).
