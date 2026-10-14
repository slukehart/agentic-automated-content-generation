---
type: decision
component: video
status: accepted
created: 2026-09-22
updated: 2026-10-13
context: "Model selection for the HeyGen replacement (LatentSync/MuseTalk + Kokoro/Chatterbox) is proposed in [[video-avatar-model-selection]]; this note picks up the remaining open question — which cloud/GPU hosting option to run it on. Superseded by real build/test data: LongCat-Video-Avatar-1.5 on RunPod Serverless is built, deployed, and verified end-to-end at true production length (53s/17 segments) on an A40 48GB GPU — see the 2026-10-06 update below, which supersedes the A100 numbers earlier in this note."
tags: [video, cost, cloud, gpu, aws, gcp, runpod]
---

## Decision

**Accepted, with real numbers now in hand**: run **LongCat-Video-Avatar-1.5** on **RunPod Serverless**, on an **A40 48GB** GPU (`AMPERE_48` pool). This supersedes an earlier accepted version of this same decision that used an A100 80GB PCIe (`AMPERE_80`) — real VRAM measurement (see the 2026-10-06 update below) showed peak usage plateaus around ~33GB regardless of video length, so the A40 was tested directly and confirmed to work at true production length (53s/17 segments) at ~29% lower real cost. Both GPUs are well past the originally-hoped-for L4/24GB class, which is confirmed categorically infeasible for this model.

**Reject** running a 24/7 warm instance on any provider — it costs 25–50x more than batch-scheduling for the same video volume with no quality benefit for a scheduled news pipeline.

**Reject** every cheaper alternative surveyed (Hallo3, plain CogVideoX-5B, EchoMimicV3) — all either don't fit the job's real input/output contract or hit the same or worse VRAM/complexity wall LongCat did. See "Alternative model research" below.

## Context

[[2026-03-16-custom-model-over-heygen]] committed to replacing HeyGen; [[video-avatar-model-selection]] proposed the specific open-source models (LatentSync/MuseTalk for lip-sync, Kokoro/Chatterbox for TTS) but only estimated costs against AWS g6.xlarge, and left "which cloud" as an explicit open question. This note answers that with a cross-provider comparison (Sept 2026 pricing) across GCP, AWS, and budget GPU clouds (RunPod, Lambda Labs, Vast.ai, Paperspace).

Usage pattern assumed (same as prior draft): ~10 videos/day (~300/month), ~5 min GPU time per video → ~25 hrs/month of actual compute if batch-scheduled.

## Options Considered

Per-GPU on-demand pricing, 16–24GB class (L4/RTX4090/A4000) unless noted:

| Provider | On-demand | Spot/interruptible | Scale-to-zero | Notes |
|---|---|---|---|---|
| GCP Compute Engine (L4) | ~$0.70–0.71/hr | ~$0.07–0.28/hr | No (raw VM) | Requires manual VM lifecycle scripting |
| **GCP Cloud Run GPU (L4)** | Per-second, no flat published rate (region-dependent) | N/A | **Yes**, ~5s cold start | Official product, SLA-backed, no VM management |
| AWS g6.xlarge (L4) | $0.805/hr | ~$0.09–0.40/hr sustained | No | Baseline used in prior draft; confirmed still accurate |
| RunPod Pods (L4/RTX4090) | $0.34–0.69/hr | Community tier ≈ spot | Only via Serverless | |
| **RunPod Serverless** | ~$0.001+/sec (H100 reference; L4/4090 lower, not fully confirmed) | N/A | **Yes**, sub-200ms cold start | Scriptable REST API — good fit for Go pipeline |
| Lambda Labs | From $0.69/hr (RTX 6000, 24GB) | None advertised | No | |
| Vast.ai (RTX 4090) | $0.40/hr | As low as $0.14/hr | No native product | Peer marketplace, no SLA |
| Paperspace (A4000, 16GB) | $0.76/hr | None | No | |

## Rationale

**Batch-scheduled (~300 videos/mo, ~25 hrs/mo of compute) — est. monthly cost:**

| Provider | Est. cost/mo |
|---|---|
| RunPod Serverless | **~$5–10** |
| Vast.ai interruptible | ~$5 (cheapest, no SLA) |
| RunPod Pods on-demand | ~$8.50 |
| GCP Cloud Run GPU (L4) | ~$10–18 (est.) |
| GCP Compute Engine L4 on-demand | ~$18 |
| AWS g6.xlarge on-demand | ~$20 |
| Lambda Labs | ~$17 |
| Paperspace A4000 | ~$19 |

**24/7 warm instance — est. monthly cost:** ranges from ~$50–200 (GCP L4 spot, wide variance + preemption risk) up to ~$255–587 for reliable on-demand options (RunPod, AWS, Lambda, Paperspace) — all 25–50x the batch-scheduled cost for identical output volume.

Since this pipeline generates videos on a scheduled cadence rather than needing real-time responses, the batch-scheduled scenario is the correct fit and cheapest by a wide margin regardless of provider chosen.

**Provider pick within batch-scheduled:** RunPod Serverless wins on cost and operational simplicity (true scale-to-zero, per-second billing, no VM lifecycle code needed in the Go pipeline — just an HTTP job submission). GCP Cloud Run GPU (L4) is the right choice only if staying within GCP's ecosystem/support/SLA matters more than the marginal cost difference. Vast.ai is cheaper still but is a peer marketplace with no SLA — acceptable as a fallback for retryable batch jobs, risky as a primary.

**Impact if LongCat-Video-Avatar-1.5 is used instead of MuseTalk/LatentSync** (per [[video-avatar-model-selection]]'s note on this alternate): at FP8 quantization (~12GB) there's no change — same L4-class pricing tier above. At full precision (24GB+), L4 becomes borderline and an A10 (24GB, ~$0.75–1/hr) or A100 (40GB, ~$1.19–2.79/hr) is likely needed instead. Batch-scenario impact stays small in absolute terms (~$30–70/mo), but this would make batch-scheduling non-negotiable rather than merely cheaper, since 24/7 A100 hosting would run ~$870–2,000/mo.

**Update (2026-09-22, from building the actual RunPod handler):** single-GPU sizing for LongCat-Video-Avatar-1.5 is less settled than the paragraph above assumed. The official demo commands all use `--context_parallel_size=2` (2 GPUs); single-GPU (`context_parallel_size=1`) is supported by the CLI but not the officially-tested path. One independent report needed a **40GB A800** even with `--use_int8` + 8-step distill enabled — contradicting the HF model card's claim that a 12GB FP8 build is workable. This is unresolved without an actual test run: start on an **A10 (24GB)**, be ready to step up to an **A100 (40GB)** if it OOMs. See `video/longcat-runpod/README.md` for the handler scaffold this was learned while building.

**Update (2026-09-25, resolved via real deployment — supersedes the paragraph above):** the 24GB question is now closed. **A 24GB card (L4) categorically cannot run this model**, even after adopting a third-party unmerged sequential-CPU-offload script (community PR #115 on `meituan-longcat/LongCat-Video`, vetted for safety before use) that loads the text encoder, audio encoder, and DiT+VAE one at a time instead of all at once. The combined footprint (13.6B INT8 DiT + 11B UMT5-XXL text encoder + Whisper-large-v3 audio encoder + VAE) still OOMs on 24GB even with nothing else resident, and `torchao`'s optimized INT8 kernels — the other lever tried — OOM during their own int8→bf16→requantize conversion step (a transient ~2x memory spike) before ever reaching inference. **A100 80GB PCIe is the real minimum.** The network volume had to move data centers to find one with both A100 capacity and standard-storage-volume support (`EU-RO-1`).

**Real, measured costs (2026-09-25, replacing all earlier estimates in this note):**

| Measurement | Value |
|---|---|
| Single segment (~3.7s of video), cold start | 334s (5m34s) execution time |
| Single segment, warm (weights already loaded on volume) | ~334s (no meaningful cold/warm difference — model load dominates either way) |
| 3 segments (~10s of video) | 596–653s execution time (two measured runs) |
| Fixed overhead (model load, extrapolated) | ~193s |
| Marginal cost per additional segment | ~141–150s |
| RunPod A100 PCIe serverless rate | $2.72/hr |

Extrapolating to a **~60s video (≈16 segments)**: ~193s + 16×145s ≈ 2,513s ≈ **~42 minutes of compute ≈ ~$1.90/video**. At 300 videos/month: **≈ $570/month** (revised slightly up from the earlier ~$555/month estimate using the two real 3-segment data points instead of one). This is **~8x higher** than this note's original ~$68–73/month estimate (which assumed a flat 5min/video figure never validated against the actual model). Idle cost when not generating: ~$0.10–0.16/day network-volume storage (~$4.90/month), confirmed via RunPod billing history — no GPU charges accrue while scaled to zero.

Queueing for A100 capacity in `EU-RO-1` has twice added 12–26 minutes of `delayTime` on top of the execution time above — this doesn't affect the per-video compute cost (RunPod doesn't bill for queue wait), but does affect wall-clock turnaround for a batch run; worth knowing if the pipeline has a same-day publishing deadline.

**Update (2026-10-06, A100 → A40 switch, supersedes the cost numbers above):** added real VRAM instrumentation (`log_mem()` checkpoints in `run_demo_avatar_single_lowmem.py`, returned as `mem_log` in the job response) to answer, empirically, whether a cheaper 48GB-class GPU (A40/A6000/L40, all untested until now — the project had jumped straight from 24GB-fails to 80GB-works without trying the gap in between) could run this model. Findings from a real 17-segment (53s, true production length) run:

- Peak VRAM usage is **17.4GB steady state (weights only) → 24.6GB after segment 1 → plateaus at ~31.4GB allocated / ~33.1GB reserved from segment 3 onward, flat through segment 17.** It does **not** scale with video length — confirmed directly rather than assumed, resolving a real concern raised mid-investigation (that KV-cache accumulation might make even the A100 unsafe for a full-length video). Reading the actual model source confirmed why: the key-value cache is rebuilt fresh for each segment's small fixed conditioning window, not accumulated across the whole video.
- This result directly explains the earlier A100-adoption finding above: 24GB (L4) fails because segment 1 alone already needs ~25.8GB reserved, before multi-segment behavior is even a factor.
- 48GB has ~15GB of real headroom at true production length — not a razor's-edge fit.

Given that, the A40 (`AMPERE_48` pool, $1.22/hr serverless, vs. the A100's $2.72/hr) was tested directly. Its only data center (`CA-MTL-1`) doesn't support `STANDARD` network volumes (only `HIGH_PERFORMANCE`), so a new `HIGH_PERFORMANCE` volume was created there rather than bloating the Docker image with baked-in weights — chosen because this project iterates on handler/script code far more often (5 image rebuilds in one week) than it changes GPU tier (twice, ever), so the image-bloat tradeoff would cost more in aggregate than the storage-tier premium (~$0.07/GB-mo standard vs. an unpublished but modest high-performance premium).

**Real measured result on A40, same 53s/17-segment production-length job:**

| | A100 80GB (previous) | A40 48GB (current) |
|---|---|---|
| Rate | $2.72/hr | $1.22/hr |
| Compute time (53s video) | ~41-45 min (extrapolated from 3-segment data) | **66.6 min (measured directly)** |
| Cost/video | ~$1.85-1.90 | **~$1.35** |
| Cost at 300 videos/month | ~$570/month | **~$406/month** |
| Queue wait (delayTime) | 12-26 minutes | **~8 seconds** |

A40 is slower per segment (~227s/segment vs. A100's ~141-145s) but has a lower fixed overhead (~143s vs. ~193s — though FlashBoot was enabled for the A40 test and not the A100 tests, so some of that gap may be FlashBoot rather than the GPU itself) and a dramatically lower hourly rate, netting a **real, measured ~29% cost reduction** plus far better capacity availability in practice. This is now the accepted configuration — see `video/longcat-runpod/README.md` for the full deployment details (volume ID, endpoint ID, deploy steps).

## Alternative model research (2026-09-23, closed — no cheaper option found)

Given the real cost above was ~8x the original estimate, researched whether a lighter open-source model or a hosted API could beat it. All were ruled out:

| Candidate | Verdict | Why |
|---|---|---|
| MuseTalk / LatentSync | **Disqualified — wrong contract** | Only do lip-sync on an *existing* driving video/image sequence; cannot generate full head/body motion from a single still image the way `cond_image + cond_audio → video` requires. This invalidates [[video-avatar-model-selection]]'s framing of them as viable LongCat alternatives — see that note's own pending update. |
| Hallo3 (Fudan, CVPR 2025, CogVideoX-5B based) | **Ruled out** | Real GitHub issues show OOM on an A100 (#43) and even on 48GB (#28) — worse than LongCat, not better. One working 24GB report (RTX 4090, #24) took ~30 min/clip with no clip-length given. No distilled fast-inference mode. License inherits CogVideoX's custom commercial-registration terms (free but more friction than LongCat's plain MIT). |
| Plain CogVideoX-5B | **Ruled out** | Not audio-driven at all — no lip-sync/talking capability, just a general text/image-to-video backbone. Already needs ~27.4GB unoptimized before any audio-conditioning layers are added, which is exactly what made Hallo3 (built on top of it) OOM. |
| EchoMimicV3 (antgroup, AAAI 2026) | **Ruled out** | Marketed as "1.3B params, 12–16GB" but depends on Alibaba's Wan2.1 base repo, which bundles the same class of oversized (11.4GB) UMT5-XXL text encoder that made LongCat hard — `sequential_cpu_offload` is its inference script's *default*, not optional, which is itself a tell. Real issues show OOM on V100 16GB, 2×RTX3090 24GB, and even RTX5090 32GB (unresolved as of Dec 2025). One working 24GB data point: 5s of video took 7 minutes (~84 min extrapolated for 60s, ~$0.97/video — cheaper only because the GPU tier is 4x cheaper, not because it's actually faster). Its fast-inference variant (Flash-Pro) has open crash bugs (`NameError`, `transformers` version incompatibility) as of Feb 2026. |
| Hosted APIs (Akool, Argil, Hedra) | **Not clearly cheaper** | At 300 videos/month × 60s: Akool ~$450–500/mo, Argil ~$450+/mo, Hedra ~$1,080/mo — same range as or worse than the ~$570/month self-hosted A100 figure above. |

**Conclusion:** self-hosted LongCat-Video-Avatar-1.5 on RunPod Serverless remains the best option found — now on an A40 (see the 2026-10-06 update below), at a real measured ~$406/month for 300 videos/month. Its cost is materially higher than this note originally estimated, but no genuinely cheaper alternative model — open-source or hosted — was found on close inspection. The real cost reduction that did materialize came from testing an untested GPU tier (A40) with real instrumentation, not from a different model. Don't re-open the alternative-model search without a new, specific reason (e.g. a not-yet-released model, or a confirmed fix to one of the ruled-out candidates' blocking issues).

## Architecture — RunPod integration and LongCat input requirements

Sketched specifically for the **LongCat-Video-Avatar-1.5** alternate, since it's the model where this was worked out in detail; the same RunPod Serverless shape applies to LatentSync/MuseTalk with different container contents.

```
Go pipeline (main.go)
  ├─ news fetch → Grok metadata/summary text
  ├─ Grok → newsroom background image (as today)
  ├─ NEW: compositing step — merge the avatar's static reference photo
  │        onto the Grok background into a single still image
  ├─ Kokoro/Chatterbox TTS, own lightweight serverless instance
  │        (CPU-viable for Kokoro; small GPU for Chatterbox) → narration WAV
  │
  └─ HTTP POST to RunPod endpoint (/run or /runsync)
        body: { input: { cond_image: <composited still, b64>,
                          cond_audio: <WAV, b64>,
                          prompt: <scene-descriptive text> } }
              │
              ▼
        RunPod queue → assigns GPU worker (A40 48GB — see 2026-10-06
                       update below; L4/24GB confirmed infeasible)
              │
              ▼
        Docker container:
          - handler.py (RunPod SDK entrypoint)
          - LongCat-Video-Avatar-1.5 weights mounted from a RunPod Network
            Volume (NOT baked into the image — the avatar checkpoint +
            base LongCat-Video text-encoder/VAE repo together are ~45GB
            filtered down via allow_patterns from ~75GB+ of upstream
            redundant formats; downloaded once on first cold start via a
            marker-file-gated check, reused across invocations; HIGH_PERFORMANCE
            tier at CA-MTL-1, the only data center with A40 capacity)
          - sequential-CPU-offload inference script (vendored, community
            PR #115 — loads text encoder → audio encoder → DiT+VAE one at
            a time, not all at once; still needed even on the A100, since
            it's what makes the combined footprint fit at all)
          - runs ATI2V inference (8-step distilled), writes MP4
          - returns MP4 as base64 in the job response (small enough at
            current clip lengths; would move to S3/network-volume output
            for much longer clips)
              │
              ▼
        Go pipeline downloads MP4, continues to manifest/upload stage
```

**Key finding — LongCat has no separate background-compositing input.** Its avatar-mode job schema is only three fields:

```json
{
    "prompt": "A western man stands on stage under dramatic lighting...",
    "cond_image": "assets/avatar/single/man.png",
    "cond_audio": { "person1": "assets/avatar/single/man.mp3" }
}
```
([source](https://github.com/meituan-longcat/LongCat-Video/blob/main/README.md), example JSON at `assets/avatar/single_example_1.json`)

There is no `background` or `scene` parameter — the model animates whatever is in `cond_image`, background included, based on the example (a full staged scene, not a plain headshot). This means the newsroom background **must be baked into the avatar reference image before it reaches LongCat**, not composited afterward.

**Resolved (2026-10-06):** this compositing requirement is fully implemented. `news.GenerateNewsroomBackground` generates the avatar and newsroom background as a single photorealistic image directly (depth-separated: subject in sharp focus, background softer/further back) via Grok's `grok-imagine-image-2.0` — there is no separate late-stage compositing step, because the single-image requirement is satisfied at image-generation time instead. `video.GenerateAvatarVideo`/`GenerateAvatarVideoWithOptions` (in `video/video.go`) then submit that image directly as `cond_image` alongside the narration WAV as `cond_audio` to the RunPod endpoint. The old `GenerateNewsVideoWithBackgroundImage` function referenced in earlier drafts of this note no longer exists — it was HeyGen-era code, since replaced entirely.

**Update (2026-09-22):** the background-baked-into-`cond_image` requirement above was validated directly rather than just inferred from the example — `news.GenerateNewsroomBackground` (originally hardcoded to the now-deprecated `grok-2-image` model) was fixed to use `grok-imagine-image-2.0` with `aspect_ratio: "9:16"`, and its default prompt was rewritten to generate the avatar (blonde/blue-eyed broadcaster) and the newsroom background as one photorealistic image with genuine depth separation (shallow depth of field, subject in sharp focus, background visibly further back and softer) — exactly the single `cond_image` shape LongCat expects. Test harness: `go run ./cmd/testavatarprompt/` (see `cmd/testavatarprompt/main.go`).

**Update (2026-10-06):** fully built out and deployed since the above. `video/video.go` implements `GenerateNarration` (calls the Kokoro RunPod endpoint — see `video/kokoro-runpod/README.md`) and `GenerateAvatarVideo`/`GenerateAvatarVideoWithOptions` (submits to the LongCat endpoint, polls for completion, decodes the result). `main.go` wires these into the real pipeline end-to-end, verified working with a real full run the same day (61.3s final video, no manual steps). `cmd/testavatarvideo` is a dedicated drift/cost-measurement harness (trims a real narration file to a target length, renders via the real `video` package functions, prints the `mem_log` VRAM checkpoints) — this is what every real measurement in this note came from.

## Update (2026-10-13, narration length changed — affects the cost basis above, not the GPU-tier conclusion)

The $1.35/video and ~$406/month figures above were measured against
53-65s/17-21-segment test videos. The target narration length was cut this
session to 90-110 words (~40s, ~11 segments) for cost reasons — see
[[2026-10-13-newsapi-to-gdelt-migration]] and [[pipeline-overview]] for the
full reasoning (GPU cost was found to scale almost linearly with segment
count, ~$0.08/segment, ~zero fixed overhead). **This does not change anything
about the GPU-tier decision in this note** — A40 over A100, the real VRAM
plateau findings, the FlashBoot/network-volume setup are all still accurate
and unaffected by narration length. It only means the $1.35/~$406 figures no
longer represent the cost of a typical production video going forward;
treat them as historical measurements at the old (longer) target, not a
current estimate. See [[pipeline-overview]] for the updated (currently
estimated, not yet re-measured end-to-end) cost figures at the new target
length.

## Consequences

- **Done:** the Python-microservice idea in the original draft was superseded by a simpler shape — no persistent service at all, just two RunPod Serverless HTTP endpoints called directly from the Go pipeline (`video/video.go`). `vault/integrations/infrastructure/aws-gpu.md` (the stale AWS-assumption note this bullet originally flagged for an update) has been deleted; the real RunPod integration detail lives in `video/longcat-runpod/README.md` and `video/kokoro-runpod/README.md`.
- Go pipeline integration became an HTTP job submission to a serverless endpoint rather than managing GPU VM start/stop lifecycle — simpler than the batch-VM approach originally sketched.
- **Done:** the compositing step this bullet flagged as missing is built — `news.GenerateNewsroomBackground` generates the avatar and newsroom background as a single image directly via Grok, rather than compositing them as a separate later step. See [[video-generation]].
- **Resolved (was unresolved as of 2026-09-22):** exact GPU tier and real per-video cost are now known from actual deployment and real memory instrumentation — see the 2026-10-06 update above. A40 48GB at $1.22/hr serverless, ~$406/month at 300 videos/month (previously A100 80GB at $2.72/hr, ~$570/month) — not the L4-class ~$68–73/month originally estimated.
- Vast.ai's no-SLA marketplace model means any job run there needs retry logic in the pipeline — acceptable for a nightly batch, not for anything latency-sensitive. (Moot for the accepted path, which uses RunPod, but still relevant if RunPod capacity/pricing changes enough to revisit providers.)
- **Resolved (was unresolved as of 2026-09-22):** MuseTalk/LatentSync do *not* have the same single-image constraint as LongCat — they require an existing driving video/image sequence and cannot generate full avatar motion from a still image at all. They are disqualified as LongCat alternatives, not just untested. See "Alternative model research" above; [[video-avatar-model-selection]] has been updated to reflect this.
- **A real bug was found and fixed during testing, not just estimated risk:** the vendored PR #115 inference script's multi-segment audio mux had a bug — its own `save_video_ffmpeg()` helper deletes the video-only intermediate it creates, so the concat step silently fell back to audio-bearing segment files that each cropped audio from t=0 of the source, causing repeated/looped audio in the final multi-segment video. Fixed in `video/longcat-runpod/run_demo_avatar_single_lowmem.py` (adds `-an` to the concat step, explicit `-map` on the final mux) and verified via envelope-correlation analysis (0.9999 match against source, no loop) on a real RunPod job. Anyone else adopting this PR script should apply the same fix.

## Related

- [[video-avatar-model-selection]] — model selection this note continues (lip-sync + TTS choice, license comparison); its MuseTalk/LatentSync recommendation is now known-invalid per this note's "Alternative model research" section
- `video/kokoro-runpod/README.md` — the narration half of the pipeline (Kokoro-82M, RunPod Serverless CPU): handler, Dockerfile, deploy steps — deployed (`quzv9vacemmp6n`)
- [[2026-03-16-custom-model-over-heygen]] — original decision to move off HeyGen; its "AWS GPU" plan was never built and is fully superseded by this note's RunPod path
- `vault/integrations/infrastructure/aws-gpu.md` — deleted (2026-10-06); described the never-built AWS plan. RunPod integration detail lives in `video/longcat-runpod/README.md` and `video/kokoro-runpod/README.md` instead of a dedicated vault note.
- [[video-generation]] and [[pipeline-overview]] — both rewritten (2026-10-06) to describe the actual RunPod-based implementation; no longer reference HeyGen or removed functions.
- `video/longcat-runpod/` — the actual handler, Dockerfile, and vendored inference script this note documents (README has deployment steps, real VRAM measurements, and the audio-mux fix referenced above)
