"""
RunPod Serverless handler for LongCat-Video-Avatar-1.6 (ATI2V mode).

Job input:
{
    "cond_image": "<base64 PNG/JPG>",   # avatar still, background already composited in
    "cond_audio": "<base64 WAV>",       # narration from the Kokoro serverless step
    "prompt": "<scene-descriptive text>",
    "num_segments": 1,           # optional, default 1
    "ref_img_index": 10,         # optional, script default 10 (0-24 anchors harder)
    "mask_frame_range": 0,       # optional, script default 0
    "mix_steps": 4,              # optional, script default 4 (0 = OPSD LoRA only, KV cache on)
    "mix_alpha": 1.0             # optional, script default 1.0
}

Job output:
{
    "video_b64": "<base64 MP4>",
    "output_file": "<name of the chosen mp4>",
    "applied": {...},            # the optional args actually passed to the script
    "mem_log": [...]             # VRAM checkpoints from log_mem() in the script,
                                  # one line per phase transition -- the last
                                  # line's peak_allocated/peak_reserved is the
                                  # true VRAM ceiling for the whole run, used to
                                  # decide whether a smaller GPU tier would fit.
}

Model weights are expected on a RunPod Network Volume mounted at /runpod-volume,
seeded once by seed_weights.py and reused across invocations (see weights.py)
rather than baked into the image, since the avatar-1.6 checkpoint is tens of GB.
The handler only verifies them and returns an error if the volume isn't seeded.
"""
import base64
import json
import os
import subprocess
import tempfile

import runpod
from weights import AVATAR_DIR, verify

CHECKPOINT_DIR = AVATAR_DIR
REPO_DIR = "/app/LongCat-Video"


def handler(job):
    job_input = job["input"]

    try:
        verify()
    except RuntimeError as e:
        return {"error": str(e)}

    with tempfile.TemporaryDirectory() as tmp:
        image_path = os.path.join(tmp, "cond_image.png")
        audio_path = os.path.join(tmp, "cond_audio.wav")
        input_json_path = os.path.join(tmp, "input.json")
        output_dir = os.path.join(tmp, "outputs")
        os.makedirs(output_dir, exist_ok=True)

        with open(image_path, "wb") as f:
            f.write(base64.b64decode(job_input["cond_image"]))
        with open(audio_path, "wb") as f:
            f.write(base64.b64decode(job_input["cond_audio"]))

        with open(input_json_path, "w") as f:
            json.dump(
                {
                    "prompt": job_input["prompt"],
                    "cond_image": image_path,
                    "cond_audio": {"person1": audio_path},
                },
                f,
            )

        # run_demo_avatar_single_lowmem.py (vendored community PR #115) instead
        # of the official demo script -- sequential offload fits Avatar-1.x on
        # a single GPU; the official script's all-at-once loading OOMs.
        # Hardcoded to avatar-v1.5 + 8-step distill internally, so no
        # --use_int8/--use_distill/--model_type/--context_parallel_size flags.
        # Still needs torchrun's env vars for its dist.init_process_group call.
        # --use_torchao deliberately omitted: its weight-conversion step
        # dequantizes int8 -> bf16 before re-quantizing (a transient ~2x DiT
        # size spike) to apply optimized kernels -- a real speed win on GPUs
        # with headroom (confirmed no-op-to-beneficial on H100 in the PR's own
        # corrected benchmark thread), but it OOMs on a 24GB card that has none
        # to spare. Sequential offload alone is what fixes our OOM.
        # num_segments: segment 1 is 93 frames (3.72s @ 25fps); each later
        # segment reuses 13 frames as conditioning and adds 80 (3.2s). A call
        # never produces more regardless of audio length, so a 52s narration
        # needs 17 segments (job caller's job; see video.segmentsFor in Go).
        num_segments = int(job_input.get("num_segments", 1))

        cmd = [
            "torchrun",
            "--nproc_per_node=1",
            "run_demo_avatar_single_lowmem.py",
            f"--checkpoint_dir={CHECKPOINT_DIR}",
            "--stage_1=ai2v",
            f"--input_json={input_json_path}",
            f"--output_dir={output_dir}",
            f"--num_segments={num_segments}",
        ]

        # Optional drift-tuning args, forwarded only when the job sets them so
        # the script's own defaults apply otherwise. "applied" is echoed in
        # the response so the caller can confirm what was used.
        applied = {"num_segments": num_segments}
        for key, cast in (
            ("ref_img_index", int),
            ("mask_frame_range", int),
            ("mix_steps", int),
            ("mix_alpha", float),
        ):
            value = job_input.get(key)
            if value is not None:
                applied[key] = cast(value)
                cmd.append(f"--{key}={applied[key]}")
        print(f"[handler] inference args: {applied}", flush=True)

        # The naive QuantizedLinear.forward rematerializes a full bf16 weight
        # from int8 on every forward call, fragmenting the allocator over the
        # denoising loop's many layers/steps until it OOMs despite having
        # "reserved but unallocated" memory (seen directly in a prior run's
        # error). expandable_segments lets the allocator reuse that fragmented
        # space instead of failing -- PyTorch's own OOM message suggests it.
        env = os.environ.copy()
        env["PYTORCH_CUDA_ALLOC_CONF"] = "expandable_segments:True"

        result = subprocess.run(cmd, cwd=REPO_DIR, capture_output=True, text=True, env=env)
        # VRAM checkpoints from run_demo_avatar_single_lowmem.py's log_mem() --
        # pulled out of the full stdout (which also has shard-load/tqdm noise)
        # so the response stays small regardless of job outcome.
        mem_log = [line for line in result.stdout.splitlines() if line.startswith("[MEM]")]
        if result.returncode != 0:
            return {"error": f"inference failed: {result.stderr[-4000:]}", "mem_log": mem_log}

        # Other mp4s here are intermediates (video-only or wrong audio); never return them.
        chosen = "final_video.mp4"
        video_path = os.path.join(output_dir, chosen)
        if not os.path.isfile(video_path) or os.path.getsize(video_path) == 0:
            return {
                "error": "no final_video.mp4 produced (mux step failed?)",
                "stdout": result.stdout[-2000:],
                "mem_log": mem_log,
            }
        with open(video_path, "rb") as f:
            video_b64 = base64.b64encode(f.read()).decode("utf-8")

        return {"video_b64": video_b64, "output_file": chosen, "applied": applied, "mem_log": mem_log}


runpod.serverless.start({"handler": handler})
