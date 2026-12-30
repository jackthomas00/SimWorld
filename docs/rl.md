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

## Results

PPO beats the hand-written forager (the last baseline above) on worlds it has never seen, in all three training runs:

| Policy | Mean ticks, of 500 (95% CI) | Survived to the end |
| ------ | --------------------------- | ------------------- |
| Random actions | 18 ± 0 | 0% |
| Always stay | 29 ± 0 | 0% |
| Always eat | 47 ± 1 | 0% |
| Hand-written forager | 377 ± 11 | 64% |
| PPO, seed 0 | 469 ± 7 | 91% |
| PPO, seed 1 | 473 ± 6 | 93% |
| PPO, seed 2 | 473 ± 6 | 93% |

![Survival on the validation worlds during training](rl-learning-curve.png)

These are the 1,000 test worlds, each played once (measured 2026-12-30). In the same worlds, the trained agents outlive the forager by 92 to 96 ticks on average, ± 12. The confidence intervals cover the choice of worlds, not of training seed.

**Three sets of worlds** (`python/simworld_rl/seeds.py`) keep the numbers honest: training draws from one, 200 validation worlds pick which checkpoint to keep, and the test worlds are only for this table.

**The agent first learns to never move.** For about the first 300,000 steps it eats every tick wherever it stands, which survives 45 ticks: better than standing still, and safer than wandering off without knowing how to find food. A move only pays several steps later, so it looks like a waste of energy until the agent links it to the meal. It then escapes on its own, and passes the forager by about a million steps.

**It walks almost only diagonally.** The trained agent (seed 0) uses the four diagonal moves for nearly every step. A diagonal costs the same as a straight move and covers more ground. The forager does not do this on purpose.

What this does not show: the forager is a simple rule, and a better hand-written one may close the gap. The agent has no memory, and the task has no predators.

## Running it

Needs Go and Python 3 (tested with 3.13).

```bash
cd python
python3 -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt
python -m pytest
python train.py --seed 0     # about 5 minutes on one core; also run seeds 1 and 2
python evaluate.py           # the table and chart above
python make_gif.py           # the animation in the README
```

- `cmd/simworld-rl` serves many environments over stdin and stdout, so one message steps them all. Its `main.go` documents the protocol. Python builds it when it starts.
- `simworld_rl.ForageEnv` is the Gymnasium environment. `ForageVecEnv` is the batched one that training uses: with 32 to 64 worlds the bridge does tens of thousands of steps per second, and PPO itself is the slow part at about 10,000.

## Next

Harder tasks: a predator, or memory for food that has gone out of view.
