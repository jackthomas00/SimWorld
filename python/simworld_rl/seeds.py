"""World seeds, split so that no world is used for two purposes.

Training draws seeds from the upper half of 63 bits; the other two sets are
small numbers it can never draw.
"""

import numpy as np

TEST = range(0, 1_000)  # only for final numbers; includes the Go baselines' seeds
VALIDATION = range(1_000_000, 1_000_200)  # to pick checkpoints and settings


def training_seed(rng: np.random.Generator) -> int:
    return int(rng.integers(1 << 62, 1 << 63, dtype=np.uint64))
