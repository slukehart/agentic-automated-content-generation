# Kokoro-82M — RunPod Serverless worker

RunPod Serverless worker for narration TTS, replacing the local
`cmd/testttsprompt/generate_audio.py` subprocess call that `video.GenerateNarration`
used during development. Runs on a **CPU pool** — Kokoro-82M is small enough
that no GPU is needed, unlike the LongCat avatar step.

**Deployed and verified working** in a real full pipeline run (2026-10-06).

## Current deployment

- **Endpoint**: `quzv9vacemmp6n`, image `slukehart/kokoro-runpod:v1`
- **CPU**: `cpu3c` (Compute-Optimized), 2 vCPU / 4GB RAM, $0.036/vCPU-hr
  serverless (~$0.072/hr while active)
- **Workers**: `min: 0, max: 0` as of 2026-12-16 -- RunPod zeroes max workers
  on endpoints idle for 7 days, so narration is currently down; set `max: 1`
  (scale-to-zero) to bring it back. Nothing else needs to change: no volume,
  weights are baked into the image.
- No network volume — weights are baked into the image
- Real measured execution time: ~4s for a single sentence (excluding cold
  start, which only happens once per worker and added ~61s on the very first
  job after creation)

## What's here

- `handler.py` — RunPod handler: takes `text`, returns a base64 WAV (24kHz
  mono). Loads the Kokoro pipeline once at import time so a warm worker
  reuses it across jobs instead of reloading per request.
- `requirements.txt` — `kokoro==0.9.4` (the version installed locally, used to
  build and test `cmd/testttsprompt/generate_audio.py`) plus `soundfile`,
  `numpy`, `runpod`.
- `Dockerfile` — `python:3.11-slim` base (no CUDA needed), installs
  `espeak-ng` (misaki's fallback phonemizer for out-of-vocabulary words,
  matching what's installed locally via Homebrew) and a CPU-only torch wheel,
  then **bakes Kokoro's weights into the image at build time** — unlike
  LongCat's ~45GB combined checkpoint (avatar + base repo), Kokoro's ~300MB is
  small enough that there's no cold-start download worth avoiding with a
  network volume.

## Redeploy steps (if the handler/image ever changes)

1. ```
   docker buildx build --platform linux/amd64 \
     -t <your-registry>/kokoro-runpod:<new-tag> --push .
   ```
   (must target `linux/amd64` explicitly when building from this Mac).
2. Update the existing endpoint's image (RunPod MCP `update-endpoint` or
   `runpodctl`) rather than creating a new one, unless the CPU/worker config
   also needs to change.
3. `RUNPOD_KOKORO_ENDPOINT_ID` in `.env` stays the same (`quzv9vacemmp6n`)
   unless a new endpoint is created.
4. Test with a job payload `{"input": {"text": "Hello, this is a test."}}` —
   response should be `{"audio_b64": "<base64 WAV>"}`.

## Why this exists

`video.GenerateNarration` originally shelled out to a local `.venv` running
`cmd/testttsprompt/generate_audio.py` — functional for development, but it
ties the whole pipeline to this specific dev machine (local Python install,
Kokoro weights cached on disk) and blocks any attempt at scheduling or running
the pipeline from CI/a server. Moving narration to its own serverless
endpoint removes that dependency, matching the pattern already used for the
LongCat avatar step.
