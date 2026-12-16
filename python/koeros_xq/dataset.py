"""Training dataset utilities for reading KoerosXiangQi JSONL game records.

Produces bit-for-bit identical (16, 10, 9) canonical float32 tensors as the Go worker,
ready for PyTorch supervised learning (imitation learning) or AlphaZero RL training.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from pathlib import Path
from typing import Iterator, Optional

import numpy as np

STANDARD_START_FEN = "rnbakabnr/9/1c5c1/p1p1p1p1p/9/9/P1P1P1P1P/1C5C1/9/RNBAKABNR w - - 0 1"

# Matches Go engine PieceType numbering: K=1, A=2, B=3, N=4, R=5, C=6, P=7
_FEN_CHAR_TO_PIECE = {
    "K": (0, 0), "A": (0, 1), "B": (0, 2), "E": (0, 2), "N": (0, 3), "H": (0, 3), "R": (0, 4), "C": (0, 5), "P": (0, 6),
    "k": (1, 0), "a": (1, 1), "b": (1, 2), "e": (1, 2), "n": (1, 3), "h": (1, 3), "r": (1, 4), "c": (1, 5), "p": (1, 6),
}


@dataclass
class TrainingSample:
    """Single ply training example extracted from a recorded game."""

    obs: np.ndarray            # shape (16, 10, 9), float32
    action_id: int             # canonical (or raw) action index in [0, 2085]
    value: float               # outcome from side-to-move perspective: +1.0, 0.0, or -1.0
    policy: Optional[dict[int, float]]  # optional sparse MCTS policy {action_id: prob}
    side_to_move: int          # 0=Red, 1=Black
    ply: int
    game_id: str


def _parse_fen_board(fen: str) -> tuple[list[Optional[tuple[int, int]]], int, int]:
    fields = fen.strip().split()
    ranks = fields[0].split("/")
    board: list[Optional[tuple[int, int]]] = [None] * 90
    for i, rstr in enumerate(ranks):
        rank = 9 - i
        file_idx = 0
        for ch in rstr:
            if "1" <= ch <= "9":
                file_idx += int(ch)
            else:
                board[rank * 9 + file_idx] = _FEN_CHAR_TO_PIECE[ch]
                file_idx += 1
    side = 0 if fields[1].lower() in ("w", "r") else 1
    half_move = int(fields[4]) if len(fields) >= 5 and fields[4].isdigit() else 0
    return board, side, half_move


def _encode_board(
    board: list[Optional[tuple[int, int]]],
    side: int,
    half_move: int,
    canonical: bool = True,
    half_move_limit: int = 120,
) -> np.ndarray:
    obs = np.zeros((16, 10, 9), dtype=np.float32)
    flip = canonical and (side == 1)

    for sq, item in enumerate(board):
        if item is None:
            continue
        color, pt_idx = item
        out_sq = (89 - sq) if flip else sq
        plane = pt_idx
        if canonical:
            if color != side:
                plane += 7
        else:
            if color == 1:
                plane += 7
        obs[plane, out_sq // 9, out_sq % 9] = 1.0

    if half_move_limit > 0:
        obs[14, :, :] = min(1.0, float(half_move) / float(half_move_limit))
    if side == 0:
        obs[15, :, :] = 1.0
    return obs


def encode_fen_observation(
    fen: str,
    canonical: bool = True,
    half_move_limit: int = 120,
) -> np.ndarray:
    """Encode a Xiangqi FEN string into the exact (16, 10, 9) float32 tensor used by Go."""
    board, side, half_move = _parse_fen_board(fen)
    return _encode_board(board, side, half_move, canonical=canonical, half_move_limit=half_move_limit)


def _parse_iccs(move_str: str) -> tuple[int, int]:
    s = move_str.strip().lower()
    ff = ord(s[0]) - ord("a")
    fr = int(s[1])
    tf = ord(s[2]) - ord("a")
    tr = int(s[3])
    return fr * 9 + ff, tr * 9 + tf


def _result_to_red_value(result: str) -> Optional[float]:
    if result == "1-0":
        return 1.0
    if result == "0-1":
        return -1.0
    if result == "1/2-1/2":
        return 0.0
    return None


class GameRecordReader:
    """Stream GameRecord dicts from one or more .jsonl files."""

    def __init__(self, paths: str | Path | list[str | Path]) -> None:
        if isinstance(paths, (str, Path)):
            self.paths = [Path(paths)]
        else:
            self.paths = [Path(p) for p in paths]

    def __iter__(self) -> Iterator[dict]:
        for path in self.paths:
            if not path.is_file():
                continue
            with path.open("r", encoding="utf-8") as f:
                for line in f:
                    line = line.strip()
                    if not line:
                        continue
                    yield json.loads(line)


def iter_training_samples(
    paths: str | Path | list[str | Path],
    canonical: bool = True,
    include_unfinished: bool = False,
    half_move_limit: int = 120,
) -> Iterator[TrainingSample]:
    """Yield per-ply ``TrainingSample`` objects from saved .jsonl game records."""
    reader = GameRecordReader(paths)
    for rec in reader:
        red_val = _result_to_red_value(rec.get("result", "*"))
        if red_val is None and not include_unfinished:
            continue
        if red_val is None:
            red_val = 0.0

        initial_fen = rec.get("initial_fen") or STANDARD_START_FEN
        board, side, half_move = _parse_fen_board(initial_fen)
        moves = rec.get("moves") or []
        samples_meta = rec.get("samples") or []
        game_id = rec.get("game_id", "")

        for ply, mv_str in enumerate(moves):
            obs = _encode_board(
                board,
                side,
                half_move,
                canonical=canonical,
                half_move_limit=half_move_limit,
            )

            sample_entry = samples_meta[ply] if ply < len(samples_meta) else {}
            if canonical:
                action_id = int(sample_entry.get("canonical_action_id", -1))
            else:
                action_id = int(sample_entry.get("action_id", -1))

            policy_raw = sample_entry.get("policy")
            policy = {int(k): float(v) for k, v in policy_raw.items()} if policy_raw else None

            # Prefer explicit game outcome from current side's perspective
            val = red_val if side == 0 else -red_val

            yield TrainingSample(
                obs=obs,
                action_id=action_id,
                value=val,
                policy=policy,
                side_to_move=side,
                ply=ply,
                game_id=game_id,
            )

            # Advance board state
            fr, to = _parse_iccs(mv_str)
            captured = board[to] is not None
            board[to] = board[fr]
            board[fr] = None
            half_move = 0 if captured else (half_move + 1)
            side ^= 1
