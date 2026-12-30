import numpy as np
import pytest
from gymnasium.utils.env_checker import check_env

from simworld_rl import Bridge, BridgeError, ForageEnv, ForageVecEnv, seeds
from simworld_rl.evaluation import greedy, stay, survival, uniform


def test_gymnasium_accepts_the_env():
    env = ForageEnv()
    check_env(env, skip_render_check=True)
    env.close()


def test_a_seed_fixes_the_episode():
    a, b = ForageEnv(), ForageEnv()
    for env in (a, b):
        env.action_space.seed(3)
    assert np.array_equal(a.reset(seed=5)[0], b.reset(seed=5)[0])
    done = False
    while not done:
        action = a.action_space.sample()
        x, y = a.step(action), b.step(action)
        assert np.array_equal(x[0], y[0]) and x[1:] == y[1:]
        done = x[2] or x[3]
    a.close(), b.close()


def test_vec_env_plays_the_same_episodes_as_the_bridge():
    vec = ForageVecEnv(4, seed=1)
    rng = np.random.default_rng(1)
    direct = Bridge(4)
    start = np.stack([direct.reset(i, seeds.training_seed(rng)) for i in range(4)])
    assert np.array_equal(vec.reset(), start)
    actions, ended = np.random.default_rng(2), 0
    for _ in range(300):
        a = actions.integers(0, 10, 4)
        observations, rewards, dones, infos = vec.step(a)
        want, want_rewards, terminated, truncated = direct.step(a)
        assert np.array_equal(rewards, want_rewards)
        assert np.array_equal(dones, terminated | truncated)
        for i in range(4):
            if dones[i]:
                ended += 1
                assert np.array_equal(infos[i]["terminal_observation"], want[i])
                assert infos[i]["TimeLimit.truncated"] == truncated[i]
                want[i] = direct.reset(i, seeds.training_seed(rng))
        assert np.array_equal(observations, want)
    assert ended > 10
    vec.close(), direct.close()


def test_time_limit_is_reported_as_truncation():
    vec = ForageVecEnv(32, seed=1)
    policy, observations, truncations = greedy(0), vec.reset(), 0
    for _ in range(500):
        observations, _, dones, infos = vec.step(policy(observations))
        truncations += sum(infos[i]["TimeLimit.truncated"] for i in np.flatnonzero(dones))
    assert truncations > 0
    vec.close()


def test_baselines_match_the_go_ones():
    # docs/rl.md: 29, 17 and 353 over the same worlds.
    worlds = range(200)
    assert round(survival(stay(), worlds).mean()) == 29
    assert survival(uniform(0), worlds).mean() == pytest.approx(17, abs=2)
    assert survival(greedy(0), worlds).mean() == pytest.approx(353, abs=40)


def test_seed_sets_do_not_overlap():
    assert not set(seeds.TEST) & set(seeds.VALIDATION)
    rng = np.random.default_rng(0)
    assert min(seeds.training_seed(rng) for _ in range(1000)) > max(seeds.VALIDATION)


def test_the_view_agrees_with_the_observation():
    bridge = Bridge(1)
    observation = bridge.reset(0, 1)
    policy = greedy(0)
    for _ in range(30):
        view = bridge.view(0)
        around = np.pad(view.food, 3)[view.y : view.y + 7, view.x : view.x + 7]
        assert np.array_equal(around.ravel(), observation[:49])
        assert observation[98] == pytest.approx(min(1, view.energy / 60))
        observation = bridge.step(policy(observation[None]))[0][0]
    bridge.close()


def test_errors_reach_python():
    bridge = Bridge(1)
    with pytest.raises(ValueError):
        bridge.step([10])
    with pytest.raises(BridgeError, match="call Reset"):
        bridge.step([0])
    with pytest.raises(BridgeError):
        bridge.reset(0, 1)
    bridge.close()
