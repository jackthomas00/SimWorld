# Tick Semantics

## 1. Purpose

A tick is one atomic simulation transition from committed state S_t to committed state S_{t+1}.

The simulation must produce the same result when given the same initial state, configuration, seed, and ordered inputs, regardless of map iteration order or goroutine scheduling.

These rules define the initial single-process implementation. Distributed execution must preserve the same semantics.

## 2. State and Tick Numbering

- `World.Tick` identifies the most recently committed tick.
- A new world starts at tick `0`.
- Executing a tick transforms state S_t into S_{t+1}.
- Entity IDs are stable and unique within a world. `NextEntity` supplies IDs for newly created entities and must not wrap on overflow.
- Explicit IDs in an initial or loaded world must be unique across both creature and plant stores.
- Positions use zero-based coordinates: `0 <= X < Width` and `0 <= Y < Height`.
- Invalid dimensions or invalid initial state must be rejected before simulation begins.

### Structures and wood

A structure fills a whole cell. It is a tree, a wall, a door, an outcrop, a bed or a hearth, and has an entity ID. An outcrop holds a positive amount of stone and no wood, a bed or hearth non-negative amounts of both that are not both zero, and every other kind a positive amount of wood and no stone. A creature carries a non-negative amount of each.

- Structures are stored in their own ID slice and map, like creatures and plants, and share the world's entity IDs.
- At commit, no two structures share a cell, and no living creature or living plant is in a structure's cell, with one exception: the cell of a door or a bed may hold one living person.

**Doors** are walls that let people through. For a person, a door is an empty cell: they may step into it and stand in it, step diagonally past it, and reach or strike across it. For every animal, a door is a wall. So a person standing in a doorway can be bitten from outside, and one behind the door cannot. Nothing is placed, born, grown or built in a door's cell, whoever moves.

**Beds** block exactly as doors do. Two things set them apart: a [join](#external-inputs) may place a person in one, and they do not close a [room](#rooms).

**Hearths** block everyone, as walls do, and close rooms. People who eat plants next to one get [more out of them](#feeding).

**Structures block.** The rules, which every phase and the intent generator share:

- **Filled cells.** Nothing moves into, is born into, arrives in or grows in a structure's cell, except a person moving into a door or a bed.
- **The corner rule.** A cell diagonally next to another cannot be reached from it when both cells beside the diagonal hold structures that block the one reaching: any structure for an animal, and any but a door or a bed for a person. This applies to moving, eating (plants and prey), giving birth and work. Without it, walls that touch only at a corner would leak. With it, four walls around one cell are a closed shelter, and so are three walls and a door.
- Seeds are the exception to the corner rule: a plant may seed past a closed corner, but never into a structure's cell.
- Structures are not creatures, so they do not count toward crowd limits or herbivore spacing.
- Creatures sense over structures and do not plan a way around them. They do ignore food in a neighboring cell behind a closed corner; otherwise they would stand next to it and starve.
- The intent generator treats a door as a wall, also for hiding prey from a predator's sight by day. People's own generated intents are always dropped, since every person is controlled, so nothing in it needs to know that people pass doors.

Each phase uses the structures in the working state, and the generator those in S_t. Structures change when trees grow, before movement, and in the [work](#work) phase, after every phase that they block. A wall built or taken down in tick T therefore first matters to movement and eating in T+1.

#### Rooms

A cell is in a **room** when no animal could walk out of it: the cells an animal could reach from there, step by step and past no closed corner, are at most `MaxRoom` (100). Structures, water and the edge of the world close a room, and beds do not, so that a bed on open ground is in none. Creatures and plants do not matter. A doorway is part of no room.

Rooms are derived and not state. The tick uses them for one thing: immigrants do not arrive in one, because an animal that could not have walked in has not wandered in, and a closed home would otherwise get a predator inside now and then. In a world of at most `MaxRoom` land cells with any structure, the open world itself is a room, and nothing arrives.

Implementation details: `Rooms` in `internal/sim/rooms.go`. `Rooms.At` searches breadth first from the cell and gives up past the limit. Immigration looks only at the cells it drew, and only in worlds with structures.

**Trees** (`Rules.Trees`, off by default). `NewPopulatedWorld` starts with `Floor` trees. While fewer stand, `min(PerTick, Floor - standing)` cells are tried each tick, after immigration. Each attempt draws exactly two values, X then Y, from one stream (actor `0`, decision kind `10`, ordinal `0`). A tree with `Wood` wood grows there unless a structure, a living creature, a living plant or an earlier attempt holds the cell. With a fertility map, trees grow only on barren cells, so they stay out of the meadows. They never grow on rock.

**Outcrops** (`Rules.Outcrops`, off by default) are kept standing in the same way, right after trees, with their own stream (decision kind `17`) and `Stone` stone in each. They stand only on [rocky ground](#rock), so a world without rock has none. Nobody can build one.

Implementation details: `Structure` and `Creature.Wood` in `internal/sim/entity.go`, `cornerBlocked`, `structureCells` and `structureGrowth` (trees and outcrops) in `internal/sim/structures.go`, `validateStructures` in `internal/sim/validate.go`. `structureCells.filled` (any structure) decides placement and building, and `structureCells.blocks` and `structureCells.cornerBlocked`, which take the mover's kind, decide moving and reaching; `passes` holds the one exception, people in doors and beds. `GenerateRegion` accepts a person in the cell of a door or a bed and rejects any other creature in a structure's cell. Initial trees use the initial placement stream with ordinal `3` and initial outcrops with ordinal `4`, so a world without them is placed as before.


### Water

`WorldConfig.Water` (off by default) covers part of the world with lakes and rivers. They depend only on the seed, the world's size and those rules, so water is not state: it is neither hashed nor saved, and every process that has the config computes the same map. It is part of the config and not of `Rules` because restoring a state, validating a commit and generating intents on a remote worker all need it, and all of them have the config.

- **Nothing is in the water.** No living creature, living plant or structure may be there; a commit or a restore with one fails. Every placement treats water as filled: moves, births, seedlings, sprouts, arrivals, trees, spawns, building, planting and initial placement. A move into water is rejected with its own reason, and so is work on a water cell.
- **The corner rule** counts water as filled, for everyone.
- **Water hides nothing.** It does not block a predator's sight by day.
- **Animals ignore food across water.** Creatures walk straight at food and plan no way around, so one that went for a plant on the far bank would stand there and starve. Food counts as across water if water is on the straight line to it, or closes a corner on it. That is the line of sight used by day, with water in place of structures. Animals still run from threats across water.
- **All land is connected.** Nobody is ever placed where water keeps them from the rest of the world.

Implementation details (`internal/sim/water.go`): two noise maps are drawn as the fertility map is, with lattice points every `Scale` cells and values in `[0, 1024)`: one for lakes (decision kind `14`) and one for rivers (`15`). As there, the decision ordinal is the point's index, `j*columns + i`. A cell is water where the first map is below `Lakes`, or where it is below `Reach` and the second is less than `Rivers` away from 512. So rivers run out of lakes and dry up. Then:

1. Land is split into pieces of cells joined along their sides. Pieces of fewer than 24 cells, other than the largest, become water. Of pieces equally large, the first in row-major order counts as the largest.
2. A breadth-first search from all land at once, in row-major order and visiting up, left, right and down, gives every water cell its nearest piece and its distance from land. Two neighboring cells of different pieces are a crossing, as long as their distances together.
3. Crossings are taken by length, then in row-major order, skipping pieces that are already joined. The water cells on a taken crossing's way become land: a ford.

A map is kept in memory for the last 64 worlds used. Worlds with water have at most 2^26 cells.

### Rock

`EnvironmentRules.Fertility.Rock` (off by default) makes patches of the dry land rocky. Like fertility and water, rock depends only on the seed, the world's size and the rules, so it is not state.

- **Nothing grows there by itself**, whatever the fertility, also in a world without a fertility map: no seedlings, sprouts, initial plants or trees. People can plant there, as they can on any ground.
- **Outcrops stand there and nowhere else.**
- It is ground like any other to walk and build on.

Implementation details (`internal/sim/rock.go`): a noise map is drawn as the fertility map is, with lattice points every `Scale` cells (decision kind `16`). `Share` is how much of the dry land is rocky, out of 1000. The level is the highest at which at least `ceil(dry cells * Share / 1000)` dry cells are at or above it, and those cells are the rock. So every world has rock, and slightly more than `Share` of it, since cells at the same level go together. The intent generator does not read rock, so it is not part of a region's task.

## 3. Transition Rules

Each tick executes the following phases in order:

1. **Snapshot:** Capture the immutable committed state S_t. No changes are visible to readers during the transition.
2. **Inputs** (see [External Inputs](#external-inputs)): Validate the tick's external inputs against S_t and apply accepted control changes to the working state.
3. **Environment:** Apply scheduled environmental changes, such as plant growth, to the private working state.
4. **Intent generation:** Each eligible entity chooses its action using the immutable snapshot S_t, not the post-environment working state. Intent generation must not mutate the world. Accepted player intents are merged with the generated ones.
5. **Movement:** Resolve movement intents. Moves outside the world bounds are rejected. Conflicting moves are resolved deterministically.
6. **Feeding:** Resolve feeding intents against the post-movement working state.
7. **Reproduction:** Resolve reproduction intents against the working state. New entities receive unique IDs in deterministic order.
8. **Work:** Resolve people's gathering and building, in a drawn order. See [Work](#work).
9. **Cleanup:** Physically remove dead or depleted entities from entity stores. Enforce entity and world invariants.
10. **Commit:** Publish the completed state and advance `World.Tick` by one.

If a phase fails, abort the tick and retain the previously committed state.

## 4. Action Ordering and Conflict Resolution

- Entity iteration order must never depend on Go map iteration order. Process entities in ascending `EntityID` order unless a phase specifies another explicit ordering.
- Intents are resolved by phase, then by an explicitly defined action priority, then by ascending actor ID. The work phase is the exception: it draws its order.
- Each actor may have at most one accepted action per applicable phase. An actor may have one accepted movement action, one accepted feeding action and one accepted work action in the same tick, provided it remains alive and eligible when each action is resolved.
- An intent that is no longer valid when resolved is rejected.
- Random decisions must use the simulation PRNG defined in [Deterministic Randomness](#deterministic-randomness). Do not use package-global randomness.
- All tie-breaking rules must be explicit. Scheduler timing, goroutine completion order, and map iteration must not influence outcomes.



### Death and Depletion

An entity that becomes dead in the working state is immediately ineligible for subsequent actions. Physical removal from entity stores occurs during cleanup. Dead entities are not removed midway through intent generation.

Occupancy and resource availability are released at the points defined by the phase rules:

- A creature that dies during movement no longer blocks movement once movement resolution completes.
- A creature that dies during feeding cannot reproduce.
- A plant depleted during feeding cannot be fed upon again.
- Dead or depleted entities are physically removed during cleanup.



### External Inputs

**Status: implemented. Specified for game slice G1 ([game-history.md](game-history.md)); G2 replaced player-controlled herbivores with people.** The scheduler and the HTTP API do not take inputs yet. That comes with the game server.

Implementation details (`internal/sim/inputs.go`, `World.StepWith` in `internal/sim/transition.go`):
- `StepWith(TickInputs)` runs a tick with inputs and returns a `TickReport`. `Step()` is `StepWith` with no inputs.
- A tick with no inputs, in a world with no controlled creature, skips input checks and the merge entirely, so it costs nothing extra.
- `applyInputs` runs right after the two copies of S_t are made, before aging. It sorts a copy of the inputs, so the caller's slices are untouched.

External inputs let players act in the world. A tick is a pure function of the config, the rules, the behavior rules, S_t and the tick's inputs. A tick with no inputs, in a world where no creature is controlled, produces the same result as a tick before this feature, apart from the new field in the state layout.

#### Controllers

- Each creature has a `Controller`, a `PlayerID` (unsigned 64-bit). `0` means the creature is driven by the intent generator.
- Player IDs are assigned by the game layer. The engine only compares them.
- `Controller` is part of the state. It is hashed, cloned, validated and checkpointed.
- New invariant: no two living creatures share a nonzero controller.
- New invariant: every living person (`KindPerson`) has a nonzero controller, and no other kind has one. Players play people, and a person exists only while a player controls it.
- A person who dies is removed at cleanup as usual, with the wood they carried. From the next state on, its player controls nothing.

Implementation details: `Creature.Controller` is a `PlayerID`, and `NoPlayer` is `0` (`internal/sim/entity.go`). `validateState` rejects two living creatures that share a nonzero controller, a living person without one, and any other living creature with one. A dead creature awaiting cleanup is not checked, because control belongs to the living. `clone` copies creatures by value, so it needs no change. In checkpoint JSON and API responses, the field is `controller`.

#### Inputs

| Input | Fields | Effect |
| --- | --- | --- |
| Join | player | The engine places a new person for the player, who acts from S_{t+1} on. |
| Release | player | The player's person is removed from the world, with the wood and seeds they carry. |
| Intent | player, and one move, feeding, gather, build, plant or store intent | An action for the player's person in this tick. |

**Every input is validated against S_t, and control changes take effect in S_{t+1}.**
- A person placed by a join in tick t is not in S_t. Its player's intents are accepted from tick t+1 on, and nothing the generator does in tick t takes the person into account, though it does hold its cell.
- A release works the same way: the player's intents of tick t are still checked against S_t, where the person exists, and then fail in their phase as a dead actor's.

Because of this, intent generation and input validation read the same immutable S_t, and joining costs one tick of latency.

**Canonical order.** Inputs are sorted before validation, so submission order never matters:
- joins by player ID;
- releases by player ID;
- intents by kind (move, feed, gather, build), then actor ID, then the fields the kind's resolver sorts by, then player ID.

Rejections are reported in this order, and the input log stores inputs in this order.

#### Control changes

Control changes are checked in canonical order:

- A player may submit at most one control change (a join or a release) per tick. If a player submits more, all of that player's control changes are rejected. This guards against a caller that sends contradictory inputs. It is not a rule for contention between players.
- A join is valid if the player ID is nonzero and the player controls no creature in S_t.
- **A join may name a cell** (`Join.At`). The person is placed there if the cell is in bounds and dry and holds no living creature and no structure in S_t, or if it holds a bed and no living creature. Otherwise, or without a name, the engine picks the cell. Naming one is a wish, so it is never a reason to reject a join, and `SpawnClearance` does not apply to it. What cells players may wish for is up to whoever submits the joins. For each valid join:
  - The cells the engine picks from are those with no living creature and no structure in S_t. A plant does not matter. They form two lists, each starting in row-major order: cells with no living predator within `PersonRules.SpawnClearance` (Chebyshev distance), and the rest. A bed is in neither: a person is placed in one only by name.
  - Valid joins are served in canonical order (ascending player ID). Each draws exactly one value from its spawn stream: world seed, S_t's tick, actor `0`, decision kind `11`, and as ordinal the join's index among all of the tick's joins in canonical order, counting from `0`. It draws also when it gets the cell it names, so its name does not change its own stream or anyone else's.
  - A join that names a cell takes it out of the lists, or takes the bed. One served later that names the same cell is placed by its draw.
  - Any other join takes the cell at index `draw mod length` of the first list while it has cells, and then of the second. The list's last cell takes the place of the one removed. Two joins in one tick therefore never get the same cell.
  - The draw is taken even when no cell remains. Such a join is rejected as "no free cell for a new person". ID order matters only here and when two joins name the same cell.
  - A person starts with `PersonRules.Energy` energy, `PersonRules.Health` health, no wood, age `0` and version `0`. IDs are allocated in the same order, before anything else in the tick allocates one, and proven free first: a failed allocation aborts the tick. Rejected joins consume no ID.
  - In a world whose `PersonRules.Energy` is `0`, every join is rejected as "this world takes no people".
- A release is valid if the player controls a person in S_t. The person dies at once: they neither act nor hold their cell in that tick, nobody can eat them, and cleanup removes them.
- Accepted control changes are applied to the working state before the environment phase. They do not change that tick's intent generation, which reads S_t.

Implementation details: `PersonRules` and the candidate cells are in `internal/sim/people.go`. Decision kind `7`, which assigned a joining player a herbivore before people existed, is retired and must not be reused.

#### Player intents

- A player intent is accepted for the merge if all of these hold:
  - the player ID is nonzero;
  - the actor exists and is alive in S_t;
  - the actor's controller in S_t is the player.
- A plant-feeding intent (its target is a plant in S_t) must request no more than `PersonRules.Bite`.
- When `PersonRules.Full` is positive, any feeding intent of a person whose S_t energy is at least that is rejected as "already full". One meal, a herbivore above all, may carry a person past the level.
- Gather and build intents pass these same checks and no others. They are not merged with generated intents, because only players make them. They go straight to the [work](#work) phase, so generators and distributed workers know nothing of them.
- These checks decide who may act. Whether an action succeeds is decided by the resolvers, exactly as for generated intents: bounds, reach, energy, conflicts, and the rule that all of an actor's duplicate intents of one kind are rejected. A creature that dies in metabolism after its intent was accepted is rejected by the resolvers, as today.
- **Movement has an adjacency rule for every actor** (implemented; see [Movement](#movement)). The destination must be within Chebyshev distance 1 of the actor's current cell. This stops a player from moving a creature more than one cell per tick. The generator already moved only to neighbors, and the golden hash did not change when the rule landed.
- Resolver tie-breaks are unchanged in G1. When two players' creatures contest a cell or a plant, the lower creature ID still wins. G1 accepts this. Work, which players do contest directly, has a [drawn order](#work) instead. A fairer rule for the rest is an open decision for the first mechanic in which players fight each other ([game-history.md](game-history.md)).

#### Intent generation and merge

- The generator skips every creature whose controller in S_t is nonzero. It produces no intents for such a creature and draws no random values for it.
  - Streams are keyed by actor, so the draws of every other creature are unchanged.
  - Controlled creatures are still visible to other creatures: predators hunt people as they hunt herbivores, and herbivores flee them.
  - Region inputs carry the field, so `GenerateRegion` skips controlled creatures in the same way.
  - Implemented in `generateFor` (`internal/sim/behavior.go`), which the sequential, parallel and region generators all use. `TestGeneratorsSkipControlledCreatures` checks that, for all three, controlling a herbivore and a predator removes exactly their intents and leaves every other creature's intents unchanged.
- **A generated intent whose actor is controlled in S_t is dropped** before the merge. The behavior generator never produces one, but a custom generator or a faulty distributed worker might, and a player's creature must act only on its player's intents.
- Accepted player intents and the remaining generated intents are concatenated per kind and sorted by actor ID. The two actor sets are disjoint, because generated intents for controlled creatures are dropped and player intents require control. The merged intents are therefore the same whichever generator runs: sequential, parallel or distributed.

#### Rejections and failed ticks

- Every input gets an outcome in the `TickReport`, in canonical order: accepted, or rejected with a reason. An accepted join also reports the creature it was assigned, and an accepted release reports the creature it gave up. An accepted feeding reports the energy gained, and an accepted gather the wood. The report also lists the tick's bites on people (`TickReport.Bites`), which answer no input.
- A player intent's outcome has two parts: the verdict of the input checks, which decide who may act, and, for an intent that passed them, the verdict of the phase that resolved it (a lost cell, a plant out of reach), exactly as for a generated intent. The action happened only if both accepted it.
  - Implemented as `IntentOutcome` (`Accepted`, `Succeeded`, `Reason`). `step` copies each phase's verdicts into the report, matched by actor. That is enough because all of a controlled creature's intents come from its player, and a resolver rejects every one of an actor's duplicates alike.
- A rejection does not fail the tick, and reports are not part of the state or its hash.
- A failure, such as an invariant violation or an overflow, still aborts the tick and leaves the committed state unchanged. The inputs of an aborted tick are not applied and not logged. The caller may submit inputs again for the retried tick.

#### Input log and replay

- Each committed tick appends one record to the log:
  - S_t's tick;
  - every submitted input in canonical order, rejected ones included, so that replay derives the same rejections;
  - the hash of S_{t+1}.
- Ticks without inputs get a record too. A gap in the log is then always detectable, and every record checks one state hash.
- Replay from a checkpoint at tick N skips records for ticks before N, so one log serves every checkpoint taken during it. The remaining records must start at tick N and be consecutive.
- After each replayed tick, the resulting hash must equal the record's. A mismatch stops the replay with an error naming that tick. The replaying world has already committed the diverged tick and should be discarded.
- **The replay guarantee:** a checkpoint taken at tick N, plus the log from tick N on, reproduces the live run's hash at every tick.

Implementation details:
- **Recording and replay** (`internal/sim/replay.go`):
  - `World.StepRecorded(inputs)` runs a tick like `StepWith` and returns its `TickRecord` (S_t's tick, the canonical inputs, the hash of S_{t+1}). The record is built under the same lock as the tick. A failed tick returns no record.
  - `sim.Replay(world, records)` returns the number of ticks that matched. It fails with `ErrLogGap` when the records do not continue from the world's tick, and with `ErrReplayDiverged` on a hash mismatch.
- **The log file** (`internal/inputlog`):
  - JSON Lines, format version `6`: a header line with the format and world ID, then one line per record with its tick, hex hash and inputs.
  - `Create` refuses an existing path and syncs the header and the directory entry. `Append` writes each record as one write ending in a newline and refuses a tick that does not follow the previous one. Records are durable only after `Sync`.
  - **How often to sync is left to the caller,** because it decides how many ticks a crash may lose. That is a game-layer decision.
  - `Load` rejects an unknown format, malformed lines, bad hashes and non-consecutive records. A final line without a newline is a write the crash interrupted: `Load` drops it and sets `Log.Torn`, because that tick was never durable.
- **Not built yet:** reopening an existing log to keep appending after a restart, and replay from the CLI. Both come with the game server.

#### Layout change

Implemented.

This is the history of the state layout. The current hash domain tag is `simworld/state/v7` (v6 added food and v7 tools) and the current checkpoint `Format` is `18`. Formats 4 to 10 changed the rules stored beside the state (in 4 people came and `AgingRules.SpareControlled` went; 5 added `Rules.Work`; 6 added people's health and healing and `FeedingRules.PersonBiteEvery`; 7 added `FeedingRules.PersonStrike`; 8 added `BehaviorRules.Night`; 9 added `WorkRules.DoorWood`; 10 added `BehaviorRules.HerbivoreEscapeSteps` and `BehaviorRules.Stroll`), not the state's layout, so the hash tag and the golden hash stayed. Doors are a new value of a structure's kind, which the hash already covers. Input logs moved to format 2 with checkpoint format 4, because a join now means something else and player births are gone, to format 3 with 5, for gather and build inputs, to format 4 with 9, for the kind a build asks for, to format 5 with 11, for plant inputs, to format 6 with 13, to format 7 with 14, because logs hold state hashes, and to format 8 with 15, for the cell a join may name. Beds changed the layout no more than doors did: checkpoint format 15 marks the new kind and `WorkRules.BedWood` and `BedStone`, and the worker protocol moved to 14 for the kind. Hearths did the same: checkpoint format 16 marks the kind, `WorkRules.HearthWood` and `HearthStone` and `FeedingRules.RawShare` and `CookedShare`, with worker protocol 15.

Checkpoint format 13 and input log format 6 changed no layout. They mark the change to how random streams are derived (see [Deterministic Randomness](#deterministic-randomness)): an older file would load, but its world would not go on as it did, and its log would not replay. The worker protocol (12) and the region task hash (v11) moved for the same reason. The golden hash changed because every simulation result did.

**Version 5: stone.**

- Each creature and each structure encodes `Stone` as an i64 after its wood. Checkpoint format 14 goes with it, and also added `WorkRules.StoneCarry`, `Rules.Outcrops` and `FertilityRules.Rock`. The region task hash (v12) and the worker protocol (13) moved because they carry creatures and structures.
- The golden hash changed because the layout did, not the rules. With the new rules and the version 4 layout, the golden run still produced the old golden hash.

**Version 4: seeds.**

- Each creature encodes `Seeds` as an i64 after its wood. Checkpoint format 11 goes with it, and also added the seed fields of `WorkRules`. Checkpoint format 12 added `WorldConfig.Water` and left the state hash as it was, since water is not state.
- The golden hash changed because the layout did, not the rules. With the new rules and the version 3 layout, the golden run still produced the old golden hash.

**Version 3: structures and wood.**

- Each creature encodes `Wood` as an i64 after its health. Structures follow the plants: a count, then each structure's ID, kind, position, wood and version, in ID-slice order.
- Older checkpoints are rejected, as below.
- The golden hash changed because the layout did, not the rules. The golden run's final state, encoded with the version 2 layout, still produced the old golden hash.

**Version 2: controllers.**

- Each creature encodes `Controller` as a u64 after its position.
- A version 1 checkpoint is rejected with `ErrFormat` and not migrated. Loading it would require keeping the version 1 encoding just to verify old files, and the project has no saved runs worth that.
- The golden hash changed because the layout did, not the rules. This was checked when the change landed: the golden run's final state, encoded with the version 1 layout, still produced the old golden hash, so every field of every entity was unchanged.
- The generator skip landed in the same change. It does nothing while every controller is `0`.

### Movement

At commit, multiple living creatures must not occupy the same cell. Movement resolution uses deterministic dependency resolution, not literal sequential mutation:

1. Collect all movement intents that are valid against the movement-phase starting state.
2. Resolve destination conflicts by keeping only the lowest actor ID for each destination cell.
3. Build dependencies where a winning move into an occupied cell requires the current occupant to vacate.
4. Accept a movement chain if it terminates in an empty cell and every move in the chain won its destination conflict.
5. Reject cycles, including two-creature swaps.
6. Apply all accepted moves simultaneously to the working state.


| Situation                                | Initial rule                                                                               |
| ---------------------------------------- | ------------------------------------------------------------------------------------------ |
| Move into an empty cell                  | Allowed                                                                                    |
| Move to a cell that is not a neighbor    | Rejected                                                                                   |
| Move into an occupied cell               | Allowed only when the occupant is part of an accepted movement chain that vacates the cell |
| Two creatures target the same empty cell | Lowest actor ID wins                                                                       |
| Two creatures swap cells                 | Rejected                                                                                   |
| Creature moves onto a plant              | Allowed                                                                                    |
| Creature dies during movement            | Its cell becomes available after movement resolution completes                             |


The movement-phase starting occupancy is determined before any moves are applied. For example, if creature `10` moves into creature `20`'s cell and creature `20` has a winning move into an empty cell, both moves may be accepted and then applied together. If the dependency chain cannot be proven to terminate in an empty cell, the dependent moves are rejected.

If an accepted move causes the actor to die, the move still resolves as part of the simultaneous movement application. The dead actor's final cell is treated as unoccupied for later phases, but the actor remains in the entity store until cleanup.

Implementation details (`resolveMovement` in `internal/sim/movement.go`):

- Intents are sorted by actor ID, then destination X, then destination Y, so the result never depends on submission order.
- An intent is rejected before conflict resolution if any of these hold:
  - its actor submitted more than one movement intent (all of that actor's intents are rejected);
  - the actor is unknown or already dead;
  - the destination is out of bounds;
  - the destination equals the actor's current cell;
  - the destination is not one of the actor's eight neighbors (Chebyshev distance greater than 1);
  - a structure fills the destination, or structures close the corner to it (see [Structures and wood](#structures-and-wood)).
- A rejected intent never takes part in conflict resolution, so a far move cannot win or block a cell.
- The generator only produces moves to neighbors. The adjacency check exists for other intent sources, such as players or distributed workers.
- Only living creatures occupy cells in the starting occupancy. Creatures that were already dead do not block movement.
- Every winning move depends on at most one other winning move: the one belonging to the occupant of its destination. Each chain is followed until it reaches an empty cell (all moves accepted), an occupant without a winning move (all moves rejected as blocked), or a cycle (all moves in the cycle rejected). Positions are not mutated until every intent has a verdict.
- Every cell in a cycle is claimed by a member of that cycle. A move from outside the cycle into one of its cells therefore loses the destination conflict.
- Each accepted move charges a flat `MovementRules.EnergyCost`, which must be non-negative. Rejected moves are free. If the cost brings energy to zero, the creature dies in its destination cell.
- Once all accepted moves are applied, occupancy is recomputed from living creatures only and returned to later phases. This is the point where cells belonging to creatures that died during movement are released.

### Feeding

Feeding conflicts are resolved separately from basic action validity:

- An actor cannot have more than one accepted feeding action in a tick.
- Food energy and prey availability are tracked in the private working state.
- Plant feeding: Multiple actors may target the same plant. Each feeding intent is resolved in order against the plant energy remaining at that moment.
- Plant feeding succeeds only if the plant has at least the full requested amount. If the remaining plant energy is less than the requested amount, the intent is rejected. Partial plant feeding is not allowed in the initial rules.
- A plant depleted during feeding cannot provide energy again later in the same tick.
- Prey feeding: Only one successful consumption can kill and consume a given prey creature. Once a prey creature has been successfully consumed, later feeding intents targeting that prey are rejected.
- People are the exception: a bite takes one health, and only the bite that takes the last one kills and consumes them. See the wounds rule below.
- A creature that becomes dead during feeding is immediately ineligible for later feeding intents and reproduction.

Implementation details (`resolveFeeding` in `internal/sim/feeding.go`):

- Intents are sorted by actor ID, then target ID, then amount, and resolved one at a time in that order. Each intent is fully validated before any of its effects apply, and its effects are visible to every later intent.
- An actor that submitted more than one feeding intent has all of them rejected.
- Diet: herbivores eat plants, predators eat herbivores and people, and people eat plants and herbivores. Every other pairing is rejected.
- Reach: the target must be in the actor's cell or one of its eight neighbors (Chebyshev distance at most 1). With `FeedingRules.PersonStrike` at `2`, a person also reaches prey at distance 2, if some cell between them holds no structure but perhaps a door, and neither step through it crosses a closed corner. "Between" means inside the rectangle the two span, so a strike never goes around a wall; creatures do not block it. Otherwise it is rejected as a blocked corner. Plants and predators keep a reach of 1. `0`, the default, and `1` mean neighbors only, and any other value fails the tick.
- Each accepted intent charges a flat `FeedingRules.EnergyCost`, which must be non-negative. The actor needs strictly more energy than the cost, so feeding never kills the creature that feeds. Rejected intents are free.
- Plant intents carry a positive `Amount`. The plant must hold at least that much energy; a plant drained to zero is depleted.
- What a person gets of a plant: the plant gives up the whole `Amount`, and the person gains `FeedingRules.RawShare` percent of it, rounded down, or `CookedShare` percent when a hearth stands in one of their eight neighboring cells and not past a closed corner. The rest is lost. `0`, the default, means all of it, and a share outside 0 to 100 fails the tick. A bite so small that it rounds to nothing is accepted and gains nothing. Seeds go by the whole bite. Where the plant stands does not matter, only where the person does. Herbivores always get all of a plant, and people all of their prey.
- Prey is consumed whole: the eater gains all of the prey's current energy, including anything the prey ate earlier in the same phase, and the prey dies.
- Wounds: an accepted bite on a person with more than one health takes one health and nothing else. The person keeps their energy and can still act, and the predator gains nothing, though it pays `EnergyCost`. Several predators may bite one person in a tick. With one health left, a person is prey like any other. `DefaultRules` gives people one health, so there every bite kills.
- Bite spacing: when `FeedingRules.PersonBiteEvery` is `n` > 1, a predator can bite people only in ticks where `(tick + predator ID) mod n` is `0`, with each term reduced mod `n` first so the sum cannot overflow. At other times the intent is rejected as "between bites", checked last. `0`, the default, and `1` mean every tick; a negative value fails the tick. Other prey is not affected. The generator does not know about the spacing: a predator next to a person keeps trying, and so stays there.
- An energy overflow on the actor is treated as an invariant violation and aborts the tick.



### Reproduction and IDs

Reproduction intents are resolved in deterministic order. Candidate births are first validated and conflict-resolved without allocating IDs. Rejected births do not consume IDs.


| Condition                                                                   | Result                                                                    |
| --------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| Parent is dead, became dead earlier in the tick, or lacks sufficient energy | Reject reproduction intent                                                |
| Offspring position is invalid or occupied                                   | Reject reproduction intent                                                |
| Two offspring target the same cell                                          | Lowest parent actor ID wins unless a narrower phase rule is defined later |
| `NextEntity` is zero or already in use                                      | Treat as an invariant violation and abort the tick                        |
| The next ID cannot be allocated without overflow                            | Abort the tick                                                            |
| A valid reproduction loses a conflict                                       | Reject that reproduction without partial effects                          |
| The parent is crowded (its kind's `CrowdLimit` is reached)                 | Reject reproduction intent                                                |


After valid births are selected, accepted births allocate IDs in ascending parent actor ID order unless a narrower phase rule is defined later. Each accepted birth receives the current `NextEntity` value, then `NextEntity` increments by one. If allocation encounters an invariant violation or overflow, the tick aborts and the previously committed state is retained.

Implementation details (`resolveReproduction` in `internal/sim/reproduction.go`):

- Intents are sorted by parent ID, then destination X, then destination Y. A parent that submitted more than one reproduction intent has all of them rejected.
- Each creature kind has its own `BirthRules` in `ReproductionRules`; both kinds' rules are validated at the start of the phase. A parent whose kind has no birth rules is rejected.
- The parent must exist, be alive, and have strictly more energy than its kind's `EnergyCost`, so reproduction never kills the parent.
- When its kind's `CrowdLimit` is positive (at most `8`), the parent must have fewer than `CrowdLimit` living creatures, of any kind, in its eight neighboring cells, or the intent is rejected as "too crowded". Neighbors are counted in the post-feeding state before any birth of the tick, so births in the same tick never crowd each other. This is checked after energy and before the offspring cell. A limit of `0` means no limit, which is the default.
- The offspring cell must be in bounds, adjacent to the parent (Chebyshev distance at most 1), and free of living creatures in the post-feeding state. Creatures that died earlier in the tick do not block it, and plants never block it.
- Pass 1 validates intents and resolves cell conflicts without allocating IDs. Pass 2 first verifies every ID from `NextEntity` to `NextEntity + accepted - 1` is unused and that `NextEntity` can advance past them without reaching the reserved value `MaxUint64`, and only then mutates state. A failed allocation check leaves the working state untouched.
- Newborns copy the parent's kind and start with that kind's `OffspringEnergy` and `OffspringHealth` (both must be positive), age `0`, and version `0`.

### Work

People take wood and stone from structures, build walls and doors with wood and beds and hearths with both, and plant seeds. `WorkRules` (`Rules.Work`) sets the most wood or stone taken in one action (`Gather`), the most a person can carry (`Carry`), what a wall costs (`WallWood`) and what a door costs (`DoorWood`; `0` means doors cannot be built, and it may not exceed `Carry`). A `Gather` of `0` turns the phase off, and every gather, build and planting is rejected. `DefaultRules` has `1`, `10`, `2` and `3`, which change nothing in a world without people.

`StoneCarry` is the most stone a person can carry, apart from their wood; with `0` nobody can take any. `DefaultRules` has `10`. A bed costs `BedWood` wood and `BedStone` stone, at most what a person can carry of each, and cannot be built when both are `0`. `HearthWood` and `HearthStone` are the same for a hearth. `DefaultRules` has `4` and `8` for a bed and `4` and `6` for a hearth.

Three more fields are about seeds: the most a person can carry (`SeedCarry`; `0` means a world without seeds or planting, and the other two are then not checked), the smallest bite of a plant that gives one (`SeedBite`), and what a planted seedling starts with (`SeedlingEnergy`). `SeedlingEnergy` must be positive and less than `SeedBite`: otherwise eating a fresh seedling would give back its seed, and planting and eating in turn would be food from nothing. `DefaultRules` has `5`, `3` and `1`.

**Order.** This is the one phase not resolved in actor ID order, because players contest it with each other and the lower ID would win every time. Each actor with a gather, build, planting or use of a store draws exactly one value (decision kind `12`, ordinal `0`, S_t's tick), whether or not the action is valid. Actions are resolved one at a time, lowest draw first, with the lower actor ID breaking equal draws. Each sees what the ones before it left.

**Who may work.** The actor must exist, be alive and be a person. Each gets one action per tick: with more, gathers, builds, plantings and uses of a store counted together, all are rejected as duplicates. Actors work from where movement left them. Work costs no energy.

**Gathering** takes wood from the target structure, or stone from an outcrop:

- The structure must stand in a neighboring cell and not past a [closed corner](#structures-and-wood).
- The person gets `min(Gather, what the structure holds, the room they have for it)`. With no room for wood, a tree cannot be gathered from, and with none for stone, an outcrop cannot.
- A bed or hearth gives up its wood first, and stone once it has no wood.
- What people built gives up `min(Gather, what it holds)` however much room the person has, and what they cannot carry is lost. Otherwise someone with full arms could be walled in for good.
- A store cannot be taken down.
- A person with a tool (`Creature.Tool`, the uses left) takes `ToolFactor` times as much per action, from structures and plants alike, and each such action wears it by one. A `MakeIntent` turns `ToolWood` and `ToolStone` the person carries into a tool with `ToolUses`, if they have none. It is the tick's one work action. `DefaultRules` has no tools.
- Aimed at a plant, it harvests: up to `Harvest` energy leaves the plant and `HarvestShare` percent of it becomes food the person carries, at most `FoodCarry`. The harvest that leaves a grown plant with less than `SeedBite` brings `HarvestSeeds` seeds. `DefaultRules` has no harvesting.
- A structure with nothing left is removed at once, so a later action in the same phase may build there. Anyone may take down anything built, also the door or bed they stand in, which leaves them standing on open ground.

**Stores** hold food, wood and stone, also none. Only a new world has them. A `StoreIntent` puts amounts in, or takes them out where they are negative, all or nothing, from a neighboring cell not past a closed corner. Food carried is eaten with a feeding aimed at oneself, in the feeding phase.

**Building** puts a wall, a door, a bed or a hearth on a cell. `BuildIntent.Kind` says which: `StructureWall`, or `0`, means a wall, `StructureDoor` a door, `StructureBed` a bed and `StructureHearth` a hearth. Any other kind is rejected, and so is one this world has no price for. The structure holds what it costs, and the person pays that much:

- The cell must be in bounds, next to the actor and not past a closed corner, with no structure and no living creature in it, the actor included.
- Living plants in the cell are destroyed.
- The structure gets the next entity ID, in the order actions are resolved. Rejected builds consume none. A failed allocation aborts the tick.

**Seeds come from eating.** Right after the feeding phase, each living person whose accepted bite took at least `SeedBite` from a plant gets one seed, if they hold fewer than `SeedCarry`. With no room there is no seed. The plant gives up no more than the bite. Prey gives none, and only people get them. A seed can be planted in the tick that brought it.

**Planting** spends one seed and puts a plant with `SeedlingEnergy` on a cell:

- The cell must be in bounds, next to the actor and not past a closed corner, with no structure (doors included), no living creature, the actor included, and no living plant in it.
- **Fertility does not matter.** The fertility map limits where plants spread by themselves. A planted plant is like any other from then on: it grows, and its own seedlings need fertile ground.
- The plant gets the next entity ID, as a built structure does.

**Seeds are conserved.** They enter only with bites, and leave only by being planted or with people who die or leave.

**Wood is conserved.** It enters the world only in new trees. It leaves only with people who die or leave, and from what people built when it is taken down by someone without room for it. The same goes for stone, which enters with outcrops.

Implementation details: `gainSeeds` and `resolveWork` in `internal/sim/work.go`. Outcomes are in `TickReport.Gather`, `TickReport.Build` and `TickReport.Plant`. `TestContestedWorkIsFair` checks the shares of two and three people contesting a cell or the last wood of a tree, and `TestReplayReproducesBuildingSession` accounts for all wood and seeds after every tick of a session and replays it.

### Deterministic Randomness

The simulation PRNG is PCG-XSH-RR 64/32. Each entity decision uses an independent per-decision stream initialized from the world seed, tick number, actor ID, decision kind, and decision ordinal.

All arithmetic in this section uses unsigned 64-bit wraparound unless a narrower type is stated. Right shifts are logical right shifts.

Decision-kind IDs are stable:


| Decision kind       | ID  |
| ------------------- | --- |
| Movement intent     | `1` |
| Feeding intent      | `2` |
| Reproduction intent | `3` |
| Plant seeding       | `4` |
| Plant sprouting     | `5` |
| Initial placement   | `6` |
| Join assignment (retired; do not reuse) | `7` |
| Fertility map lattice | `8` |
| Lake map lattice | `14` |
| River map lattice | `15` |
| Rock map lattice | `16` |
| Outcrop growth | `17` |
| Immigration | `9` |
| Tree growth | `10` |
| Person spawn (see [External Inputs](#external-inputs)) | `11` |
| Work order (see [Work](#work)) | `12` |
| Stroll bout (keyed by a bout number in place of the tick) | `13` |

Sprouting, initial placement, person spawns, the terrain maps, immigration and the growth of trees and outcrops are not per-entity decisions. They use actor ID `0`, which is never a valid entity ID, as the world's own actor.


The decision ordinal is a zero-based unsigned 64-bit integer. If an entity can make only one decision of a given kind during a tick, the ordinal is `0`. If an entity can make multiple same-kind decisions in one tick, the ordinal must be assigned by an explicit deterministic rule for that decision kind.

Seed derivation uses SplitMix64:

```text
splitmix64(z):
    z = z + 0x9e3779b97f4a7c15
    z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
    z = (z ^ (z >> 27)) * 0x94d049bb133111eb
    return z ^ (z >> 31)
```

The seed tuple is encoded as unsigned 64-bit values in this exact order: world seed, tick number, actor ID, decision-kind ID, decision ordinal. To derive a PCG stream:

```text
initial_state = 0
for value in seed_tuple:
    initial_state = splitmix64(initial_state + value)

stream = splitmix64(initial_state)
pcg_state = 0
pcg_inc = (stream << 1) | 1
pcg_advance()
pcg_state = pcg_state + initial_state
pcg_advance()
```

Each value is mixed into everything before it before the next is added, so the result depends on every value and on their order. Two different tuples share a stream only by a 64-bit coincidence.

Until checkpoint format 13, the values were only added together and mixed at the end. Tuples with equal sums then had the same stream: actor 5 at tick 10 drew what actor 6 drew at tick 9, and neighboring seeds had the same fertility map, moved over by one lattice point.

PCG advancement and output use:

```text
pcg_advance():
    old_state = pcg_state
    pcg_state = old_state * 6364136223846793005 + pcg_inc
    xorshifted = uint32(((old_state >> 18) ^ old_state) >> 27)
    rot = uint32(old_state >> 59)
    return uint32((xorshifted >> rot) | (xorshifted << ((-rot) & 31)))
```

`uint32(x)` keeps the low 32 bits of `x`.

Decision code must consume a fixed, documented number of random draws for each decision kind. Rejection, conflicts, and later phase outcomes must not change how many draws were consumed during intent generation.

Test vector:


| Field                                                  | Value                                                                |
| ------------------------------------------------------ | -------------------------------------------------------------------- |
| World seed                                             | `0x0123456789abcdef`                                                 |
| Tick                                                   | `42`                                                                 |
| Actor ID                                               | `1001`                                                               |
| Decision kind                                          | Movement intent (`1`)                                                |
| Decision ordinal                                       | `0`                                                                  |
| PCG state after initialization and before first output | `0x4dcaa1b71833d435`                                                 |
| PCG increment                                          | `0x2344e4c477ff96bf`                                                 |
| First five outputs                                     | `0x5b5cab2c`, `0x0a2187a8`, `0x09b71873`, `0xed11122f`, `0xa5251d0a` |




## 5. Working State and Commit Boundary

All phase mutations apply to a private working state, not the committed world state.

The implementation must:

- Avoid exposing partially applied changes to readers.
- Commit only after all phases succeed and invariants pass.
- Build the entire next state privately, including all maps, slices, and other mutable data reachable from the world state.
- Validate the completed working state before publication.
- On success, publish the new entity state and increment `World.Tick` exactly once as one observable transition.
- On failure, discard the working state and leave the committed state unchanged.
- Treat tick-number overflow as a failure.

The initial implementation may use a deep copy of mutable state to achieve isolation, but the copy must include every mutable value referenced by the working state. A failed phase must not mutate committed maps, slices, or nested mutable objects.

Because the current `World` shape exposes maps and slices directly, the first implementation must protect `Step()` and all reads of committed world state with a single world-level mutex. Replacing maps, slices, or fields one at a time is not an atomic publication mechanism and does not satisfy the reader guarantee.

A later implementation may instead store the committed state behind a single immutable state pointer and publish the completed next state with one atomic pointer swap. That refactor must stop exposing mutable committed maps and slices directly, or must expose only immutable snapshots. Optimizations such as copy-on-write can be introduced later without changing the observable semantics.

Implementation details (`World.Step` in `internal/sim/transition.go`):

- `Step` holds the world mutex for the whole transition and never calls the public getters, which take the same lock.
- The intent generator receives its own deep copy of S_t, separate from the working state, so a generator cannot change committed state even when it fails.
- The behavior generator (`internal/sim/behavior.go`) indexes the snapshot once per tick in dense row-major grids, one slot per cell: the living creature in each cell with its kind, and each cell's living plants in ascending ID order. Scans clip their square to the world and visit cells in row-major order. Indexing is a speed choice only: intents are the same as a lookup by position would give. The grids cost about 13 bytes per cell per tick.
- Herbivore spacing (`BehaviorRules.HerbivoreSpacing`, between `0` and `8`; `0`, the default, turns it off). A herbivore that is not fleeing and has at least that many living creatures, of any kind, in its eight neighboring cells in S_t looks for a less crowded cell before it considers reproducing or grazing:
  - Each free in-bounds neighbor is scored by the living creatures around it, not counting the herbivore itself. The fewest wins; among equals, cells with a living plant within reach (Chebyshev distance at most 1) win. Remaining ties are broken by the creature's movement draw, which it takes every tick whether or not it is used.
  - If the best cell has strictly fewer neighbors than the herbivore has now, it moves there, eats the nearest plant in reach of that cell (lowest ID on ties), and does not reproduce. Otherwise it behaves as with spacing off.
- Shared alarm (`BehaviorRules.HerbivoreAlarmRadius`, between `0` and `64`; `0`, the default, turns it off). It applies to a herbivore with no predator within `FleeRadius` of itself. If another living herbivore within `HerbivoreAlarmRadius` has a predator within its own `FleeRadius` in S_t, the herbivore flees as if it had seen the danger: it moves to the free neighbor farthest from the nearest predator within `HerbivoreAlarmRadius + FleeRadius`, if that is farther than its own cell, and does nothing else. If no neighbor is farther it carries on as if there were no alarm. Alarm travels one herbivore per tick, because it depends on predators and not on others fleeing.
- Herbivore satiation (`BehaviorRules.HerbivoreSatedAt`, non-negative; `0`, the default, turns it off). A herbivore with at least that much energy in S_t never emits a feeding intent, also after a spacing move. After fleeing, alarm and spacing it reproduces if it has the energy and a free neighbor, and otherwise rests. One bite may carry a herbivore past the level.
- People in the generator: predators treat living people as prey exactly like herbivores, going for the nearest of either with ties to the lowest ID. A herbivore with a person within `BehaviorRules.PersonFleeRadius` (between `0` and `SenseRadius`; `2` by default, `0` turns it off) in S_t flees as from a predator, from every predator it senses and every person within that radius. A person never raises the shared alarm. The generator makes no intents for people.
- Escape routes (`BehaviorRules.HerbivoreEscapeSteps`, between `0` and `16`; `0`, the default, turns it off). It applies to a herbivore that flees a predator or person within its own flee radius when no free neighbor is farther from the nearest threat. With the rule off it stands still and does nothing else.
  - It searches breadth first through free cells (no creature, no structure, no closed corner), at most `HerbivoreEscapeSteps` steps, never through a cell nearer to its nearest threat than its own. At the first depth with a cell farther from the threats than its own, the farthest such cells are the goals. It takes the first step of a shortest way to a goal; if several first steps qualify, its movement draw picks among them in neighbor order.
  - If there is no such way, it eats the nearest plant in reach (lowest ID on ties) unless it is full, and does not move or reproduce.
  - Flight from a shared alarm does not use it. Herbivores react to where predators are, never to their energy: they cannot tell a fed one from a hungry one.
- Strolling (`BehaviorRules.Stroll`; the zero value, the default, turns it off). It applies by day to a predator at or above `PredatorSatedAt` that does not reproduce. At night such a predator lies still unless it hunts a person.
  - Time is divided into bouts of `Bout` ticks, shifted per predator: with `t` the tick of S_t, the bout is `(t + ID mod Bout) / Bout`, rounded down, and the place in it is the remainder, computed without overflow. Each tick the predator draws one value from the stream (world seed, bout, its ID, decision kind `13`, ordinal `0`), so the value is the same for the whole bout. It moves only when the place in the bout is a multiple of `StepEvery`.
  - The bout is a walk if the low 16 bits of the draw, modulo 100, are below `Walk`. In a rest, the predator steps toward the nearest tree within `SenseRadius` until it is beside it, and otherwise stays.
  - In a walk, if the nearest herbivore within `Follow` is farther than `FleeRadius + 1`, it steps toward it. Otherwise it steps along the draw's heading (bits 29-31, clockwise from north), or if that is not possible 45 and then 90 degrees to either side, trying first the side bit 28 names (clockwise when it is 0). A step that would end within `FleeRadius` of a herbivore or person and nearer to the nearest than now is not possible. With `Night` on, structures hide herbivores and people from it, as from a hunter.
- Day and night (`BehaviorRules.Night`; the zero value, the default, turns it off). Time is divided into cycles of `Cycle` ticks (at least 2) whose last `Length` ticks (between 1 and `Cycle - 1`) are night. The state S_t is dark when `t mod Cycle >= Cycle - Length`, and the generator reads t from the snapshot, so the time of day is neither state nor hashed. It changes only what predators go for:
  - By day a predator senses prey within `SenseRadius`, as without nights, but only prey in sight. The line of sight goes from the predator to the prey one cell at a time along the longer axis, with the other axis rounded to the nearest cell, halves away from the predator. A structure in a cell strictly between them hides the prey, and so does a step through a closed corner. So a predator loses interest in prey behind a wall instead of waiting beside it.
  - At night it senses prey within `PredatorSense` (between `SenseRadius` and `64`), through structures too. A predator at or above `PredatorSatedAt` goes for the nearest person it senses, and does not reproduce while it does; with no person in range it reproduces or rests. Others hunt as by day, with the wider sense.
  - Herbivores behave the same day and night, and neither rule takes any random draws.
- Parallel intent generation (`internal/sim/parallel.go`, `WithParallelism`): with more than one worker, the shared index is built once and living creatures are grouped by the square tile (`TileSize`, default 32) their S_t position falls in, ascending ID within each tile. Workers take whole tiles, and each tile writes only its own result. The per-tile lists are then concatenated and stably sorted by actor ID, which reproduces the sequential output element for element, since the sequential generator emits in ascending actor order and all of a creature's intents come from one tile. A creature's decision reads only the shared index and its own random streams, keyed by actor ID, so neither the tiling nor the worker count can change it. Parallelism is an execution setting: it is not part of the config, the hash or checkpoints, and `Restore` takes it as an option.
- Region intent generation (`internal/sim/region.go`), the basis for distributed workers. `GridRegions` partitions the world into rectangles in row-major order; edge regions are cut short. A creature belongs to the region holding its S_t position. `NewRegionInputs` cuts, for each region, a `RegionInput` from S_t: the region, its window (the region grown by a halo and clipped to the world), and the living creatures and plants inside the window in ID-slice order. `GenerateRegion` indexes only the window and returns the intents of the region's own creatures in ascending actor ID order. Merging every region's output, as the parallel generator merges tiles, reproduces the sequential intents element for element.
  - The halo is `HaloWidth(rules)`, which is `SenseRadius` (or `Night.PredatorSense`, which is no smaller, when there are nights), or at least 2 when `HerbivoreSpacing` is on, because a crowded herbivore reads its neighbors' neighbors, at least `HerbivoreAlarmRadius + FleeRadius` when alarm is on, at least `HerbivoreEscapeSteps`, and at least `Stroll.Follow` and `FleeRadius + 1` when strolling is on. With all of these off, a creature reads cells within `SenseRadius` (food, prey, predators, people) and its eight neighbors (free cells), and `SenseRadius` is at least 1, so it reads nothing farther. Inside the generator, a cell outside the window is unseen: scans skip it and a neighbor there counts as free. With the full halo that case is never reached for a region's own creatures. A halo one cell narrower changes intents, and the tests check both.
  - Distributed generation (`internal/distrib`) plugs in with `WithBehaviorExecutor`, a function from (config, behavior rules, S_t) to intents that replaces the built-in generator of a `WithBehavior` world. Like parallelism it is an execution setting, outside the config, the hash and checkpoints; the rules are validated before it is called, and its error fails the tick. The engine does not check that an executor's intents equal the built-in generator's; `internal/distrib` checks each region's result against S_t and its tests check the equality. Work identity uses two more canonical encodings in `internal/sim/region_hash.go`: `HashRegionTask` (domain `simworld/region-task/v8`: config, behavior rules, then the region input with entities in the state hash layout) and `HashIntents` (domain `simworld/intents/v1`).
  - `GenerateRegion` rejects malformed input instead of producing different intents: invalid rules, a window that does not cover the halo, a region outside its window or a window outside the world, entity ID `0`, an ID used twice, a dead creature or depleted plant, an entity outside the window, and two creatures in one cell.
- Environment, order: aging, then plant growth, then seeding and sprouting, then immigration, then tree growth, then metabolism, then people's healing.
- Environment, aging: every living plant (in `PlantIDs` order) and creature (in `CreatureIDs` order) ages by one tick, and its `Version` increments. One whose age reaches its kind's `AgingRules` lifespan dies; a lifespan of `0` means no limit. Age saturates at the maximum `uint32` value instead of overflowing. People are skipped: their age and `Version` do not change and they cannot die of age. Aging runs first, so cells of plants that die of age are free for that tick's seedlings and sprouts, and cells of creatures that die of age are free for movement. Entities created later in the tick start at age `0`.
- Environment, growth: every living plant gains `EnvironmentRules.PlantGrowth` (non-negative) in `PlantIDs` order, up to `PlantMax` (`0` means without limit). A plant that already holds more keeps it. With `RoomsStayBare`, seedlings and sprouts skip cells in closed rooms. Depleted plants do not regrow. Energy overflow aborts the tick.
- Environment, seeding (`internal/sim/environment.go`): enabled when `SeedThreshold` is positive. After growth, each living plant with at least `SeedThreshold` energy places one seedling, using the same two passes as reproduction:
  1. Plants are visited in ascending ID order. Each eligible plant draws exactly one value from its plant-seeding stream (seed tuple: world seed, S_t's tick, plant ID, `4`, `0`) and picks uniformly among its in-bounds, fertile neighbors with no living plant. Cells claimed by lower-ID plants this tick are excluded. Creatures and depleted plants do not block a cell. A plant with no free neighbor does not seed and pays nothing.
  2. Sprouting selection, below, runs next and claims cells the same way.
  3. ID allocation for every selected seedling and sprout is checked before any mutation. Then seedlings are created in parent ID order, each parent paying `SeedCost`, followed by sprouts in attempt order. New plants get the next ID, health `1`, age `0`, and version `0`.

- Environment, sprouting: enabled when `SproutAttempts` is positive, at most `MaxSproutAttempts`. All attempts share one stream (seed tuple: world seed, S_t's tick, `0`, `5`, `0`), and each attempt draws exactly two values: X is the first modulo `Width`, Y the second modulo `Height`. A chosen cell that is fertile and has no living plant, including one claimed by a seedling this tick, gets a plant with `SproutEnergy`. Sprouting acts as a seed bank: plants cannot go permanently extinct on fertile ground.
- Environment, fertility (`internal/sim/fertility.go`): `EnvironmentRules.Fertility` is a fixed map that limits where seedlings and sprouts are placed. It is off when `Scale` is `0`, and then every cell is fertile. Otherwise:
  - The map is a lattice of points every `Scale` cells, from cell `(0, 0)`, with one point past the last cell in each direction: `columns = (Width-1)/Scale + 2` by `(Height-1)/Scale + 2`. Point `(i, j)` has index `j*columns + i` and draws one value from its own stream (seed tuple: world seed, `0`, `0`, `8`, index); its fertility is that value modulo `FertilityMax` (1024).
  - A cell's fertility interpolates bilinearly between the four points around it, in integers: with `fx = x mod Scale` and `fy = y mod Scale`, `top = v(i,j)*(Scale-fx) + v(i+1,j)*fx`, `bottom` likewise for row `j+1`, and fertility is `(top*(Scale-fy) + bottom*fy) / Scale²`, truncated. A cell is fertile when its fertility is at least `Threshold` (between `0` and `FertilityMax`).
  - The map depends only on the seed, the world size and the rules, so it is not state: it is not hashed or saved, and it is recomputed when needed. Barren cells never consume or skip draws, so a `Threshold` of `0` gives exactly the run with the map off.
  - `NewPopulatedWorld` places initial plants only on fertile cells (the first `InitialPlants` fertile cells of its shuffled order) and fails if there are too few. Plants already on a cell keep growing whatever its fertility.
- Environment, immigration (`internal/sim/immigration.go`): `Rules.Immigration` gives each creature kind a population floor, so a kind that dies out comes back the way sprouting brings back plants. It is off when both floors are `0`, the default. Otherwise:
  - Kinds are handled herbivores first, then predators. A kind's living creatures are counted after plants are placed (creatures that died of age this tick do not count). If fewer than `Floor` are alive, `min(PerTick, Floor - living)` arrivals are tried.
  - Each kind has one stream per tick (seed tuple: world seed, S_t's tick, `0`, `9`, the kind's `EntityKind` value), and each arrival draws exactly two values: X is the first modulo `Width`, Y the second modulo `Height`. The arrival lands there unless a living creature, a structure, water or an earlier arrival this tick holds the cell, or the cell is in a [room](#rooms); then it is skipped and not retried. Plants and dead creatures do not block it.
  - ID allocation for every selected arrival is checked before any is created, as for seedlings. Arrivals are then created in selection order with the next IDs, so a tick's immigrants get IDs after its seedlings and sprouts and before its births. An immigrant has the kind's `Energy`, health `1`, age `0`, version `0` and no controller.
  - Immigrants pay metabolism in the tick they arrive, and they are not visible to that tick's intent generation, which reads S_t.
  - `Floor` must be non-negative; when it is positive, `PerTick` must be between `1` and `MaxImmigrantsPerTick` (1024) and `Energy` positive.
- Environment, metabolism: after plants are placed and immigrants arrive, each living creature pays its kind's `MetabolismRules` upkeep in `CreatureIDs` order. A creature whose energy reaches zero dies and is rejected by later phases in the same tick, even though intent generation (reading S_t) may have produced intents for it.
- Environment, healing: after metabolism, when `PersonRules.HealEvery` is `n` > 0, each living person below `PersonRules.Health` with at least `HealAt` energy gains one health in ticks where `(tick + person ID) mod n` is `0` (`healPeople` in `internal/sim/people.go`). It is free, and like the bite spacing it needs no timer in the state. It is off by default.

  `SeedThreshold` must exceed `SeedCost`, so seeding never kills the parent. Seedlings do not grow in the tick they appear, and they are not visible to that tick's intent generation, which reads S_t. Because the environment runs before reproduction, seedlings in a tick receive lower IDs than that tick's births.
- Cleanup removes dead creatures and depleted plants from both the maps and the ID slices, keeping survivors in order. The working state's `Tick` is then set to S_t's tick plus one and the whole state is validated. Publication is one assignment of the working state, so tick and entities change together.

## 6. Determinism and Testing

For identical initial state, configuration, seed, and inputs, a tick must produce an identical committed result.

Tests must cover:

- Tick advancement and failure rollback.
- Out-of-bounds movement.
- Competing actions and resource conflicts.
- Deterministic entity creation and ID allocation.
- Repeatability across repeated runs with the same seed.
- Invariant preservation at the commit boundary.

These are integration tests in `internal/sim/transition_test.go`. Rollback tests compare the full committed state before and after a failed step: maps, ID slices, entity fields, versions, and `NextEntity`, not just the tick. The concurrency tests (concurrent readers and concurrent `Step` calls) should be run with `go test -race ./...`. The race detector finds unsynchronized access, but passing it does not by itself prove atomicity or determinism.


### State Hash

`WorldState.Hash` (`internal/sim/hash.go`) is the identity of a committed state. It is a SHA-256 over a fixed big-endian encoding: a versioned domain tag, `Tick`, `NextEntity`, then every creature, plant and structure with all of their fields. Entities are encoded in ID-slice order, because that order drives phase iteration and is part of the state. Two states with equal hashes are treated as the same state. Any change to the layout must bump the domain tag's version.

`hash_test.go` checks the following:

- two runs from the same seed hash identically at every tick for 1000 ticks;
- every field affects the hash;
- one golden hash is pinned. The golden test fails on any change to simulation results, so update it only for intended rule changes.

### Checkpoints

A checkpoint (`sim.Checkpoint`) holds everything that decides future ticks:

- the world ID, config (including the seed), rules and behavior rules;
- the committed state.

Randomness is counter-based, so there is no generator state to save.

- `World.Checkpoint` captures the committed state under the read lock.
- `sim.Restore` validates the state as a commit would, and the restored world keeps its own copy.
- `internal/checkpoint` stores checkpoints as versioned JSON, with entities as lists in ID-slice order. `Load` rejects any file whose state does not match its stored hash.
- `Save` is atomic: it writes a temporary file, syncs it, renames it over the target and syncs the directory.

A world with players resumes from a checkpoint plus the input log from the checkpoint's tick on (see [Input log and replay](#input-log-and-replay)). Without the log, the guarantee below holds only for runs with no inputs.

The resume guarantee: a world saved after tick N, loaded and stepped M times has the same hash at every tick as an uninterrupted run of N+M ticks. `internal/checkpoint` tests this through a file on disk, and `cmd/simworld` tests it end to end with `-save` and `-resume`, comparing per-sample hashes.

## 7. Future Distributed Execution

Regions may eventually execute on separate workers, but region ownership must not change the rules above.

Cross-region actions must be coordinated before commit. A tick cannot be committed while required region results are missing or unresolved. Retries must not apply the same action twice.

Distributed coordination, worker failure recovery, and durable commits will be specified separately before multi-worker execution is implemented.