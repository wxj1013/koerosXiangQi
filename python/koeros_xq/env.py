"""High-speed Python interface to the compiled Go Xiangqi vectorized worker."""

from __future__ import annotations

import json
import os
import struct
import subprocess
from pathlib import Path
from typing import Any, Optional, Sequence

import numpy as np

OP_INIT = 1
OP_RESET_ALL = 2
OP_STEP_BATCH = 3
OP_RESET_ONE = 4
OP_GET_ACTION_TABLE = 5
OP_GET_FENS = 6
OP_SAVE_GAME = 7
OP_CLOSE = 255

STATUS_OK = 0

RESULT_ONGOING = 0
RESULT_RED_WIN = 1
RESULT_BLACK_WIN = 2
RESULT_DRAW = 3


def find_binary(explicit_path: Optional[str] = None) -> str:
    """Locate the compiled koeros-xq binary."""
    if explicit_path:
        if os.path.isfile(explicit_path):
            return explicit_path
        raise FileNotFoundError(f"koeros-xq binary not found at: {explicit_path}")

    env_path = os.environ.get("KOEROS_XQ_BIN")
    if env_path and os.path.isfile(env_path):
        return env_path

    here = Path(__file__).resolve()
    root = here.parents[2]  # workspace root
    candidates = [
        root / "koeros-xq.exe",
        root / "koeros-xq",
        root / "bin" / "koeros-xq.exe",
        root / "bin" / "koeros-xq",
    ]
    for c in candidates:
        if c.is_file():
            return str(c)

    raise FileNotFoundError(
        "Could not find compiled koeros-xq binary. Run `go build -o koeros-xq.exe ./cmd/koeros-xq` first."
    )


def _read_exact(stream, n: int) -> bytes:
    buf = bytearray()
    while len(buf) < n:
        chunk = stream.read(n - len(buf))
        if not chunk:
            raise EOFError("koeros-xq worker process terminated unexpectedly")
        buf.extend(chunk)
    return bytes(buf)


def sq_to_iccs(sq: int) -> str:
    return chr(ord("a") + (sq % 9)) + str(sq // 9)


def sq_to_uci(sq: int) -> str:
    return chr(ord("a") + (sq % 9)) + str((sq // 9) + 1)


def flip_square_180(sq: int) -> int:
    return 89 - sq


class VecXiangQiEnv:
    """Vectorized high-performance Xiangqi environment backed by a Go worker process.

    Observations have shape ``(num_envs, 16, 10, 9)`` (float32).
    Legal action masks have shape ``(num_envs, 2086)`` (uint8, 1=legal, 0=illegal).
    When ``canonical=True`` (default), Black's board and actions are rotated 180 degrees
    so the side to move always plays from bottom (rank 0) to top (rank 9).
    """

    def __init__(
        self,
        num_envs: int = 32,
        canonical: bool = True,
        half_move_limit: int = 120,
        max_plies: int = 300,
        auto_reset: bool = True,
        record_path: Optional[str] = None,
        binary_path: Optional[str] = None,
    ) -> None:
        self.num_envs = int(num_envs)
        self.canonical = bool(canonical)
        self.half_move_limit = int(half_move_limit)
        self.max_plies = int(max_plies)
        self.auto_reset = bool(auto_reset)
        self.record_path = record_path or ""
        self.binary_path = find_binary(binary_path)

        self._proc = subprocess.Popen(
            [self.binary_path, "worker"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            bufsize=0,
        )
        assert self._proc.stdin is not None and self._proc.stdout is not None

        rec_bytes = self.record_path.encode("utf-8")
        init_payload = (
            struct.pack(
                "<IBHHBH",
                self.num_envs,
                1 if self.canonical else 0,
                self.half_move_limit,
                self.max_plies,
                1 if self.auto_reset else 0,
                len(rec_bytes),
            )
            + rec_bytes
        )
        resp = self._call(OP_INIT, init_payload)
        self.obs_channels, self.num_ranks, self.num_files, self.num_actions = struct.unpack(
            "<IIII", resp
        )
        self.obs_size = self.obs_channels * self.num_ranks * self.num_files
        self._action_table: Optional[list[tuple[int, int]]] = None
        self._move_to_action: Optional[dict[tuple[int, int], int]] = None

    def _call(self, op: int, payload: bytes = b"") -> bytes:
        assert self._proc.stdin is not None and self._proc.stdout is not None
        self._proc.stdin.write(struct.pack("<BI", op, len(payload)))
        if payload:
            self._proc.stdin.write(payload)
        self._proc.stdin.flush()

        hdr = _read_exact(self._proc.stdout, 5)
        status, resp_len = struct.unpack("<BI", hdr)
        data = _read_exact(self._proc.stdout, resp_len) if resp_len > 0 else b""
        if status != STATUS_OK:
            raise RuntimeError(f"koeros-xq worker error: {data.decode('utf-8', errors='replace')}")
        return data

    def reset(self, fen: str = ""):
        """Reset all environments and return ``(obs, legal_masks, side_to_move)``."""
        fen_bytes = fen.encode("utf-8")
        payload = struct.pack("<H", len(fen_bytes)) + fen_bytes if fen_bytes else b""
        raw = self._call(OP_RESET_ALL, payload)
        return self._unpack_reset(raw)

    def reset_one(self, env_idx: int, fen: str = ""):
        """Reset a single environment slot and return ``(obs, legal_mask, side_to_move)``."""
        fen_bytes = fen.encode("utf-8")
        payload = struct.pack("<IH", int(env_idx), len(fen_bytes)) + fen_bytes
        raw = self._call(OP_RESET_ONE, payload)
        obs_bytes = self.obs_size * 4
        obs = np.frombuffer(raw, dtype="<f4", count=self.obs_size, offset=0).reshape(
            self.obs_channels, self.num_ranks, self.num_files
        ).copy()
        mask = np.frombuffer(raw, dtype=np.uint8, count=self.num_actions, offset=obs_bytes).copy()
        side = int(raw[obs_bytes + self.num_actions])
        return obs, mask, side

    def step(self, actions: Sequence[int] | np.ndarray):
        """Step all environments in parallel.

        Returns ``(obs, legal_masks, rewards, dones, results, side_to_move)``.
        ``rewards`` are from the perspective of the side that JUST acted (+1 win, -1 loss, 0 draw/ongoing).
        """
        arr = np.asarray(actions, dtype="<i4")
        if arr.shape != (self.num_envs,):
            raise ValueError(f"Expected actions shape ({self.num_envs},), got {arr.shape}")
        raw = self._call(OP_STEP_BATCH, arr.tobytes())
        return self._unpack_step(raw)

    def _unpack_reset(self, raw: bytes):
        n = self.num_envs
        obs_bytes = n * self.obs_size * 4
        mask_bytes = n * self.num_actions

        obs = np.frombuffer(raw, dtype="<f4", count=n * self.obs_size, offset=0).reshape(
            n, self.obs_channels, self.num_ranks, self.num_files
        ).copy()
        masks = np.frombuffer(raw, dtype=np.uint8, count=mask_bytes, offset=obs_bytes).reshape(
            n, self.num_actions
        ).copy()
        sides = np.frombuffer(raw, dtype=np.uint8, count=n, offset=obs_bytes + mask_bytes).copy()
        return obs, masks, sides

    def _unpack_step(self, raw: bytes):
        n = self.num_envs
        obs_bytes = n * self.obs_size * 4
        mask_bytes = n * self.num_actions
        rew_bytes = n * 4

        off = 0
        obs = np.frombuffer(raw, dtype="<f4", count=n * self.obs_size, offset=off).reshape(
            n, self.obs_channels, self.num_ranks, self.num_files
        ).copy()
        off += obs_bytes

        masks = np.frombuffer(raw, dtype=np.uint8, count=mask_bytes, offset=off).reshape(
            n, self.num_actions
        ).copy()
        off += mask_bytes

        rewards = np.frombuffer(raw, dtype="<f4", count=n, offset=off).copy()
        off += rew_bytes

        dones = np.frombuffer(raw, dtype=np.uint8, count=n, offset=off).astype(bool)
        off += n

        results = np.frombuffer(raw, dtype=np.uint8, count=n, offset=off).copy()
        off += n

        sides = np.frombuffer(raw, dtype=np.uint8, count=n, offset=off).copy()
        return obs, masks, rewards, dones, results, sides

    def get_action_table(self) -> list[tuple[int, int]]:
        """Fetch the canonical 2086 (from_sq, to_sq) action table directly from Go."""
        if self._action_table is None:
            raw = self._call(OP_GET_ACTION_TABLE)
            (count,) = struct.unpack_from("<I", raw, 0)
            table: list[tuple[int, int]] = []
            m2a: dict[tuple[int, int], int] = {}
            for i in range(count):
                fr = raw[4 + i * 2]
                to = raw[4 + i * 2 + 1]
                table.append((fr, to))
                m2a[(fr, to)] = i
            self._action_table = table
            self._move_to_action = m2a
        return self._action_table

    def action_to_iccs(self, action_id: int, side_to_move: int = 0) -> str:
        """Convert an action ID back to real-board ICCS move (e.g. 'h2e2')."""
        fr, to = self.get_action_table()[action_id]
        if self.canonical and side_to_move == 1:
            fr, to = flip_square_180(fr), flip_square_180(to)
        return sq_to_iccs(fr) + sq_to_iccs(to)

    def action_to_uci(self, action_id: int, side_to_move: int = 0) -> str:
        """Convert an action ID back to real-board UCI move (e.g. 'h3e3')."""
        fr, to = self.get_action_table()[action_id]
        if self.canonical and side_to_move == 1:
            fr, to = flip_square_180(fr), flip_square_180(to)
        return sq_to_uci(fr) + sq_to_uci(to)

    def get_fens(self) -> list[str]:
        """Return current FEN strings for all environments."""
        raw = self._call(OP_GET_FENS)
        return raw.decode("utf-8").split("\n")

    def save_game(
        self,
        env_idx: int,
        path: Optional[str] = None,
        event: str = "Python Self-Play",
        red_player: str = "AI",
        black_player: str = "AI",
        result: str = "",
        termination: str = "",
        samples: Optional[list[dict[str, Any]]] = None,
        metadata: Optional[dict[str, Any]] = None,
    ) -> str:
        """Save the current game in slot ``env_idx`` to a JSONL file (with optional MCTS policy/value samples)."""
        body = {
            "path": path or "",
            "event": event,
            "red_player": red_player,
            "black_player": black_player,
            "result": result,
            "termination": termination,
            "samples": samples or [],
            "metadata": metadata or {},
        }
        jbytes = json.dumps(body, ensure_ascii=False).encode("utf-8")
        payload = struct.pack("<II", int(env_idx), len(jbytes)) + jbytes
        return self._call(OP_SAVE_GAME, payload).decode("utf-8")

    def close(self) -> None:
        if self._proc.poll() is None:
            try:
                self._call(OP_CLOSE)
            except Exception:
                pass
            try:
                self._proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                self._proc.kill()

    def __enter__(self) -> "VecXiangQiEnv":
        return self

    def __exit__(self, *args) -> None:
        self.close()


class XiangQiEnv:
    """Single-game convenience wrapper around VecXiangQiEnv(num_envs=1)."""

    def __init__(self, **kwargs) -> None:
        kwargs.pop("num_envs", None)
        self._vec = VecXiangQiEnv(num_envs=1, **kwargs)
        self.obs_channels = self._vec.obs_channels
        self.num_ranks = self._vec.num_ranks
        self.num_files = self._vec.num_files
        self.num_actions = self._vec.num_actions

    def reset(self, fen: str = ""):
        obs, masks, sides = self._vec.reset(fen)
        return obs[0], masks[0], int(sides[0])

    def step(self, action: int):
        obs, masks, rewards, dones, results, sides = self._vec.step([int(action)])
        return obs[0], masks[0], float(rewards[0]), bool(dones[0]), int(results[0]), int(sides[0])

    def fen(self) -> str:
        return self._vec.get_fens()[0]

    def action_to_iccs(self, action_id: int, side_to_move: int = 0) -> str:
        return self._vec.action_to_iccs(action_id, side_to_move)

    def action_to_uci(self, action_id: int, side_to_move: int = 0) -> str:
        return self._vec.action_to_uci(action_id, side_to_move)

    def save_game(self, **kwargs) -> str:
        return self._vec.save_game(0, **kwargs)

    def close(self) -> None:
        self._vec.close()

    def __enter__(self) -> "XiangQiEnv":
        return self

    def __exit__(self, *args) -> None:
        self.close()
