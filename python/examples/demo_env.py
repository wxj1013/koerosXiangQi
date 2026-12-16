"""Benchmark vectorized Go+Python self-play and verify JSONL training dataset round-trip."""

import os
import sys
import tempfile
import time
from pathlib import Path

import numpy as np

# Allow running directly without pip install
ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "python"))

from koeros_xq import VecXiangQiEnv, iter_training_samples, encode_fen_observation


def main() -> None:
    num_envs = 64
    num_steps = 200
    rng = np.random.default_rng(42)

    with tempfile.TemporaryDirectory() as tmpdir:
        rec_path = os.path.join(tmpdir, "selfplay_demo.jsonl")
        with VecXiangQiEnv(
            num_envs=num_envs,
            canonical=True,
            max_plies=120,
            auto_reset=True,
            record_path=rec_path,
        ) as env:
            obs, masks, sides = env.reset()
            print(f"Initialized VecXiangQiEnv: obs={obs.shape} ({obs.dtype}), masks={masks.shape}")

            # Verify bit-for-bit parity between Go tensor encoding and Python dataset encoding
            py_obs0 = encode_fen_observation(env.get_fens()[0], canonical=True)
            assert np.array_equal(obs[0], py_obs0), "Tensor mismatch between Go and Python!"
            print("Go <-> Python canonical (16, 10, 9) tensor parity: EXACT MATCH")

            total_games = 0
            t0 = time.perf_counter()
            for _ in range(num_steps):
                # Vectorized fast random legal action selection
                probs = masks * rng.random(masks.shape, dtype=np.float32)
                actions = probs.argmax(axis=1).astype(np.int32)
                obs, masks, rewards, dones, results, sides = env.step(actions)
                total_games += int(dones.sum())
            elapsed = time.perf_counter() - t0

            total_plies = num_envs * num_steps
            print(
                f"Stepped {total_plies} plies across {num_envs} parallel envs in {elapsed:.3f}s "
                f"({total_plies / elapsed:,.0f} plies/sec, {total_games} finished games recorded)"
            )

        # Read back training samples from recorded JSONL
        sample_count = 0
        for sample in iter_training_samples(rec_path, canonical=True):
            assert sample.obs.shape == (16, 10, 9)
            assert 0 <= sample.action_id < 2086
            assert sample.value in (-1.0, 0.0, 1.0)
            sample_count += 1
        print(f"Loaded & verified {sample_count} training samples from JSONL!")


if __name__ == "__main__":
    main()
