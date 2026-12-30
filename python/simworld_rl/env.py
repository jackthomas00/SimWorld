"""The foraging task as a Gymnasium environment."""

import gymnasium as gym
import numpy as np

from .bridge import Bridge
from .seeds import training_seed


class ForageEnv(gym.Env):
    """One herbivore that is paid for every tick it stays alive.

    Each reset draws a new world. To choose it, pass options={"world_seed": n}.
    """

    metadata = {"render_modes": []}

    def __init__(self):
        self._bridge = Bridge()
        self.observation_space = gym.spaces.Box(0, 1, (self._bridge.observation_size,), np.float32)
        self.action_space = gym.spaces.Discrete(self._bridge.actions)

    def reset(self, *, seed=None, options=None):
        super().reset(seed=seed)
        world_seed = (options or {}).get("world_seed")
        if world_seed is None:
            world_seed = training_seed(self.np_random)
        return self._bridge.reset(0, world_seed), {"world_seed": world_seed}

    def step(self, action):
        observations, rewards, terminated, truncated = self._bridge.step([action])
        return observations[0], float(rewards[0]), bool(terminated[0]), bool(truncated[0]), {}

    def close(self):
        self._bridge.close()
