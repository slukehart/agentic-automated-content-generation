---
type: decision
component: video
status: accepted
created: 2026-09-16
updated: 2026-10-06
context: "HeyGen removed for cost; AWS custom-model plan never implemented. Avatar-model half (LatentSync/MuseTalk) superseded by LongCat-Video-Avatar-1.5 — see 2026-09-22-video-hosting-cloud-comparison. TTS half (Kokoro-82M) built and accepted as-is."
tags: [video, cost, open-source, huggingface, tts, avatar]
---

## Decision

**Superseded (2026-09-25) — MuseTalk/LatentSync are disqualified, not just untested.** Both only perform lip-sync on an *existing* driving video/image sequence; neither can generate full avatar head/body motion from a single still image the way this pipeline's `cond_image + cond_audio → video` need actually works. This was confirmed by reading their real input/output contracts, not just inferred. **LongCat-Video-Avatar-1.5** (already listed as an alternate below) is the accepted choice instead — see [[2026-09-22-video-hosting-cloud-comparison]] for the full build, real cost data (~$406/month at 300 videos/month on a RunPod A40, after a further GPU-tier optimization from an initial A100 deployment), and a survey of other candidates (Hallo3, EchoMimicV3, plain CogVideoX-5B) that were also ruled out.

**TTS half (2026-10-06) — Kokoro-82M chosen, built, and deployed.** The TTS half of this note's original proposal is fully implemented: `video.GenerateNarration` (in `video/video.go`) submits text to a dedicated Kokoro-82M RunPod Serverless **CPU** endpoint (`quzv9vacemmp6n`, see `video/kokoro-runpod/README.md`) and writes the returned WAV. Verified working in a real full pipeline run the same day. Chatterbox (the voice-cloning alternate noted below) was not pursued — Kokoro's fixed voice bank was accepted as sufficient for a news-anchor voice where branding/cloning isn't a requirement.

**Original proposal (2026-09-16, avatar-model half now superseded above):** self-host **LatentSync** (or **MuseTalk** as a faster fallback) for lip-synced avatar video, paired with **Kokoro-82M** for TTS, run as a Python microservice on a batch-scheduled AWS GPU instance (e.g. g6.xlarge), rather than building a from-scratch custom model or paying for a hosted avatar API.

Two alternates worth knowing about: **Chatterbox (MIT, Resemble AI)** instead of Kokoro if a branded/cloned anchor voice matters (Kokoro has a fixed voice bank, no cloning), and **LongCat-Video-Avatar-1.5 (MIT, Meituan)** instead of MuseTalk/LatentSync if a higher quality ceiling is worth a bigger GPU instance (24GB+ full precision vs. ~16GB class).

**License note:** MuseTalk and LatentSync's Hugging Face model cards list `creativeml-openrail-m` / `openrail++` respectively — not the plain MIT/Apache-2.0 their GitHub READMEs claim. Both still pass for this use case (OpenRAIL permits commercial use), but carry a use-based restriction annex that should get a one-time read before finalizing, and the actual LICENSE file should be pulled at implementation time rather than trusting either the README or the HF tag alone.

## Context

- HeyGen was removed for cost reasons ([[2026-03-16-custom-model-over-heygen]]), with AWS-GPU custom-model training as the planned replacement.
- That plan was never implemented: at the time this research started, the `video/` package had been deleted but `main.go` still imported it and gated on `HEYGEN_API_KEY`, so the project failed `go build`. **Resolved as of 2026-10-06** — `video/` now exists with the RunPod-based implementation described below, and the project builds and runs end-to-end, verified against real production-length output.
- Rather than commit to training a custom model from scratch, this research asked whether an existing open-source model (self-hosted) or a cheaper hosted API could fill the gap.

## Options Considered

1. **Self-hosted open-source stack** (lip-sync model + TTS model on our own GPU) — near-zero marginal cost per video, but real engineering lift (Python inference service, CUDA/model packaging, GPU lifecycle management) and a licensing minefield — several popular options are disqualified for commercial use.
2. **Cheaper hosted API** (D-ID, Synthesia, Akool, Hedra, Argil, etc.) — no infra to build, but still per-minute pricing; cheapest found (Akool, ~$1.50/min) is still comparable to what made HeyGen too expensive at volume.
3. **Build a custom model from scratch on AWS GPU** (the original 2026-03-16 decision) — highest upfront cost/time, no evidence it's needed given viable open-source options exist.

## Rationale

License was the deciding filter, checked per-model (code license and pretrained-weight license are often different and diverge from what a README implies):

| Candidate | Type | License status | Notes |
|---|---|---|---|
| **LatentSync** (ByteDance) | lip-sync | ✅ PASS — HF card says `openrail++` (GitHub README says Apache-2.0; these disagree — pull the actual LICENSE file at implementation time) | Diffusion-based, higher fidelity, actively maintained through 2025. OpenRAIL permits commercial use but carries a use-based restriction annex (no illegal/harmful use etc.) — compatible with this use case, worth keeping the annex on file |
| **MuseTalk** (Tencent) | lip-sync | ✅ PASS — HF card says `creativeml-openrail-m` (GitHub README says plain MIT — same discrepancy as above) | Faster/cheaper than LatentSync, near-real-time on V100-class GPU |
| EchoMimicV3 (Ant Group) | lip-sync | ✅ Apache-2.0 — **confirmed matching** on HF card | Newest/least proven, tested on 16–80GB VRAM (V100/RTX4090D/A100) |
| **LongCat-Video-Avatar-1.5** (Meituan) | lip-sync/avatar, new candidate found via HF | ✅ MIT (weights + code), confirmed on HF | Audio-Text-Image-to-Video, matches "still image + audio → video" directly. Heavier footprint: 24GB+ full precision, ~12GB with FP8 quantization (quality trade-off). ~5,200 GitHub stars, Meituan-backed, active. Higher quality ceiling than MuseTalk/LatentSync if a bigger instance is acceptable — shifts cost-crossover math modestly upward but doesn't change the Scenario A/B structure below |
| SadTalker | lip-sync | ⚠️ Excluded | Wav2Lip/GFPGAN dependency chain has non-commercial-leaning weights; also dated quality |
| LivePortrait | lip-sync | ❌ Excluded | HF card confirms default pipeline needs non-commercial InsightFace weights; also not audio-driven (wrong task) |
| Wav2Lip (original) | lip-sync | ❌ Excluded | Weights restricted to research/personal use; commercial path is really "pay sync.so" |
| Hallo2 | lip-sync | ❌ Excluded | S-Lab License, non-commercial |
| **Kokoro-82M** | TTS | ✅ Apache-2.0 — confirmed on HF card ("we welcome deployment in real use cases") | #1 single-speaker quality on HF TTS Arena at time of research; no voice cloning (fixed voice bank) |
| **Chatterbox** (Resemble AI), new candidate found via HF | TTS | ✅ MIT | Zero-shot voice cloning, multilingual, actively updated (Sept 2026 release). Best pick if a branded/cloned anchor voice matters — Kokoro has no cloning |
| Higgs Audio v2 (BosonAI), new candidate found via HF | TTS | ✅ v2 only — Apache-2.0 | 5.8B params, needs a real GPU (not CPU-viable like Kokoro). **License trap: v3 is Research/Non-Commercial** — easy to grab by mistake. Llama-3.2-derived, inherits Meta's attribution notice requirement |
| XTTS v2 (Coqui) | TTS | ❌ Excluded | HF card's `LICENSE.txt` is literally the CPML (non-commercial), directly confirming the restriction; Coqui Inc. shut down Jan 2024, no path to a commercial license |
| F5-TTS | TTS | ❌ Excluded | Public checkpoint trained on Emilia dataset, CC-BY-NC-4.0 |
| StyleTTS2 | TTS | ✅ (LibriTTS checkpoint only) MIT | Must use the correct checkpoint — the AIHUB-trained one is CC-BY-NC |

**Cost crossover** (vs. Akool, the cheapest hosted API found at ~$1.50–1.75/video):
- GPU compute per 60s video ≈ 5 min blended estimate → ~$0.03–0.07/video marginal cost (spot/on-demand g6.xlarge).
- **Batch-scheduled instance** (spin up, render the day's queue, spin down): self-hosting wins almost immediately — at 10 videos/day (~300/mo), self-host ≈ $21/mo vs. Akool ≈ $495/mo.
- **Warm 24/7 instance**: fixed cost ~$288/mo (spot) to ~$579/mo (on-demand); breaks even against Akool at ~175–350 videos/month.
- Which scenario applies depends on whether posting needs to be near-real-time or can tolerate a batch/scheduled cadence — **open question, needs a product decision** before picking instance strategy.

## Consequences

- **Done (2026-10-06):** the Go pipeline (`main.go`, `video/video.go`) calls `video.GenerateNarration` and `video.GenerateAvatarVideo`/`GenerateAvatarVideoWithOptions`, both RunPod Serverless HTTP calls. The old HeyGen-shaped call site (`video.GenerateNewsVideoFromText`/`...WithBackgroundImage`, `HEYGEN_API_KEY` check) no longer exists in the codebase — this consequence is resolved, not pending.
- **Done (2026-10-06):** `aws-gpu.md` and the old `video-generation.md` both described the abandoned AWS plan and functions that no longer exist. `aws-gpu.md` has been deleted (real RunPod detail lives in `video/longcat-runpod/README.md` and `video/kokoro-runpod/README.md` instead); [[video-generation]] has been rewritten to describe the actual implementation.
- Quality vs. HeyGen is still untested — an A/B comparison against a HeyGen-generated baseline was never done; worth doing before fully trusting output quality at scale.
- Kokoro's fixed voice bank means no branded/cloned anchor voice, unlike HeyGen or the license-disqualified XTTS/F5-TTS cloning options — accepted as a known trade-off, not revisited.
- Actual engineering lift so far has exceeded the original ~2-4 week estimate, mostly from LongCat-specific VRAM/offload engineering (see [[2026-09-22-video-hosting-cloud-comparison]]) rather than the TTS half, which was comparatively straightforward.

## Related

- [[2026-03-16-custom-model-over-heygen]] — prior decision this supersedes/refines
- [[2026-09-22-video-hosting-cloud-comparison]] — accepted decision that supersedes this note's avatar-model half (LongCat-Video-Avatar-1.5 over MuseTalk/LatentSync), with real cost data and alternative-model research
- `video/kokoro-runpod/README.md` — the TTS half this note originally proposed, now built and deployed
- [[video-generation]] — rewritten (2026-10-06) to describe the actual RunPod-based implementation
