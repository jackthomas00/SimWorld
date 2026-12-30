"""Many foraging worlds stepped together, for Stable Baselines3.

One request steps every world, so the cost of crossing between Python and Go is
shared. ForageEnv is the same task one world at a time.
"""

import gymnasium as gym
import numpy as np
from stable_baselines3.common.vec_env import VecEnv

from .bridge import Bridge
from .seeds import training_seed


class ForageVecEnv(VecEnv):
    def __init__(self, envs: int, seed: int):
        self._bridge = Bridge(envs)
        self._rng = np.random.default_rng(seed)
        self._actions = None
        super().__init__(
            envs,
            gym.spaces.Box(0, 1, (self._bridge.observation_size,), np.float32),
            gym.spaces.Discrete(self._bridge.actions),
        )

    def reset(self):
        return np.stack([self._new_episode(i) for i in range(self.num_envs)])

    def step_async(self, actions):
        self._actions = actions

    def step_wait(self):
        observations, rewards, terminated, truncated = self._bridge.step(self._actions)
        dones = terminated | truncated
        infos = [{} for _ in range(self.num_envs)]
        for i in np.flatnonzero(dones):
            # Stable Baselines3 values the state after a truncated episode, since
            # the herbivore was still alive there.
            infos[i]["terminal_observation"] = observations[i].copy()
            infos[i]["TimeLimit.truncated"] = bool(truncated[i])
            observations[i] = self._new_episode(i)
        return observations, rewards, dones, infos

    def close(self):
        self._bridge.close()

    def _new_episode(self, env):
        return self._bridge.reset(env, training_seed(self._rng))

    # The rest of the interface reaches into separate environment objects, which
    # do not exist here.

    def get_attr(self, attr_name, indices=None):
        if attr_name == "render_mode":
            return [None for _ in self._get_indices(indices)]
        raise AttributeError(attr_name)

    def set_attr(self, attr_name, value, indices=None):
        raise NotImplementedError

    def env_method(self, method_name, *method_args, indices=None, **method_kwargs):
        raise NotImplementedError

    def env_is_wrapped(self, wrapper_class, indices=None):
        return [False for _ in self._get_indices(indices)]
