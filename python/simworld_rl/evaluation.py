"""Plays fixed worlds with a policy and reports how long it survived in each."""

from collections.abc import Callable, Sequence

import numpy as np

from .bridge import Bridge

STAY, EAT = 0, 9
# The step of actions 1 to 8, as (x, y) with y growing downward.
MOVES = [(-1, -1), (0, -1), (1, -1), (-1, 0), (1, 0), (-1, 1), (0, 1), (1, 1)]

# A policy maps a batch of observations to one action each.
Policy = Callable[[np.ndarray], np.ndarray]


def stay() -> Policy:
    return lambda observations: np.full(len(observations), STAY)


def uniform(seed: int) -> Policy:
    rng = np.random.default_rng(seed)
    return lambda observations: rng.integers(0, 10, len(observations))


def greedy(seed: int, radius: int = 3) -> Policy:
    """Eat what is in reach, else walk to the nearest food in view, else wander."""
    rng = np.random.default_rng(seed)
    side = 2 * radius + 1
    x, y = np.arange(side * side) % side - radius, np.arange(side * side) // side - radius
    distance = np.maximum(abs(x), abs(y))
    toward = np.array([0 if d == 0 else 1 + MOVES.index((np.sign(a), np.sign(b))) for a, b, d in zip(x, y, distance)])

    def act(observations):
        apart = np.where(observations[:, : side * side] > 0, distance, radius + 1)
        nearest = apart.argmin(axis=1)
        reach = apart.min(axis=1)
        wander = rng.integers(1, 9, len(observations))
        return np.where(reach <= 1, EAT, np.where(reach > radius, wander, toward[nearest]))

    return act


def learned(model, deterministic: bool) -> Policy:
    return lambda observations: model.predict(observations, deterministic=deterministic)[0]


def survival(policy: Policy, world_seeds: Sequence[int]) -> np.ndarray:
    """Ticks survived in each world. Every world is played once, to its end."""
    bridge = Bridge(len(world_seeds))
    try:
        observations = np.stack([bridge.reset(i, seed) for i, seed in enumerate(world_seeds)])
        ticks = np.zeros(len(world_seeds))
        playing = np.ones(len(world_seeds), bool)
        while playing.any():
            observations, rewards, terminated, truncated = bridge.step(policy(observations))
            ticks += rewards * playing
            done = terminated | truncated
            playing &= ~done
            # Every environment must keep running until the last one is done; the
            # replays do not count.
            for i in np.flatnonzero(done):
                observations[i] = bridge.reset(i, world_seeds[i])
        return ticks
    finally:
        bridge.close()
