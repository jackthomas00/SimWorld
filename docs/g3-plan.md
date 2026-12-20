# G3 plan: a home worth keeping

**Superseded on 2026-12-18** by the new direction in [game.md](game.md) and the [two-village prototype](villages-plan.md). Steps 7 (keeping the world across restarts) and 3 and 10 (playtests) were not done. Step 7 is still wanted, after the prototype. The rest is kept as a record.

Status: everything is built but step 7, keeping the world across restarts, which is next. The playtests, steps 3 and 10, are still to be played. This follows [G2](g2-plan.md), whose first playtest found that eating and building walls is all there is, and whose plan named doors and farming as next ([First playtest](game-history.md#first-playtest)). Every number here is a starting value to be tuned in playtests.

**The goal.** A shelter becomes a home: you walk in and out through a door, grow food beside it, keep animals in a pen that feeds itself if you look after it, and respawn in your own bed. New players start in a small village instead of alone in the open. Terrain gives places a reason to be settled.

**The cap still holds.** Each item below is a rule on things that already exist (structures, plants, people, the seed) or something derived from them. A "house" is not a new entity: it is walls and a door that enclose a room. A village is not a new system: it is structures placed at world creation, plus one rule on which inputs are accepted there.

**Home is safe, and progress comes from outside.** Decided after step 2. Nothing attacks people in a closed home, and no rule should make one unsafe: people who cannot rely on their home never get to build anything bigger. What keeps a home from being the end of the game is that it only keeps you alive. Better buildings need things found elsewhere, so danger belongs to the trip, and home is where you bring things back to.

## Order

1. **Doors**, because without them a shelter is a box you dismantle to leave.
2. **Farming**, because pens have to feed what is inside them.
3. **Water**, so that where you build matters.
4. **Stone**, so that there is a reason to leave home.
5. **Rooms and beds**, so that a home is worth coming back to.
6. **Keeping the world across restarts**, because a home or village that a restart erases means nothing.
7. **A beginner village**, which uses all of the above.
8. **Food worth farming**, so that a field, and later a farmer, is worth something.

Each makes the next one worth having. Steps 1-2 are the "second thing to build" the G2 plan asked for, and should be playtested before water starts.

## Recommended decisions

| Question | Recommendation | Why |
| --- | --- | --- |
| What a door is | A structure kind, `StructureDoor`, that blocks animals and lets people through. It has no open or closed state. | No toggle input, no state to keep in step, and nothing to forget at dusk. Predators wait outside a door at night just as they do at a wall. |
| Who may pass | Every person | Ownership is rung 3. Until then anyone can walk into your home, just as anyone can take down your wall today. |
| Building and taking doors down | The same as walls: build for a cost in wood, take wood from it until it is gone | Nothing new to learn. A door costs more than a wall (3 wood against 2), so walls stay the default. |
| Choosing to build a door | The client's build press says which kind: wall or door | The server must not guess from the cell, for the same reason a press is a gather or a build from its start ([Building](game-history.md#building)). |
| Seeds | A second count on people, like `Wood`. Eating a bite from a plant gives one seed, up to a carry limit. | It ties farming to grazing, which people already do. Planting costs one seed. |
| Planting | Put a seedling on a free neighboring cell, through the work phase, on any ground | The fertility map already limits where plants grow by themselves, and only that. A plant you put on barren ground grows, but its own seedlings cannot spread there, so a farm outside the meadows stays where you planted it and needs replanting. That is farming. |
| Feeding animals | Not in this slice. A pen is fed by planting inside it. | Carrying food is a new item type. Planting covers penned herds first; step 2 measures whether it is enough. |
| Terrain | Derived from the seed, like the fertility map: water and the existing fertile and barren ground. Not state. | No hash, checkpoint or replay change for the terrain itself. Workers compute it from the seed as they would the fertility map. |
| Water | Blocks every creature and every structure, and counts as filled for the [corner rule](g2-plan.md#corners) | Rivers and lakes make chokepoints and natural walls, so some places are better for a home than others. |
| Stone | Outcrops on rocky ground, away from the meadows. People take stone from them as they take wood from trees, and carry it as a second material. | It reuses gathering. Rocky ground comes from the seed, like fertility. What matters is that it is a trip away from where food grows. |
| What stone is for | A bed costs stone as well as wood. A hearth, if step 9 wants one, does too. Walls and doors stay wood. | Shelter on the first night must not need a trip. Nothing damages walls, so a stone wall would have no purpose yet. |
| Rooms | Derived, not state: a room is a set of cells that no animal can reach from outside (walls, doors and water closing it). Computed by the game layer from S_t, at most once per tick. | No new engine state, and no new rule in the tick, until a room has an effect inside the engine. |
| What a room gives | A bed: a structure kind you build inside a room. When your person dies, the next one joins at your bed if it is still in a room. | It fixes the playtest finding that someone who respawns at night starts in the open with no wood, and it makes a home worth keeping. Faster healing inside rooms can come later. |
| Whose bed it is | Game-layer data: the session remembers the bed's structure ID. The join input names a cell, which is checked against S_t like any input. | The engine stays free of ownership. The input log records the chosen cell, so replay needs nothing new. |
| Persistence | `cmd/simworld-game` resumes from the newest checkpoint and its input log on start | Already planned to come straight after G2 ([g2-plan.md](g2-plan.md#not-in-this-slice)). The checkpoints and log exist. |
| The village | A few rooms with doors, beds and a planted plot, placed once at world creation on good ground near water. New players without a bed spawn there. | It gives a new player shelter on the first night, and an example of what can be built. |
| Protecting the village | A game-layer zone where gather inputs on the village's structures are dropped before they reach the engine | The first use of rung 4's idea that a law is a filter on which intents are accepted in a region ([Vision and cap](game-history.md#vision-and-cap)), with no engine change. Bots follow the same rule because they use the same API. |

## Rules that need care

### A person standing in a doorway

`validateState` today says no living creature stands in a structure's cell. A door has to allow a person there, or nobody could pass through it. The rule becomes: **a door's cell may hold at most one person, and nothing else that lives.** Every placement (moves, births, immigrants, seedlings, sprouts, spawns) still treats a door as filled for animals and plants.

That makes the doorway the weak point: a predator next to the door can bite the person standing in it. That is intended, and reads well: you are safe inside, not on the threshold.

### Doors and corners

The corner rule asks whether a cell is filled. A door counts as filled for animals and as empty for people. A person can then step diagonally past a door that sits next to a wall, but an animal cannot. One function still decides it, now with the mover's kind as an argument, and every phase and the intent generator use it.

### What the AI sees

Herbivores and predators already sense through walls and do not plan routes ([G2](g2-plan.md#the-ai-does-not-plan-routes)). They will treat a door as a wall. A person's own generated behavior does not exist (people are always controlled), so nothing has to learn to use doors. Bots do: they should pass through doors and close their shelters with one.

### Planting in a pen

Herbivores eat what grows in a pen, and a planted plant that is eaten to nothing is gone. Whether a pen of a few herbivores and a few planted plants lasts, collapses or overflows is the first thing to measure (step 2). If it collapses, the levers are the seed yield, the planted seedling's energy, and how many plants a pen needs per animal, not new mechanics.

**Measured in step 2:** a meadow pen lasts by itself. A barren pen lasts if it is planted full before two animals go in, replanted each morning, and its surplus eaten. With fewer plants or more animals, half or more collapse.

### Safe at home, but food is too cheap

**Measured in step 2:** one seed in one free cell feeds a person sealed in by walls for good. Numbers are in [game-history.md](game-history.md#planting). This plan first called that too safe. Being safe is fine (see the goal above); two other things are not:

- **There is no reason to leave.** Stone (step 5) and what it builds are the answer, not a threat to the home.
- **Food has no value.** A plant grows by 2 a tick and a person uses 1, so one cell is more than enough for anyone. Nobody then needs a field, a farmer or trade, and those are what villages grow from.

The target for step 9 is that one person lives off a small field, 4 to 6 plants to start with. A sealed farm stays safe, but it has to be a farm.

**Not by slowing plants down.** At half speed one plant still covers one person, and every barren pen dies. The rule has to be about people only: a raw plant gives them less than it gives an animal, and a cooked meal gives more, which is a reason to build a hearth. Two things had to be settled first, and were in step 9:

- **Cooking does not mean carrying food.** A plant eaten next to a hearth counts as cooked. So the hearth goes into the field, and there is no new item.
- **New players do not starve before they have a field.** The village plot feeds at least 8 people without anyone replanting it, prey is as filling as before, and scripted players who live in the wild and never plant hardly ever starve.

### Water in the distributed workers

Terrain is derived from the seed and the rules, so a worker can compute it for its window. The region task hash must cover the terrain rules, or two workers with different rules could return different intents for the same task.

## Engine changes

| Area | Change |
| --- | --- |
| State | `StructureDoor`, `StructureOutcrop` and `StructureBed` kinds. `Seeds` and `Stone` counts on creatures. |
| State formats | State hash version bump for `Seeds` (v4, done) and another for `Stone` (v5, done); checkpoint format bump (9 for `WorkRules.DoorWood`; 10 went to [livelier animals](game-history.md#livelier-animals); 11 for seeds; 12 for water; 14 for stone). `validateState`: the doorway rule (done), and beds only where a structure may stand. Doors needed no hash change: the kind was already hashed. |
| Corner rule | `cornerBlocked` takes the mover's kind; doors are open to people only. Water counts as filled for everyone. |
| Work phase | A build names its kind (wall, door, bed). A plant action spends a seed and places a seedling, and is resolved in the same drawn order as other work. |
| Feeding | A person's plant bite also gives a seed, up to `WorkRules.SeedCarry` |
| Terrain | Water is done: `WorldConfig.Water`, not a rule beside `FertilityRules` as first planned, so that validation, restoring and workers have it. Rocky ground is done too, in `FertilityRules.Rock`: only placement reads it, so workers do not need it. Both are from the seed, recomputed where needed, never hashed or saved. Placement, movement and the generator all treat water as filled. |
| Joins | A join may name a cell. The engine uses it if the cell is free and not water, and otherwise places the person by the seeded draw as today. Whether the cell is in a room is the game layer's concern, not the engine's. |
| Distributed workers | Region inputs carry door and bed kinds and the terrain rules: worker protocol bump (8 for doors). The region task hash already covers a structure's kind, so it moves only for the terrain rules. |
| Inputs | Build kind and plant inputs; input log format bump (4 for the build kind, 5 for planting). Old recordings no longer replay. |

`DefaultRules` worlds have no people, structures or terrain, so their simulation results must not change. The golden hash moves only when the layout does: for seeds and for stone (both done).

## Steps

One commit each. The game stays playable after every step.

1. **Doors.** Done. The kind, the doorway rule, corners by mover, building a door from the client (E switches between walls and doors), a door sprite, and bots that walk through doors and build them. See [Doors](game-history.md#doors).
   - *Exit:* a person walks in and out of a shelter through a door; no herbivore or predator ever enters it, also diagonally past it, in sequential, parallel and distributed runs alike. A predator can bite a person standing in the doorway and nobody inside. A session that builds and passes doors replays hash for hash. Met: `door_test.go` covers moving, the doorway, a shelter closed by a door against hungry predators, building and taking doors down, and region inputs with people in doorways. The generator agreement tests and `TestDistributedAmongStructuresMatchesSequential` now scatter doors too, and `TestReplayReproducesBuildingSession` builds, passes and takes down doors and replays. In the browser, a shelter of three walls and a door was built and walked out of and back into.
2. **Seeds and planting. Done.** Seeds from bites, the plant action in the work phase, planting from the client, and the pen measurements.
   - *Exit:* a session that plants replays hash for hash. Seeds are conserved: every one gained is held, planted, or lost by a documented rule. Measured with scripted players over 12 seeds: how long a pen of N herbivores and M planted plants lasts with and without replanting, and how long a person sealed in with a farm survives.
3. **Playtest doors and farming**, written up in game.md. If nobody plants or builds a door unprompted, fix that before step 4.
4. **Water.** Done. Water from the seed, its rendering, and spawning, trees and plants kept off it. See [Water](game-history.md#water).
   - *Exit:* sequential, parallel and distributed runs match on a map with water. The sparse-world and pace tests still pass. Water covers a stated share of the map and does not cut it into pieces a person cannot cross. Met: `water_test.go`, the generator agreement tests and `TestDistributedAmongStructuresMatchesSequential` run with water. It covers 4% to 15% of the world on average over seeds (about 9%), and all land is one piece.
5. **Stone.** Done. Rocky ground from the seed, outcrops on it, gathering and carrying stone, and its sprites.
   - *Exit:* sequential, parallel and distributed runs match, and a session that gathers stone replays hash for hash. Stone is conserved, as wood is. Measured over 12 seeds: how far the nearest outcrop is from a meadow, and how often scripted players die on the way there and back. Met: `rock_test.go` covers rock, outcrops, gathering, conservation and replay, and the generator agreement tests and `TestDistributedAmongStructuresMatchesSequential` scatter outcrops too. An outcrop is 15 steps from a meadow in the middle case, and 7% of trips started in the morning end in death, against 24% of trips started at any time. See [Stone](game-history.md#stone).
6. **Rooms and beds.** Done, ahead of the playtest in step 3. Room detection, the bed kind, which costs stone and wood, and joins at your bed.
   - *Exit:* you die, and the next person starts at your bed while it stands inside a room. Breaking the room open, or the bed, sends you back to a random spawn. Room detection costs a measured amount per tick at 1000 bots. Met: `TestPlayersWakeUpInTheirBed` covers all of it over HTTP, and `TestWakingUpReplays` replays it. With 1024 players who each have a bed in a room, finding the rooms takes about 6 ms in a tick in which something was built or taken down, and 0.1 ms in any other. Detection ended up in the engine package and not the game layer, because the tick needs it too: immigrants could appear inside a closed home, which broke the rule that home is safe. See [Rooms and beds](game-history.md#rooms-and-beds).
7. **Keeping the world.** `cmd/simworld-game` resumes from the newest checkpoint and log, and sessions reconnect to the people they had if they come back in time.
   - *Exit:* kill the server mid-session and start it again: every wall, door, bed and plant is where it was, and the hash matches an uninterrupted run up to the last logged tick.
8. **The beginner village.** Done, ahead of step 7, which it does not need. Placed at world creation, the protected zone, and spawning there for players without a bed.
   - *Exit:* a new player's first night is spent inside the village. No input, from a player or a bot, removes a village structure. Load tests show no change in bytes per player. Met, but for the load with few bots on a small map: `TestTheFirstNightIsSafe` leaves ten new players standing in each of six worlds, and all live through the first night unhurt. `TestTheVillageIsProtected` covers the zone. 1000 bots on 200x200 get 1.39 KB each per tick with and without a village; 100 bots on 64x64 get about 22% more with one, because half of them start on one screen. Builds inside the village are refused too, which the plan did not say: a wall there could shut new players in or fill the houses they start in. See [The village](game-history.md#the-village).
9. **Food worth farming.** Done. Raw plants feed people less, and cooking makes up for it. Settle the two questions [above](#safe-at-home-but-food-is-too-cheap) first.
   - *Exit:* measured over 12 seeds, a person sealed in with a field of the target size lives for 6 days, and one with a single plant does not. Pens do as well as in step 2, because nothing changes for animals. A new player who plants nothing still survives the first day. Met: sealed in, 5 plants, or 3 with a hearth, keep someone three quarters full for all 6 days on every seed, and one plant does neither (`TestFieldsFeedOnePerson`). Pens live as long as before. A new player lives through the first day without eating at all (`TestTheFirstNightIsSafe`). See [Cooking](game-history.md#cooking).
10. **Playtest and tune**, with the results in game.md.

## What the playtest should answer

- Do players use doors, or still take walls down to leave?
- Do players plant without being told to, and do they plant inside their shelter or outside it?
- Does a pen with planted food keep a herd alive, and does anyone bother to keep one?
- What makes players leave a safe home, and is the trip for stone worth it to them?
- Does water make players settle in particular places?
- Do players come back to their bed, and does having one change how they play the first night?
- Do new players stay in the village or leave it, and how soon?

## Not in this slice

- **Doors with locks or owners.** Rung 3.
- **Dropping items, storage chests and trade.** Storage is the next candidate if homes are fun. Carrying food waits for step 9, which may need it.
- **Taming, breeding penned animals on purpose, or animals that follow you.**
- **Hills, roads, movement costs and more terrain kinds.** Water and rocky ground first, then see.
- **Rooms that change the simulation**, such as healing faster inside. Beds first.
- **NPC villagers.** The village is empty buildings for now.
- **Decay of walls**, which G2 listed as something to watch: the wood in the world only goes up.
