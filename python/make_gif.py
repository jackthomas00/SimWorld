"""Draws a random agent and a trained one living in the same world.

    python make_gif.py

Both panels start from the same world. The food differs later, because each
agent eats in its own copy.
"""

import argparse
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw, ImageFont
from stable_baselines3 import PPO

from simworld_rl import Bridge
from simworld_rl.evaluation import learned, uniform

HERE = Path(__file__).resolve().parent
CELL, GAP, TOP, BOTTOM = 20, 28, 58, 40
PAPER, INK, MUTED = "#ffffff", "#191919", "#666666"
GROUND, SEEN, PLANT, ANIMAL, DEAD, TRACK = "#f1efe8", "#e2dfd2", "#3f9b4f", "#257de0", "#b9b6ab", "#e6e5e1"


def font(size):
    return ImageFont.load_default(size)


def panel(draw, left, name, view, last, ticks, radius, full_energy):
    size = view.food.shape[0] * CELL
    x, y = (view.x, view.y) if view.alive else last
    draw.text((left, 10), name, fill=INK, font=font(17))
    status = f"alive, tick {ticks}" if view.alive else f"starved at tick {ticks}"
    draw.text((left, 33), status, fill=MUTED, font=font(14))

    draw.rectangle((left, TOP, left + size - 1, TOP + size - 1), fill=GROUND)
    if view.alive:
        edges = [max(0, x - radius), max(0, y - radius), min(16, x + radius + 1), min(16, y + radius + 1)]
        a, b, c, d = (e * CELL for e in edges)
        draw.rectangle((left + a, TOP + b, left + c - 1, TOP + d - 1), fill=SEEN)
    for row, column in zip(*np.nonzero(view.food)):
        # A plant's area shows how much of it is left.
        r = 7 * view.food[row, column] ** 0.5
        cx, cy = left + (column + 0.5) * CELL, TOP + (row + 0.5) * CELL
        draw.ellipse((cx - r, cy - r, cx + r, cy + r), fill=PLANT)
    a, b = left + x * CELL, TOP + y * CELL
    draw.rounded_rectangle((a + 3, b + 3, a + CELL - 4, b + CELL - 4), 4, fill=ANIMAL if view.alive else DEAD)

    bar = TOP + size + 12
    draw.text((left, bar - 3), "Energy", fill=MUTED, font=font(13))
    start = left + 54
    draw.rounded_rectangle((start, bar, left + size - 1, bar + 9), 4, fill=TRACK)
    share = min(1, view.energy / full_energy)
    if share > 0:
        draw.rounded_rectangle((start, bar, start + max(9, share * (left + size - 1 - start)), bar + 9), 4, fill=ANIMAL)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--model", type=Path, default=HERE / "runs" / "ppo-0" / "best")
    parser.add_argument("--world", type=int, default=0, help="world seed")
    parser.add_argument("--ticks", type=int, default=150)
    parser.add_argument("--out", type=Path, default=HERE.parent / "docs" / "rl-forager.gif")
    args = parser.parse_args()

    players = [
        ("Random actions", uniform(0)),
        ("Trained with PPO", learned(PPO.load(args.model, device="cpu"), deterministic=True)),
    ]
    bridges = [Bridge() for _ in players]
    observations = [b.reset(0, args.world) for b in bridges]
    views = [b.view(0) for b in bridges]
    last, ticks = [(v.x, v.y) for v in views], [0, 0]
    width, height = bridges[0].width * CELL, bridges[0].height * CELL

    frames = []
    for tick in range(args.ticks + 1):
        image = Image.new("RGB", (2 * width + 3 * GAP, TOP + height + BOTTOM), PAPER)
        draw = ImageDraw.Draw(image)
        for i, (name, _) in enumerate(players):
            panel(draw, GAP + i * (width + GAP), name, views[i], last[i], ticks[i], bridges[i].view_radius, full_energy=60)
        frames.append(image)
        for i, (_, policy) in enumerate(players):
            if views[i].alive and tick < args.ticks:
                observations[i] = bridges[i].step(policy(observations[i][None]))[0][0]
                views[i] = bridges[i].view(0)
                ticks[i] += 1
                if views[i].alive:
                    last[i] = views[i].x, views[i].y
    for bridge in bridges:
        bridge.close()

    # One palette for all frames keeps colors steady and the file small.
    palette = frames[len(frames) // 2].quantize(64)
    frames = [f.quantize(palette=palette, dither=Image.Dither.NONE) for f in frames]
    frames[0].save(args.out, save_all=True, append_images=frames[1:], duration=[110] * args.ticks + [2500], loop=0, optimize=True)
    print(f"wrote {args.out} ({args.out.stat().st_size // 1024} KB); ticks: {ticks}, alive: {[v.alive for v in views]}")


if __name__ == "__main__":
    main()
