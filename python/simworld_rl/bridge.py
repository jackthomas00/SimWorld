"""Runs cmd/simworld-rl and speaks its protocol, described in its main.go."""

import json
import os
import struct
import subprocess
from pathlib import Path
from typing import NamedTuple

import numpy as np

PROTOCOL = 2
REPO = Path(__file__).resolve().parents[2]


class BridgeError(RuntimeError):
    pass


def _server_binary() -> str:
    """The server to run: $SIMWORLD_RL_BIN, or one built from this repository."""
    if path := os.environ.get("SIMWORLD_RL_BIN"):
        return path
    # Go's build cache makes this quick when nothing changed. Building to a name
    # of its own and renaming keeps processes that start together apart.
    target = REPO / "python" / ".bin" / "simworld-rl"
    target.parent.mkdir(exist_ok=True)
    fresh = target.with_name(f"{target.name}.{os.getpid()}")
    try:
        subprocess.run(["go", "build", "-o", str(fresh), "./cmd/simworld-rl"], cwd=REPO, check=True)
    except FileNotFoundError:
        raise BridgeError("go is not on PATH; install it or set SIMWORLD_RL_BIN") from None
    os.replace(fresh, target)
    return str(target)


class View(NamedTuple):
    food: np.ndarray  # by row and column, as a share of a full plant
    x: int
    y: int
    energy: int
    alive: bool  # if not, x, y and energy are zero


class Bridge:
    """A server process with a fixed number of environments."""

    def __init__(self, envs: int = 1):
        self._process = subprocess.Popen(
            [_server_binary(), "-envs", str(envs)], stdin=subprocess.PIPE, stdout=subprocess.PIPE
        )
        line = self._process.stdout.readline()
        if not line:
            raise BridgeError(f"the server exited with status {self._process.wait()}")
        hello = json.loads(line)
        if hello["protocol"] != PROTOCOL:
            self.close()
            raise BridgeError(f"the server speaks protocol {hello['protocol']}, not {PROTOCOL}")
        self.envs: int = hello["envs"]
        self.observation_size: int = hello["observation_size"]
        self.actions: int = hello["actions"]
        self.view_radius: int = hello["view_radius"]
        self.max_steps: int = hello["max_steps"]
        self.width: int = hello["width"]
        self.height: int = hello["height"]

    def reset(self, env: int, world_seed: int) -> np.ndarray:
        body = self._request(struct.pack("<cIQ", b"R", env, world_seed), 4 * self.observation_size)
        return np.frombuffer(body, "<f4").copy()

    def step(self, actions) -> tuple[np.ndarray, np.ndarray, np.ndarray, np.ndarray]:
        """Steps every environment: observations, rewards, terminated, truncated."""
        actions = np.asarray(actions)
        if actions.shape != (self.envs,):
            raise ValueError(f"need {self.envs} actions, got shape {actions.shape}")
        if actions.min() < 0 or actions.max() >= self.actions:
            raise ValueError(f"actions must be from 0 to {self.actions - 1}: {actions}")
        n, floats = self.envs, self.envs * self.observation_size
        body = self._request(b"S" + actions.astype(np.uint8).tobytes(), 4 * floats + 6 * n)
        observations = np.frombuffer(body, "<f4", floats).reshape(n, -1).copy()
        rewards = np.frombuffer(body, "<f4", n, 4 * floats).copy()
        flags = np.frombuffer(body, np.uint8, 2 * n, 4 * (floats + n)).astype(bool)
        return observations, rewards, flags[:n], flags[n:]

    def view(self, env: int) -> View:
        """The whole world of one environment, to draw it. Agents must not see it."""
        cells = self.width * self.height
        values = np.frombuffer(self._request(struct.pack("<cI", b"V", env), 4 * (cells + 4)), "<f4")
        x, y, energy, alive = values[cells:]
        return View(values[:cells].reshape(self.height, self.width).copy(), int(x), int(y), int(energy), bool(alive))

    def close(self) -> None:
        if self._process.poll() is None:
            self._process.stdin.close()
            self._process.wait(timeout=10)
        self._process.stdout.close()

    def _request(self, message: bytes, size: int) -> bytes:
        try:
            self._process.stdin.write(message)
            self._process.stdin.flush()
        except (BrokenPipeError, ValueError):
            raise BridgeError("the server is not running") from None
        if self._read(1) != b"\0":
            (length,) = struct.unpack("<I", self._read(4))
            raise BridgeError(self._read(length).decode())
        return self._read(size)

    def _read(self, size: int) -> bytes:
        data = self._process.stdout.read(size)
        if len(data) < size:
            raise BridgeError("the server stopped in the middle of a reply")
        return data
