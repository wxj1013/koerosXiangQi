"""Standard UCCI / UCI engine adapter for Python / PyTorch Xiangqi AIs.

Subclass ``BaseXiangQiAI`` and call ``serve_protocol(your_ai)`` to expose any Python
model as a standard UCCI & UCI engine executable, compatible with:
  - ``koeros-xq.exe arena`` (built-in multi-threaded Elo evaluation)
  - Cutechess-cli / Fairy-Stockfish / Pikafish matches
  - ElephantEye / Pengfei / PyChess GUIs
"""

from __future__ import annotations

import sys
from abc import ABC, abstractmethod
from typing import Optional

import numpy as np

from .env import XiangQiEnv, flip_square_180


class BaseXiangQiAI(ABC):
    """Interface for plugging a Python/PyTorch AI into standard UCCI/UCI protocols."""

    name: str = "KoerosPyAI"
    author: str = "KoerosXiangQi"

    @abstractmethod
    def select_action(
        self,
        obs: np.ndarray,
        legal_mask: np.ndarray,
        side_to_move: int,
        fen: str,
        go_params: dict[str, int],
    ) -> int:
        """Choose a legal canonical action ID (0..2085) where ``legal_mask[action_id] == 1``."""


def _parse_iccs_sq(s: str) -> tuple[int, int]:
    s = s.strip().lower()
    return int(s[1]) * 9 + (ord(s[0]) - ord("a")), int(s[3]) * 9 + (ord(s[2]) - ord("a"))


def _parse_uci_sq(s: str) -> tuple[int, int]:
    s = s.strip().lower()
    ff = ord(s[0]) - ord("a")
    idx = 1
    while idx < len(s) and s[idx].isdigit():
        idx += 1
    fr = int(s[1:idx]) - 1
    tf = ord(s[idx]) - ord("a")
    tr = int(s[idx + 1 :]) - 1
    return fr * 9 + ff, tr * 9 + tf


def _parse_go_params(tokens: list[str]) -> dict[str, int]:
    params: dict[str, int] = {}
    i = 0
    while i < len(tokens):
        key = tokens[i].lower()
        if key in ("movetime", "time", "depth", "nodes", "wtime", "btime", "winc", "binc") and i + 1 < len(tokens):
            try:
                params["movetime" if key == "time" else key] = int(tokens[i + 1])
            except ValueError:
                pass
            i += 2
        else:
            i += 1
    return params


def serve_protocol(ai: BaseXiangQiAI, binary_path: Optional[str] = None) -> None:
    """Run an auto-detecting UCCI / UCI engine loop on stdin/stdout."""
    env = XiangQiEnv(canonical=True, auto_reset=False, binary_path=binary_path)
    action_table = env._vec.get_action_table()
    move_to_action = {pair: idx for idx, pair in enumerate(action_table)}

    proto = "ucci"
    obs, mask, side = env.reset()

    def send(line: str) -> None:
        sys.stdout.write(line + "\n")
        sys.stdout.flush()

    try:
        for raw_line in sys.stdin:
            line = raw_line.strip()
            if not line:
                continue
            tokens = line.split()
            cmd = tokens[0].lower()

            if cmd == "ucci":
                proto = "ucci"
                send(f"id name {ai.name}")
                send(f"id author {ai.author}")
                send("ucciok")

            elif cmd == "uci":
                proto = "uci"
                send(f"id name {ai.name}")
                send(f"id author {ai.author}")
                send("option name UCI_Variant type combo default xiangqi var xiangqi")
                send("uciok")

            elif cmd == "isready":
                send("readyok")

            elif cmd in ("ucinewgame", "uccinewgame"):
                obs, mask, side = env.reset()

            elif cmd == "position":
                args = tokens[1:]
                if not args:
                    continue
                idx = 0
                if args[0] == "startpos":
                    obs, mask, side = env.reset()
                    idx = 1
                elif args[0] == "fen":
                    idx = 1
                    fen_parts = []
                    while idx < len(args) and args[idx] != "moves":
                        fen_parts.append(args[idx])
                        idx += 1
                    obs, mask, side = env.reset(" ".join(fen_parts))
                if idx < len(args) and args[idx] == "moves":
                    for mv_str in args[idx + 1 :]:
                        try:
                            fr, to = _parse_uci_sq(mv_str) if proto == "uci" else _parse_iccs_sq(mv_str)
                        except Exception:
                            fr, to = _parse_iccs_sq(mv_str) if proto == "uci" else _parse_uci_sq(mv_str)
                        if side == 1:
                            fr, to = flip_square_180(fr), flip_square_180(to)
                        act_id = move_to_action.get((fr, to), -1)
                        if act_id >= 0 and mask[act_id] == 1:
                            obs, mask, _, _, _, side = env.step(act_id)

            elif cmd == "go":
                legal_ids = np.flatnonzero(mask)
                if len(legal_ids) == 0:
                    send("nobestmove" if proto == "ucci" else "bestmove (none)")
                    continue
                go_params = _parse_go_params(tokens[1:])
                chosen = int(ai.select_action(obs, mask, side, env.fen(), go_params))
                if chosen < 0 or chosen >= len(mask) or mask[chosen] == 0:
                    chosen = int(legal_ids[0])
                mv_out = env.action_to_uci(chosen, side) if proto == "uci" else env.action_to_iccs(chosen, side)
                send(f"bestmove {mv_out}")

            elif cmd == "quit":
                if proto == "ucci":
                    send("bye")
                break
    finally:
        env.close()
