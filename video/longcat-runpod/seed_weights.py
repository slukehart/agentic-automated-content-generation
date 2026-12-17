"""
Download and verify the model weights onto the network volume.

Run once on a short-lived pod with the volume attached, e.g.:

    WEIGHTS_ROOT=/workspace/weights python3 seed_weights.py

On a Serverless worker the volume is mounted at /runpod-volume, which is the
default WEIGHTS_ROOT.
"""
import os

import weights


def dir_size_gb(path):
    total = 0
    for root, _, files in os.walk(path):
        for name in files:
            total += os.path.getsize(os.path.join(root, name))
    return total / 1e9


def main():
    print(f"Seeding into {weights.WEIGHTS_ROOT}", flush=True)
    weights.seed()
    weights.verify()
    for repo_id, local_dir, revision, _, _ in weights.TARGETS:
        print(f"OK {repo_id}@{revision[:8]}  {dir_size_gb(local_dir):.1f} GB  {local_dir}")


if __name__ == "__main__":
    main()
