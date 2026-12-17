import json
import os

from huggingface_hub import snapshot_download

# The avatar script loads tokenizer/text_encoder/vae from a sibling directory
# (checkpoint_dir/../LongCat-Video), so BASE_DIR must sit next to AVATAR_DIR.
WEIGHTS_ROOT = os.environ.get("WEIGHTS_ROOT", "/runpod-volume/weights")
AVATAR_DIR = os.path.join(WEIGHTS_ROOT, "LongCat-Video-Avatar-1.6")
BASE_DIR = os.path.join(WEIGHTS_ROOT, "LongCat-Video")

AVATAR_REPO = "meituan-longcat/LongCat-Video-Avatar-1.6"
AVATAR_REVISION = "acfc628244201fc53fb6fe8a8903c5bac9bdf68f"  # 2026-11-13
BASE_REPO = "meituan-longcat/LongCat-Video"
BASE_REVISION = "03b55529b1d1d4045f5fbe14d65c8c6e8116b278"  # 2025-10-29

AVATAR_PATTERNS = [
    "base_model_int8/*",
    "loraA/*",
    "loraB/*",
    "whisper-large-v3/config.json",
    "whisper-large-v3/model.safetensors",
    "whisper-large-v3/preprocessor_config.json",
    "whisper-large-v3/generation_config.json",
    "whisper-large-v3/tokenizer_config.json",
    "whisper-large-v3/tokenizer.json",
    "whisper-large-v3/vocab.json",
    "whisper-large-v3/merges.txt",
    "whisper-large-v3/normalizer.json",
    "whisper-large-v3/added_tokens.json",
    "whisper-large-v3/special_tokens_map.json",
    "vocal_separator/*",
    "config.json",
    "model_index.json",
    "scheduler/*",
]
BASE_PATTERNS = ["tokenizer/*", "text_encoder/*", "vae/*"]

AVATAR_REQUIRED_FILES = [
    "base_model_int8/quantized_model.safetensors.index.json",
    "base_model_int8/config.json",
    "loraA/lora.safetensors",
    "loraB/lora.safetensors",
    "whisper-large-v3/model.safetensors",
    "vocal_separator/Kim_Vocal_2.onnx",
    "scheduler/scheduler_config.json",
]
BASE_REQUIRED_FILES = [
    "tokenizer/tokenizer_config.json",
    "tokenizer/spiece.model",
    "tokenizer/tokenizer.json",
    "text_encoder/config.json",
    "text_encoder/model.safetensors.index.json",
    "vae/config.json",
    "vae/diffusion_pytorch_model.safetensors",
]

MARKER = ".download_complete"

TARGETS = [
    (AVATAR_REPO, AVATAR_DIR, AVATAR_REVISION, AVATAR_PATTERNS, AVATAR_REQUIRED_FILES),
    (BASE_REPO, BASE_DIR, BASE_REVISION, BASE_PATTERNS, BASE_REQUIRED_FILES),
]


def _missing_files(local_dir, required_files):
    required = list(required_files)
    for rel_index in [p for p in required_files if p.endswith(".safetensors.index.json")]:
        index_path = os.path.join(local_dir, rel_index)
        if os.path.exists(index_path):
            with open(index_path) as f:
                shards = set(json.load(f)["weight_map"].values())
            required += [os.path.join(os.path.dirname(rel_index), s) for s in sorted(shards)]
    return [p for p in required if not os.path.exists(os.path.join(local_dir, p))]


def _marker_revision(local_dir):
    try:
        with open(os.path.join(local_dir, MARKER)) as f:
            return f.read().strip()
    except FileNotFoundError:
        return None


def _download(repo_id, local_dir, revision, patterns, required_files):
    if _marker_revision(local_dir) == revision:
        return
    os.makedirs(local_dir, exist_ok=True)
    snapshot_download(
        repo_id=repo_id,
        revision=revision,
        local_dir=local_dir,
        token=os.environ.get("HF_TOKEN"),
        allow_patterns=patterns,
    )
    missing = _missing_files(local_dir, required_files)
    if missing:
        raise RuntimeError(
            f"{repo_id}@{revision} downloaded but required files are missing "
            f"(patterns out of sync with the repo layout?): {missing}"
        )
    with open(os.path.join(local_dir, MARKER), "w") as f:
        f.write(revision)


def seed():
    for repo_id, local_dir, revision, patterns, required_files in TARGETS:
        _download(repo_id, local_dir, revision, patterns, required_files)


def verify():
    for repo_id, local_dir, revision, _, required_files in TARGETS:
        found = _marker_revision(local_dir)
        if found != revision:
            raise RuntimeError(
                f"weights not seeded: {local_dir} has revision {found!r}, expected "
                f"{revision!r}. Run seed_weights.py on a pod with the volume attached."
            )
        missing = _missing_files(local_dir, required_files)
        if missing:
            raise RuntimeError(f"weights incomplete in {local_dir}: {missing}")
