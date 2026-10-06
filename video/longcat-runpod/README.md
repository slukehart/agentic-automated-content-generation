# LongCat-Video-Avatar-1.5 — RunPod Serverless worker

RunPod Serverless endpoint running LongCat-Video-Avatar-1.5 (ATI2V mode): takes an
avatar still image (background already composited in) + a narration WAV, returns
an MP4 of the avatar speaking. **Deployed and verified working end-to-end** at
production video lengths (tested up to 17 segments / ~53s of narration).

## Current deployment

- **Endpoint**: `3cgmaiymghmthr`, image `slukehart/longcat-avatar-runpod:v14`
- **GPU**: A40 (48GB, `AMPERE_48` pool) — switched from an A100 80GB after real
  VRAM measurement showed peak usage plateaus around ~33GB regardless of video
  length, comfortably fitting a 48GB card at roughly half the A100's hourly rate
- **Network volume**: `bk8ztcbroi`, 70GB, `HIGH_PERFORMANCE` tier, `CA-MTL-1` —
  the A40 pool only has capacity in `CA-MTL-1`, which doesn't support `STANDARD`
  volumes, hence the tier change from the original A100 setup's volume
- **FlashBoot**: enabled (cold-start acceleration)
- **Workers**: `min: 0, max: 1` (scale-to-zero; no idle GPU cost)

## What's here

- `handler.py` — RunPod handler: takes `cond_image` + `cond_audio` (base64) +
  `prompt` + optional `num_segments`/`ref_img_index`/`mask_frame_range`, runs
  `run_demo_avatar_single_lowmem.py`, returns the MP4 as base64 plus `applied`
  (the inference args actually used) and `mem_log` (VRAM checkpoints, see below).
- `run_demo_avatar_single_lowmem.py` — vendored from community PR #115 on
  `meituan-longcat/LongCat-Video` (reviewed line-by-line before adopting — see
  the vault decision note). Implements **sequential model offload**: loads the
  text encoder, encodes the prompt, frees it; loads the audio encoder, encodes
  the narration, frees it; only then loads the DiT+VAE+LoRA and runs denoising.
  This is what makes the combined model fit on any single GPU at all — even on
  the A40, the stock upstream demo script's all-at-once loading would OOM.
  Includes `log_mem()` instrumentation at every phase transition (see below).
- `requirements.txt` — merged from upstream's `requirements.txt` +
  `requirements_avatar.txt`, plus several imports absent from both (found via a
  full repo import audit: `regex`, `torchvision`, `Pillow`) and the handler's
  own deps (`runpod`, `huggingface_hub`, `torchao`, `accelerate`).
- `Dockerfile` — `pytorch/pytorch:2.6.0-cuda12.4-cudnn9-devel` base; installs
  `flash-attn` from a **prebuilt wheel** (`mjun0812/flash-attention-prebuild-wheels`,
  matched exactly to this image's torch/CUDA/Python versions) rather than
  compiling from source, which would otherwise take 10-20+ minutes per build.

## Model weights: on a network volume, not baked into the image

The avatar checkpoint + the sibling `LongCat-Video` base repo (tokenizer/text
encoder/VAE) together are ~45GB after filtering out redundant upstream formats
via `allow_patterns` (the untouched repos total ~75GB + ~rest, dominated by
duplicate Whisper formats and an unused full-precision DiT). `handler.py`
downloads both into `/runpod-volume/weights/...` on first cold start, gated by
a `.download_complete` marker file so a partial/interrupted download is
correctly treated as incomplete and retried, not silently accepted.

**The network volume's data center must have both GPU-pool capacity and
volume-tier support for whichever GPU you point this at** — this has bitten us
twice: the A100 SXM variant's data centers don't support network volumes at
all, and the A40's only data center (`CA-MTL-1`) supports `HIGH_PERFORMANCE`
but not `STANDARD`. Check both constraints before changing GPU pools, via the
RunPod MCP's `list-gpu-types` (data centers per GPU) and `list-data-centers`
(volume tiers per data center).

## Real, measured VRAM requirements (resolved — this used to be a guess)

`log_mem()` checkpoints in `run_demo_avatar_single_lowmem.py` report
`torch.cuda.memory_allocated()`/`memory_reserved()` (current and peak) at every
phase transition, returned to the caller as `mem_log` in the job response.
Measured on a real 17-segment (~53s) production-length run:

| Phase | Allocated | Reserved |
|---|---|---|
| Text encoder loaded (11B UMT5-XXL) | 11.36GB | 11.37GB |
| Text encoder freed | 0.01GB | 0.02GB |
| Audio encoder loaded (Whisper-large-v3) | 6.18GB | 6.19GB |
| Audio encoder freed | 0.04GB | 0.09GB |
| DiT+VAE+LoRA steady state (before generation) | 17.44GB | 17.45GB |
| Segment 1 generation peak | 24.60GB | 25.84GB |
| **Peak across all 17 segments** | **31.41GB** | **33.12GB** |

Key findings:
- The naive static estimate (param count × dtype size ≈ 14-15GB steady state)
  significantly undersells real usage — the INT8-quantized DiT's naive
  `QuantizedLinear.forward()` rematerializes a full bf16 copy of its weights on
  every forward call, which is why real peak usage during generation (24-31GB)
  is well above the static weight footprint. This is also why a 24GB GPU
  (L4/3090) categorically cannot run this model — confirmed by direct testing,
  not just inferred.
- Peak VRAM usage **plateaus after the first 2-3 segments and stays flat**
  regardless of total video length (confirmed across segments 3 through 17 in
  the same run) — it does not scale with video duration. A one-time step from
  17.4GB to ~23.6GB happens entering "continuation mode" (carrying the
  previous segment's latent forward for continuity), then stays flat.
  `reserved` creeps slowly after that from allocator fragmentation (the same
  rematerialization issue above), but visibly decelerates rather than growing
  unbounded.
- This means a 48GB card has real headroom (~15GB) for a full production-length
  video, not a razor's-edge fit — the measurement was done at true production
  length (53s / 17 segments), not extrapolated from a short clip.

## Known, fixed bug: multi-segment audio repeat

The vendored PR script's `save_video_ffmpeg()` helper deletes its own
video-only `-cropvideo.mp4` intermediate before returning. Our own concat-list
logic checked for that file's existence and silently fell back to the
**with-audio** `segment_NNN.mp4` files when it was always missing — and each of
those has its audio cropped from **t=0 of the full source audio, every single
segment**, never offset. Concatenating multiple segments stacked repeated
copies of the same early audio slice back-to-back.

Fixed in the final-mux section of `run_demo_avatar_single_lowmem.py`:
`-an` strips any audio from the concat step so it's genuinely video-only
regardless of which files fed it, and the final mux uses explicit
`-map 0:v:0 -map 1:a:0` as a second guard against ffmpeg's default stream
selection ever picking up a stray audio track. Verified fixed via
envelope-correlation analysis on a real job (0.9999 correlation against the
true source audio, no loop).

## Real, measured costs

| GPU | Rate | Real 53s/17-segment video |
|---|---|---|
| A100 80GB (previous) | $2.72/hr | ~41-45 min compute, ~$1.85-1.90/video |
| **A40 48GB (current)** | **$1.22/hr** | **66.6 min compute, ~$1.35/video** |

At 300 videos/month: ~$406/month on A40 vs. ~$570/month on A100 — a measured
~29% reduction. A40 also has far better capacity availability in practice:
queue waits of seconds, not the 12-26 *minutes* regularly seen waiting for A100
capacity. See [[2026-09-22-video-hosting-cloud-comparison]] for the full cost
history, the alternative-model research that was ruled out, and the GPU-tier
decision trail.

## Deploy / redeploy steps

1. Build and push (must target `linux/amd64` from Apple Silicon):
   ```
   docker buildx build --platform linux/amd64 -t <your-registry>/longcat-avatar-runpod:<new-tag> --push .
   ```
2. Update the endpoint's image (`update-endpoint`), then **cycle workers** to
   clear any stale worker still running the old image — a known RunPod
   quirk where old workers can keep accepting jobs after an image update:
   ```
   update-endpoint workers {min: 0, max: 0}
   list-endpoint-workers   # poll until 0
   update-endpoint workers {min: 0, max: 1}
   ```
   Wait ~5-10s after scaling back up before submitting a job, or a
   `409 ENDPOINT_PAUSED` can hit a resubmission that races ahead of propagation.
3. Test with a job payload: `cond_image`, `cond_audio` (base64), `prompt`,
   optional `num_segments`/`ref_img_index`/`mask_frame_range`.

## Not yet done

- A real 8+ segment timing run specifically on A40 to pin down its own
  fixed-overhead/marginal-cost split precisely (currently solved from two data
  points: a 2-segment and a 17-segment run) — not urgent, the real 17-segment
  cost number above is already production-representative.
- `offload_kv_cache` (a separate flag from `use_kv_cache`, hardcoded `False` in
  the script) — moving the per-segment key/value cache to CPU during
  generation could reduce peak VRAM further at some speed cost; untested.
