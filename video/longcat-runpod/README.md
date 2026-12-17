# LongCat-Video-Avatar-1.6 — RunPod Serverless worker

RunPod Serverless endpoint running LongCat-Video-Avatar (ATI2V mode): takes an
avatar still image (background already composited in) + a narration WAV, returns
an MP4 of the avatar speaking.

**Status (as of 2026-12-16): the code in this directory targets Avatar 1.6, but
that has not been built, deployed or run.** Avatar 1.5 was deployed and verified
end-to-end at production lengths (up to 17-21 segments / ~53-65s of narration);
every measurement below was taken on 1.5. See "Upgrading from 1.5 to 1.6" for
what changed and what is still unmeasured.

## Current deployment (live state, checked 2026-12-16)

- **Endpoint**: `3cgmaiymghmthr`, image `slukehart/longcat-avatar-runpod:v14`
  (an Avatar **1.5** build -- 1.6 needs a new image)
- **GPU**: A40 (48GB, `AMPERE_48` pool) — switched from an A100 80GB after real
  VRAM measurement showed peak usage plateaus around ~33GB regardless of video
  length, comfortably fitting a 48GB card at roughly half the A100's hourly rate
- **Network volume**: **none.** The old volume (`bk8ztcbroi`, 70GB,
  `HIGH_PERFORMANCE`, `CA-MTL-1`) was deleted for being unused, and the endpoint
  has no volume attached. The handler cannot run without one: it needs ~47GB
  of weights and the container disk is 20GB. A replacement has
  to be in `CA-MTL-1` (the only data center with A40 capacity, and it only
  supports `HIGH_PERFORMANCE`, $0.14/GB-month), sized for 1.6 plus the base repo
  (~47GB; ~70GB if 1.5 is kept for rollback), and attached to the endpoint.
- **FlashBoot**: enabled (cold-start acceleration)
- **Workers**: `min: 0, max: 0` — RunPod zeroes max workers on endpoints idle for
  7 days; raise to `max: 1` after attaching a volume. (The Kokoro endpoint is
  also at `max: 0`.)

## What's here

- `handler.py` — RunPod handler (verifies seeded weights, never downloads; see `weights.py` and `seed_weights.py`): takes `cond_image` + `cond_audio` (base64) +
  `prompt` + optional `num_segments`/`ref_img_index`/`mask_frame_range`/
  `mix_steps`/`mix_alpha`, runs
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
encoder/VAE) together are ~47GB after filtering out redundant upstream formats
via `allow_patterns` (the untouched repos total ~78GB + the base repo,
dominated by duplicate Whisper formats and an unused full-precision DiT).
`seed_weights.py` downloads both into `$WEIGHTS_ROOT` (default
`/runpod-volume/weights`) once, from a short-lived pod with the volume attached
(`WEIGHTS_ROOT=/workspace/weights python3 seed_weights.py`). The handler never
downloads: it only calls `weights.verify()` and returns an error ("weights not
seeded ...") if the volume is empty or was seeded for a different revision, so
no job pays for a download or races another worker writing the volume.

All download logic lives in `weights.py`: both repos are pinned to HF commits
(`AVATAR_REVISION`, `BASE_REVISION`), the `.download_complete` marker stores the
revision and is written only after every required file and every shard listed in
the weight indexes exists, so an interrupted download or a filter pattern that
matches nothing (1.5's `lora/*` matches nothing in 1.6) fails loudly. To move to
a new revision, bump it in `weights.py`, use a new `AVATAR_DIR` name, and
re-seed.

**The network volume's data center must have both GPU-pool capacity and
volume-tier support for whichever GPU you point this at** — this has bitten us
twice: the A100 SXM variant's data centers don't support network volumes at
all, and the A40's only data center (`CA-MTL-1`) supports `HIGH_PERFORMANCE`
but not `STANDARD`. Check both constraints before changing GPU pools, via the
RunPod MCP's `list-gpu-types` (data centers per GPU) and `list-data-centers`
(volume tiers per data center).

## Real, measured VRAM requirements (measured on Avatar 1.5, not yet on 1.6)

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

The vendored PR script's `save_video_ffmpeg()` helper (the 1.5-era version)
made and then deleted its own video-only `-cropvideo.mp4` intermediate before
returning; the version pinned for 1.6 never creates one at all. Either way, our
own concat-list logic checked for that file's existence and silently fell back to the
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

## Real, measured costs (Avatar 1.5, KV cache on)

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

## Upgrading from 1.5 to 1.6

What changed upstream (checked against the HF repos and LongCat-Video
`58eb336e`, 2026-11-15):

- **Weights**: the DiT (`base_model`, `base_model_int8`) is new. Whisper,
  `vocal_separator/` and `scheduler/` are byte-identical to 1.5. The int8 shard
  layout and configs are unchanged, so the custom streaming loader still works.
- **LoRAs**: `lora/dmd_lora.safetensors` is gone; there are now
  `loraA/lora.safetensors` (DMD) and `loraB/lora.safetensors` (OPSD).
- **Code**: needs the newer LongCat-Video commit (Dockerfile
  `LONGCAT_VIDEO_SHA`). Upstream's non-mixing LoRA path (`merge_lora`) requires
  `nn.Linear` and cannot be used with our int8 `QuantizedLinear` layers, so the
  vendored script loads both LoRAs dynamically and mixes them
  (`enable_lora_mix`). Upstream turns the KV cache off whenever it mixes.
- **Not applicable on an A40**: `--use_fp8` (needs Ada/Hopper, and can't be
  combined with int8), FlashAttention 3 (Hopper only), and
  `--compile_dit/--compile_vae` (would recompile on every scale-to-zero cold
  start).

What the vendored script does now (`mix_steps` / `mix_alpha` job args):

| Mode | Args | LoRA | KV cache | Status |
|---|---|---|---|---|
| (a) upstream README examples | `mix_steps=4, mix_alpha=1.0` | DMD for steps 0-3, OPSD for 4-7 | off | intended 1.6 quality |
| (b) cheaper | `mix_steps=0` (`--lora_multiplier` 0.8) | OPSD only | on | faster; **not validated by upstream** |

(4/1.0 is what upstream's README example commands pass; upstream's own argparse
defaults are 3 / 0.5. The README also says 4/1.0 "disables mixing", but the code
does the opposite -- any `mix_steps > 0` mixes. We follow the code.)

The final mux and the handler are strict: every ffmpeg step is checked and the
handler returns only `final_video.mp4`, so a failed mux surfaces as a job error
instead of a wrong or video-only mp4. `--use_torchao` is rejected because it
would silently drop the LoRAs.

**Still unmeasured -- each needs a paid A40 run:**

- Peak VRAM with two LoRAs resident and no KV cache (1.5 baseline: 31.4GB
  allocated / 33.1GB reserved of 48GB).
- Minutes and dollars per production-length video for modes (a) and (b)
  (1.5 baseline: ~3.9 min/segment; the Go client's `jobTimeout` is 2h).
- Whether 1.6 actually looks better on our avatar and image, and the right
  `ref_img_index` / `mask_frame_range` (upstream's 1.6 default for
  `mask_frame_range` is 0; our 1.5 tuning used 3).
- The final mux re-encodes at crf 23 because upstream's new
  `save_video_ffmpeg` writes crf 16, which roughly doubled file size in a local
  test (4.0MB -> 7.6MB+ for 55s). RunPod documents input payload limits
  (`/run` 10MB, `/runsync` 20MB) but no result-size limit we could find, so
  keep the returned video small.

## Deploy / redeploy steps

0. **Create and attach a network volume, then seed it** (see "Current
   deployment" and "Model weights"). Without seeded weights every job returns
   "weights not seeded".

1. Build locally as `content-gen` (must target `linux/amd64` from Apple Silicon;
   `--load` puts the image in the local Docker daemon):
   ```
   docker buildx build --platform linux/amd64 -t content-gen --load .
   ```
   To deploy, retag and push: `docker tag content-gen <your-registry>/content-gen:<new-tag>`
   then `docker push <your-registry>/content-gen:<new-tag>`.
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
