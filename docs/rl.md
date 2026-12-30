# Reinforcement learning track

`internal/rl` turns a small world into a training environment. One agent controls one herbivore and learns to forage. It is a separate layer on the engine, like the game: it imports `internal/sim`, never the reverse, and adds nothing to the tick.

## The first task

A 16x16 world with one herbivore, no predators and scarce food (`DefaultConfig`).

- **Reset(seed)** builds a world and joins as a player to take over the herbivore. Joining takes one tick, in which the herbivore still acts on its own. That tick is not counted.
- **Step(action)** runs one tick.
- **Actions:** 0 stays, 1-8 step to a neighboring cell (up-left, up, up-right, left, right, down-left, down, down-right), 9 bites the nearest plant in reach. An action that cannot be carried out does nothing.
- **Observation:** 99 values in [0, 1]. The first 49 are the food in each cell of a 7x7 window around the agent, the next 49 mark cells outside the world, and the last is the agent's energy (1 means twice the starting energy or more).
- **Reward:** 1 for each tick the herbivore is alive after.
- **End:** *terminated* when the herbivore dies, *truncated* after 500 steps.

The same seed and actions always give the same episode, checked by state hash in `TestEpisodesAreDeterministic`.

## Why not the default rules

`DefaultRules` gives herbivores no upkeep, so one that stands still lives until old age and a reward for staying alive teaches nothing. Here a tick costs 1 energy and a move 1 more, a bite gives 3, and plants hold 9, do not grow, and vanish after 12 ticks. These numbers belong to this environment; the ecosystem's tuning is untouched.

## Baselines

Mean ticks survived over seeds 0-199 (`go test ./internal/rl -run TestForagingPays -v`):

| Policy | Ticks, of 500 |
| ------ | ------------- |
| Random actions | 17 |
| Always stay | 29 |
| Eat in reach, else walk to the nearest food in view, else wander | 353 |

A trained agent should beat the first two easily. Beating the third is the real result.

One step costs about 10 µs, or 95,000 steps per second on one core (`go test ./internal/rl -run '^$' -bench .`, 2.8 GHz Xeon).

## Next

1. A bridge to Python and a Gymnasium wrapper.
2. PPO, with a learning curve and a comparison with the baselines on seeds not used in training.
