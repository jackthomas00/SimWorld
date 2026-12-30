"""Scores trained policies on the test worlds and draws the learning curves.

    python evaluate.py

Reads every runs/ppo-*/ that train.py wrote. The test worlds were not used for
training or to pick checkpoints, so do not tune anything on what this prints.
"""

import argparse
import csv
from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt
import numpy as np
from stable_baselines3 import PPO

from simworld_rl import seeds
from simworld_rl.evaluation import EAT, greedy, learned, stay, survival, uniform

LIMIT = 500
REPO = Path(__file__).resolve().parents[1]


def report(name, ticks):
    error = 1.96 * ticks.std(ddof=1) / len(ticks) ** 0.5
    print(f"| {name} | {ticks.mean():.0f} ± {error:.0f} | {np.median(ticks):.0f} | {(ticks >= LIMIT).mean():.0%} |")


def draw(runs, baselines, path):
    ink, muted, line = "#191919", "#666666", "#257de0"
    plt.rcParams.update({"font.family": "sans-serif", "font.size": 10})
    figure, axes = plt.subplots(figsize=(8, 4.5), dpi=200, facecolor="#ffffff")
    axes.set_facecolor("#ffffff")
    for run in runs:
        with open(run / "curve.csv") as file:
            rows = list(csv.DictReader(file))
        axes.plot([int(r["steps"]) / 1e6 for r in rows], [float(r["mean_ticks"]) for r in rows], color=line, lw=2, alpha=0.75)
    end = axes.get_lines()[0].get_xdata()[-1]
    axes.set_xlim(0, end)
    axes.set_ylim(0, LIMIT)
    for name, ticks in baselines:
        axes.axhline(ticks, color=muted, lw=1, ls=(0, (4, 3)))
        axes.text(end, ticks - 6, f"{name}, {ticks:.0f}", color=muted, ha="right", va="top")
    axes.set_title(f"PPO learns to forage: {len(runs)} training runs", color=ink, loc="left", fontsize=13, pad=26)
    axes.text(0, 1.03, f"Mean ticks survived on {len(seeds.VALIDATION)} validation worlds, one line per run", color=muted, transform=axes.transAxes)
    axes.set_xlabel("Training steps (millions)", color=muted)
    axes.tick_params(colors=muted, length=0, pad=8)
    axes.grid(axis="y", color="#efefef", lw=0.8)
    axes.set_axisbelow(True)
    for side in axes.spines.values():
        side.set_visible(False)
    figure.tight_layout()
    figure.savefig(path)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--runs", type=Path, default=Path(__file__).parent / "runs")
    parser.add_argument("--chart", type=Path, default=REPO / "docs" / "rl-learning-curve.png")
    args = parser.parse_args()
    runs = sorted(args.runs.glob("ppo-*"))
    if not runs:
        parser.error(f"no runs in {args.runs}; run train.py first")

    print(f"| Policy | Mean ticks, of {LIMIT} (95% CI) | Median | Survived to the end |")
    print("| ------ | --- | --- | --- |")
    report("Random actions", survival(uniform(0), seeds.TEST))
    report("Always stay", survival(stay(), seeds.TEST))
    report("Always eat", survival(lambda o: np.full(len(o), EAT), seeds.TEST))
    forager = survival(greedy(0), seeds.TEST)
    report("Hand-written forager", forager)
    for run in runs:
        ticks = survival(learned(PPO.load(run / "best", device="cpu"), deterministic=True), seeds.TEST)
        report(f"PPO, seed {run.name.removeprefix('ppo-')}", ticks)
        gain = ticks - forager
        error = 1.96 * gain.std(ddof=1) / len(gain) ** 0.5
        print(f"  over the forager in the same worlds: {gain.mean():+.0f} ± {error:.0f}")

    baselines = [
        ("Hand-written forager", survival(greedy(0), seeds.VALIDATION).mean()),
        ("Always stay", survival(stay(), seeds.VALIDATION).mean()),
    ]
    draw(runs, baselines, args.chart)
    print(f"\nwrote {args.chart}")


if __name__ == "__main__":
    main()
