"""Trains a forager with PPO.

    python train.py --seed 0

Writes to runs/ppo-<seed>/: curve.csv (survival on the validation worlds as
training goes on), best.zip (the policy that did best on them) and last.zip.
"""

import argparse
import csv
import time
from pathlib import Path

import torch
from stable_baselines3 import PPO
from stable_baselines3.common.callbacks import BaseCallback
from stable_baselines3.common.vec_env import VecMonitor

from simworld_rl import ForageVecEnv, seeds
from simworld_rl.evaluation import learned, survival


class Validate(BaseCallback):
    """Plays the validation worlds every so often and keeps the best policy."""

    def __init__(self, directory: Path, every: int):
        super().__init__()
        self.directory, self.every = directory, every
        self.next, self.best = 0, float("-inf")

    def _on_training_start(self):
        self.started = time.monotonic()
        self.file = open(self.directory / "curve.csv", "w", newline="")
        self.writer = csv.writer(self.file)
        self.writer.writerow(["steps", "mean_ticks", "seconds"])

    def _on_rollout_start(self):
        if self.num_timesteps >= self.next:
            self.next += self.every
            self.validate()

    def _on_step(self):
        return True

    def _on_training_end(self):
        self.validate()
        self.file.close()

    def validate(self):
        mean = survival(learned(self.model, deterministic=True), seeds.VALIDATION).mean()
        seconds = time.monotonic() - self.started
        self.writer.writerow([self.num_timesteps, round(mean, 2), round(seconds)])
        self.file.flush()
        print(f"{self.num_timesteps:>9} steps  {mean:6.1f} ticks  {seconds:5.0f} s", flush=True)
        if mean > self.best:
            self.best = mean
            self.model.save(self.directory / "best")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--seed", type=int, default=0)
    parser.add_argument("--steps", type=int, default=3_000_000)
    parser.add_argument("--envs", type=int, default=32)
    parser.add_argument("--validate-every", type=int, default=100_000)
    parser.add_argument("--out", type=Path, default=Path(__file__).parent / "runs")
    args = parser.parse_args()

    directory = args.out / f"ppo-{args.seed}"
    directory.mkdir(parents=True, exist_ok=True)
    torch.set_num_threads(1)  # the network is too small to gain from more

    env = VecMonitor(ForageVecEnv(args.envs, seed=args.seed))
    model = PPO(
        "MlpPolicy",
        env,
        n_steps=256,
        batch_size=1024,
        n_epochs=4,
        learning_rate=lambda left: 5e-4 * left,
        gamma=0.99,
        gae_lambda=0.95,
        ent_coef=0.01,
        policy_kwargs={"net_arch": [128, 128]},
        seed=args.seed,
        device="cpu",
    )
    model.learn(args.steps, callback=Validate(directory, args.validate_every))
    model.save(directory / "last")
    env.close()


if __name__ == "__main__":
    main()
