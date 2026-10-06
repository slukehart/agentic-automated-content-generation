---
type: architecture
component: video
status: current
created: 2026-03-17
updated: 2026-10-06
tags: [video, runpod, longcat, kokoro]
---

## Overview

Video generation produces the AI avatar video narrating the news summary, as two
separate RunPod Serverless calls: narration (text → WAV via Kokoro-82M) and
avatar animation (still image + WAV → MP4 via LongCat-Video-Avatar-1.5). This
replaced HeyGen (removed for cost — see [[2026-03-16-custom-model-over-heygen]])
and an intermediate AWS-GPU custom-model plan that was never built.

## How It Works

`video/video.go` exposes two functions, both calling RunPod Serverless endpoints
over HTTP (no local model execution, no GPU needed on the machine running the
pipeline):

- **`GenerateNarration(text, outputPath string) error`** — submits `text` to the
  Kokoro-82M endpoint (`video/kokoro-runpod/`, CPU pool), writes the returned
  WAV to `outputPath`.
- **`GenerateAvatarVideo(imagePath, audioPath, prompt, outputPath string) (*VideoResponse, error)`**
  and **`GenerateAvatarVideoWithOptions(imagePath, audioPath, outputPath string, opts Options) (*VideoResponse, error)`**
  — reads the image and audio files, measures the audio's real duration
  (`wavDuration()`, parses the WAV header directly), computes how many LongCat
  "segments" are needed (`segmentsFor()` — each segment is a fixed ~3.7s of
  video for the first segment, ~3.2s for each continuation segment, regardless
  of input audio length), submits to the LongCat endpoint
  (`video/longcat-runpod/`, GPU pool), polls until the job completes, decodes
  and writes the resulting MP4.

Both functions share a `submitAndAwaitJob()` helper that submits a job, polls
`/status` every 15s until a terminal state, and returns the decoded `output`
object or an error. `Options{Prompt, RefImgIndex, MaskFrameRange}` lets a caller
override LongCat's drift-tuning defaults (`ref_img_index` anchors harder to the
reference image at lower values; `mask_frame_range` reduces repeated motion at
higher values) — added after real jobs showed visible motion drift needing
tuning.

`VideoResponse{Status, Message, Duration, JobID, Applied, MemLog}` — `Applied`
echoes back which optional inference args the handler actually used; `MemLog`
carries VRAM checkpoints from the LongCat script's `log_mem()` instrumentation
(added to answer, empirically, what GPU tier the model actually needs — see
[[2026-09-22-video-hosting-cloud-comparison]]).

## Target Architecture

| Attribute | Current Spec |
|-----------|-------------|
| Resolution | 480p (LongCat's supported resolutions are 480p/720p; 480p used in production) |
| Duration | ~60 seconds target (driven by the summary's word count — see [[metadata-generation]]); real output varies with actual narration length (e.g. a real run produced 52.2s) |
| Content | AI avatar narrating the news summary, newsroom background baked into the same still image |
| Hosting | RunPod Serverless — Kokoro on a CPU pool, LongCat on an A40 48GB GPU pool |
| Input | Narration WAV (from Kokoro) + a single still image with avatar and background already composited (from Grok, see [[metadata-generation]]) |
| Output | MP4 file saved locally as `{contentID}_final.mp4` |

## Integration Point

`main.go` calls narration, then avatar video generation, in sequence after
metadata and background-image generation and before manifest creation:

```go
audioPath := fmt.Sprintf("audio/%s.wav", contentID)
if err := video.GenerateNarration(enrichedContent.Summary, audioPath); err != nil {
    log.Fatalf("Narration failed: %v", err)
}

videoResp, err := video.GenerateAvatarVideo(backgroundResult.ImagePath, audioPath, "", finalPath)
```

`videoResp.Duration` (the real narration audio duration, not an estimate) is
stored in the manifest's media info alongside the video path.

## Key Files

- `video/video.go` — `GenerateNarration`, `GenerateAvatarVideo`,
  `GenerateAvatarVideoWithOptions`, `segmentsFor`, `wavDuration`,
  `submitAndAwaitJob` (shared RunPod submit/poll logic)
- `video/video_test.go` — unit tests for `wavDuration` and `segmentsFor`,
  including a regression case from a real job (`segmentsFor` must return 15 for
  48.52s and 16 for 48.53s, from a real run that found the boundary)
- `video/longcat-runpod/` — the LongCat RunPod handler, Dockerfile, and vendored
  sequential-offload inference script; see that directory's README for the full
  deployment history and real VRAM/cost measurements
- `video/kokoro-runpod/` — the Kokoro RunPod handler and Dockerfile; written and
  deployed on a RunPod CPU serverless endpoint (see that directory's README)
- `cmd/testavatarprompt/` — test harness for the Grok avatar+background image
  generation step alone
- `cmd/testttsprompt/` — local dev harness for Kokoro narration (the script this
  was built from before the serverless endpoint existed); `generate_audio.py`
  here is also what the Kokoro Docker image's `handler.py` is based on
- `cmd/testavatarvideo/` — drift/cost-measurement test harness: trims a real
  narration file to a target length and renders via the real `video` package
  functions, printing `VideoResponse.MemLog`. This is what every real cost and
  VRAM measurement referenced in [[2026-09-22-video-hosting-cloud-comparison]]
  came from — not synthetic benchmarks.

## Dependencies

- Depends on: narration text from `news.GenerateEnrichedNewsContent`, the
  composited avatar+background image from `news.GenerateNewsroomBackground`
  (see [[metadata-generation]])
- Used by: `main.go`; output path and real duration stored in
  `metadata.MediaInfo` (see [[manifest-system]])

## Configuration

| Env Var | Required | Description |
|---------|----------|--------------|
| `RUNPOD_API_KEY` | Yes | Authenticates both the LongCat and Kokoro RunPod calls |
| `RUNPOD_ENDPOINT_ID` | Yes | LongCat avatar-video endpoint |
| `RUNPOD_KOKORO_ENDPOINT_ID` | Yes | Kokoro narration endpoint (`quzv9vacemmp6n`), see `video/kokoro-runpod/README.md` |
| `HF_TOKEN` | Set on the RunPod endpoint (not local) | Used by the LongCat handler to download model weights from Hugging Face |

## Related

- [[pipeline-overview]] — where this fits in the pipeline
- [[2026-03-16-custom-model-over-heygen]] — decision to move off HeyGen (the AWS-GPU plan it describes was never built; this note documents what was actually built instead)
- [[2026-09-22-video-hosting-cloud-comparison]] — the GPU/hosting decision, real cost and VRAM measurements, and the alternative-model research
- [[video-avatar-model-selection]] — the model-selection research (LongCat over MuseTalk/LatentSync, Kokoro for TTS)
- [[manifest-system]] — stores video metadata after generation
