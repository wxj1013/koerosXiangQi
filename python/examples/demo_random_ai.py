"""Example Python Xiangqi AI exposed via standard UCCI & UCI protocols.

You can pit this script directly against any engine in the Elo arena, e.g.:
  koeros-xq.exe arena ^
    --engine-a "koeros-xq.exe engine --mode greedy" --proto-a uci ^
    --engine-b "python python/examples/demo_random_ai.py" --proto-b uci ^
    --games 10 --concurrency 2
"""

import sys
from pathlib import Path
import numpy as np

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "python"))

from koeros_xq import BaseXiangQiAI, serve_protocol


class DemoRandomPyAI(BaseXiangQiAI):
    name = "KoerosPy-RandomDemo"
    author = "KoerosXiangQi"

    def __init__(self) -> None:
        self.rng = np.random.default_rng()

    def select_action(self, obs, legal_mask, side_to_move, fen, go_params) -> int:
        legal = np.flatnonzero(legal_mask)
        return int(self.rng.choice(legal))


if __name__ == "__main__":
    serve_protocol(DemoRandomPyAI())
