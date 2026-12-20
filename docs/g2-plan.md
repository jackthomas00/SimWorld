# G2 plan: a person who builds

**A record of finished work.** The current direction is in [game.md](game.md).

Status: steps 1 to 6 are done, and step 7, the playtest, is under way. This is the plan for the next slice in [game-history.md](game-history.md#next-slice-a-person-who-builds). Every number here is a starting value to be tuned in playtests.

**The goal.** You spawn as a person, take wood from trees, and build walls that block everything. Shelters, pens and traps should all work without any of them being a feature.

## Recommended decisions

| Question | Recommendation | Why |
| --- | --- | --- |
| First material | Wood, from trees | Trees and walls can be the same kind of thing: an object that fills a cell, blocks movement and holds wood. One new entity store covers both. |
| Where trees grow | On barren ground, outside the meadows | Food and wood are then in different places, so a trip has a purpose. |
| Building | One kind of wall, 2 wood, on a neighboring cell. A person carries at most 10 wood. | Four walls close a shelter (see [Corners](#corners)), so one full load is enough. |
| Taking walls down | The same action as gathering: taking the last wood from a wall removes it | No separate demolish action, and nobody can be walled in for good. Anyone can take down any wall until ownership arrives on rung 3. |
| Hunting | Eat a neighboring herbivore in one action, as predators do | It reuses the feeding phase. There is no weapon system yet, and herbivores have no health. |
| Herbivores and people | Herbivores flee people within 2 cells | The plan was that chasing in the open rarely works, so hunting becomes a reason to build. Step 4 measured otherwise: it works, only more slowly. Step 7 decides what to do about it. |
| Predators and people | Predators hunt people as they hunt herbivores. People cannot fight back yet. | It makes walls matter. Fighting comes later, as its own decision. |
| People and people | No direct harm | The fairness of player fights stays an open decision. |
| Dying | You respawn at once elsewhere and lose the wood you carried. Walls stay. | Death costs something, but not what you built. |
| Leaving | Your person is removed from the world, with the wood they carried. Walls stay. | A body left behind could not be reclaimed, because there are no accounts yet. Reloading the page still keeps your person, as today. |
| Progression | None in this slice | What you build is the progress. Where the rest lives can wait until this is fun. |

People do not give birth, so the R key goes away. They also do not age.

## Rules that need care

### Corners

Movement has eight directions, so two walls that touch only at a corner would leak: a creature could step diagonally between them. The rule: **a diagonal step is blocked when both cells beside it hold a structure.**

The same rule has to apply to everything that reaches into a neighboring cell: moving, eating, giving birth, gathering and building. Otherwise a predator outside the corner of a shelter could eat the person inside. One function, used by every phase and by the intent generator, decides whether two neighboring cells connect.

### The AI does not plan routes

Creatures step toward food they sense, and they sense through walls. A predator will therefore stand at a wall with prey behind it until it starves or the prey moves. That reads well as a siege, but a pen of herbivores could also become a trap that kills every predator nearby. It gets measured in step 7, not solved in advance.

### Order within a tick

Gathering and building run in one new **work** phase after reproduction. A person gets one work action per tick, on top of a move and a meal. A wall built in tick T first blocks movement in T+1.

Building needs a cell with no living creature and no structure. A plant there is destroyed.

### Ties between players

Work is the first thing two players will contest directly: the last wood in a tree, or the same empty cell. Lowest ID would favor the older person every time. Work actions are instead resolved in an order drawn per actor and tick from the seeded random stream, with the ID only breaking equal draws. The existing phases keep their rule, so the AI's results do not move.

## Engine changes

| Area | Change |
| --- | --- |
| State | A `Structures` store (ID, kind tree or wall, position, wood, version) and a `Wood` field on creatures |
| State formats | State hash v3, checkpoint format 3, plus `clone` and `validateState`: one structure per cell, and no living creature or plant in a structure's cell |
| Person kind | `KindPerson`, with its own upkeep, bite, full level, carry limit and wall cost. Eats plants and herbivores. A living person always has a controller. |
| Joins and releases | A join spawns a person on a free cell by one seeded draw, away from predators when possible. A release removes the person. Taking over herbivores is deleted, along with `AgingRules.SpareControlled`. |
| Placement | Moves, births, immigrants, seedlings, sprouts and spawns all avoid structures |
| Trees | Placed at the start, then a floor with a few new trees per tick, like immigration. Off by default. |
| Intent generator | Reads structures and the corner rule, and has a radius at which herbivores fear people |
| Distributed workers | Region inputs carry structures: region task hash v5, worker protocol 5 (step 2 took version 4 of both for `Wood`). The halo must also cover the fear radius. |
| Inputs | Gather and build inputs, input log format 3 and, for the new rules, checkpoint format 5. (Step 4 took formats 2 and 4, for joins that place people.) Old recordings no longer replay. |

`DefaultRules` worlds have no people and no structures, so their simulation results must not change. The golden hash moves once, for the layout.

## Steps

One commit each. The game stays playable after every step.

1. **Report what happened to each player action.** Done: the resolvers' verdicts on player intents are in `TickReport`, and the server's guess at blocked moves is gone.
   - *Exit:* a feed that loses its plant is reported with its reason. No hash changes. Met: `TestReportCoversPhaseOutcomes` and `TestFailedFeedIsReported`.
2. **State for structures and wood**, with no rule using it. Done. Until step 3, a tick that puts anything in a structure's cell fails at commit.
   - *Exit:* the golden hash moves for the layout only. Checkpoint, replay and rollback tests cover structures. Met: the old layout still gives the old golden hash, and `structure_test.go` and `TestEncodePreservesStructures` cover the rest.
3. **Structures block.** Done. The corner rule in every phase and in the generator, structures in region inputs, and trees in the game world. Sending structures to players and drawing them moved here from step 6, since trees nobody can see would be invisible walls.
   - *Exit:* sequential, parallel and distributed runs match hash for hash in a world full of trees and walls. A creature enclosed by four walls never leaves and cannot be eaten from outside. The sparse-world tests still pass with trees. Met: `blocking_test.go` covers the rules, the shelter and the generators, and `TestDistributedAmongStructuresMatchesSequential` the workers. Trees now count as taken cells in the sparse-world test, so its limit on those went from 25% to 28%; game.md has the numbers.
4. **People replace player herbivores.** Done: spawning, removal on leaving, diet, being hunted and being feared, with a person sprite and new client texts. Space already eats a herbivore in reach, since hunting needs it.
   - *Exit:* a scripted session with joins, hunting, a death, a respawn and a leave replays to the same hash at every tick, including from a mid-session checkpoint. Met: `TestReplayReproducesSession`. [game-history.md](game-history.md#people) has what playing a person is like in numbers.
5. **Gather and build.** Done, in the engine only: the work phase, its inputs and the drawn tie-break ([spec](tick-semantics.md#work)). Players cannot send them until step 6.
   - *Exit:* a session that gathers, builds and takes down walls replays the same way. Two people who repeatedly contest a cell each win a fair share. Wood is conserved: every unit that leaves a tree or wall ends up with a person, in a wall, or lost by a documented rule. Met: `TestReplayReproducesBuildingSession` and `TestContestedWorkIsFair`. Wood is lost with people who die or leave, and when someone with full arms takes a wall down.
   Added before step 6, because nobody can build while one bite kills: people have hearts and grazing takes time. Done; see [Hearts and meals](game-history.md#hearts-and-meals).
6. **Server and client.** Done; see [Building](game-history.md#building).
   - Click a neighboring tree or wall to take wood, and an empty cell to build. The panel shows your wood.
   - Bots gather and build, so load tests cover the new inputs.
   - *Exit:* two browser tabs each build a shelter and see the other's walls. Bytes per player per tick are measured against step 4's baseline at 1000 bots, 1.9 KB. The earlier 0.96 KB was with most bots sharing a few hundred herbivores; people add to the population, and 1000 of them fill a quarter of a 64x64 world. Met: both shelters stood and each tab saw the other's, and building itself adds nothing measurable (2.8 KB with and without it). Hearts had raised the baseline to 2.8, and sending health only for the hurt brought it to 2.4.
7. **Playtest and tune**, with the results written up in game.md. The first round is done; see [First playtest](game-history.md#first-playtest). The slower pace, simpler controls, and [day and night](game-history.md#day-and-night) that came out of it are in. A second round is next.

## What the playtest should answer

- Do you build a second thing without being told to?
- Is a shelter worth its wood, and do you have a reason to leave it?
- Can you pen herbivores or trap a predator using only walls?
- Is hunting too easy? Simulated hunters with a human reaction time need about 5 ticks of chasing per herbivore, and one fills them for minutes.
- Is food alone too easy? A person with a plant inside a sealed shelter may be able to live there forever.
- Do trees and walls break the population limits, or starve predators at pens?

If nobody builds a second thing, fix that before adding anything else.

## Not in this slice

- **Doors.** You take a wall down and put it back. This is the likeliest first addition.
- **Planting and farming.** The rest of rung 2, next if walls are fun.
- **Weapons, dropped items, other materials, ownership, accounts and quests.**
- **Restarting the server without losing the world.** `cmd/simworld-game` starts a new world every time, so a restart loses every wall. The checkpoints and log needed to continue already exist. This should come straight after the slice.
