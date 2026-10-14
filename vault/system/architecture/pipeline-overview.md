---
type: architecture
component: pipeline
status: current
created: 2026-03-17
updated: 2026-10-13
tags: [pipeline, orchestration, runpod, gdelt, cost]
---

## Overview

`main.go` is the single entry point that orchestrates the full end-to-end content
generation pipeline: from discovering a live news article through generating an AI
avatar video and optionally uploading to YouTube or TikTok. Two substantial
changes this session (2026-10-13): news discovery was completely replaced
(NewsAPI → GDELT BigQuery + Grok, see [[2026-10-13-newsapi-to-gdelt-migration]]),
and two real cost optimizations were implemented (a fixed reused anchor image,
and a shortened narration target) — see the Cost section below.

An earlier real run (2026-10-13, pre-optimization) verified the full pipeline
end-to-end with the new discovery layer: found 34 real candidates (11
finance, 23 politics), selected a genuine IMF bond-market story via the Grok
scoring stage, and produced a complete 65.4s video. Prior runs (2026-09-30,
2026-10-06) verified the flow before the discovery rebuild, using NewsAPI.

## How It Works

The pipeline runs sequentially in one process:

1. **Parse CLI flags** — `flag.Parse()` reads `-upload-youtube`, `-upload-tiktok`, and `-sandbox`
2. **Load environment** — `godotenv.Load()` reads `.env` for local dev; production uses system env or cloud secrets
3. **Initialize manifest** — `metadata.NewManifestManager("content_manifest.json")`
4. **Discover news** — `news.ParseNewsArticles()` → returns `AiArticleParameters{ArticleUrl, ArticleTitle}`. Runs two BigQuery discovery queries against GDELT (finance via economic themes + a financial-wire allowlist, politics via CAMEO action codes + named-institution matching), scores the combined candidate pool in one batched Grok call for relevance/significance, and returns the highest-scored result. See [[news-fetching]] for the full five-stage breakdown. A quiet news day producing nothing above the relevance bar is a clean, expected failure, not a bug.
5. **Generate metadata** — `news.GenerateEnrichedNewsContent(article)` → fetches the real article text itself (`fetchArticleText`), then one Grok (`grok-4.7`) call produces a 90-110 word summary (~40 seconds of narration) + all platform metadata. See [[metadata-generation]] for why this fetches content itself rather than asking the model to browse.
6. **Reuse the fixed anchor/background image** — `main.go` checks for `backgrounds/anchor_default.jpg` and reuses it directly; only generates a new one via `news.GenerateNewsroomBackground("")` if that file is missing (one-time bootstrap, e.g. a fresh clone), saving the result as the permanent asset thereafter. See Cost section.
7. **Generate narration** — `video.GenerateNarration(enrichedContent.Summary, audioPath)` → submits the summary text to the Kokoro-82M RunPod Serverless endpoint, writes the returned WAV
8. **Generate avatar video** — `video.GenerateAvatarVideo(avatarImagePath, audioPath, "", finalPath)` → submits the (reused) image + narration WAV to the LongCat-Video-Avatar-1.5 RunPod Serverless endpoint, polls until complete, writes the resulting MP4
9. **Build ContentItem** — `news.ConvertToContentItem(...)` assembles the full manifest record
10. **Save to manifest** — `manifestManager.AddItem(contentItem)`
11. **Optional upload to YouTube** — `media.UploadVideoToYouTube(&contentItem)` if `-upload-youtube` flag is set
12. **Optional upload to TikTok** — `media.UploadVideoToTikTok(&contentItem, sandbox)` if `-upload-tiktok` flag is set
13. **Update manifest with upload status** — `manifestManager.UpdateItem(contentItem)` after each upload attempt

Steps 7 and 8 are each a RunPod Serverless HTTP job submission with polling —
step 8 in particular can take 30+ minutes depending on narration length and
RunPod GPU-capacity queue wait, so this is not a fast, interactive pipeline run.

## CLI Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-upload-youtube` | false | Upload generated video to YouTube after creation |
| `-upload-tiktok` | false | Upload generated video to TikTok after creation |
| `-sandbox` | false | Use TikTok sandbox environment for testing |

## Key Files

- `main.go` — pipeline orchestration, all stages wired together here
- `news/parseNewsArticles.go` — stage 4: GDELT BigQuery discovery + Grok scoring
- `news/metadata_generation.go` — stages 5 and 6: Grok summary + image generation
- `video/video.go` — stages 7 and 8: narration + avatar video generation (see [[video-generation]])
- `media/youtubeController.go` — stage 11: YouTube upload
- `media/tiktokController.go` — stage 12: TikTok upload

## Dependencies

```
main.go
  ├── news package (ParseNewsArticles, GenerateEnrichedNewsContent, GenerateNewsroomBackground, ConvertToContentItem)
  ├── video package (GenerateNarration, GenerateAvatarVideo)
  ├── metadata package (NewManifestManager, ContentItem)
  └── media package (UploadVideoToYouTube, UploadVideoToTikTok)
```

## Configuration

| Env Var | Required | Description |
|---------|----------|--------------|
| `GCP_PROJECT_ID` | Yes | GCP project BigQuery discovery queries run under (uses Application Default Credentials via `gcloud` — no separate key) |
| `X_AI_KEY` | Yes | Grok LLM (discovery scoring + summary generation) + image generation |
| `RUNPOD_API_KEY` | Yes | Authenticates both RunPod Serverless calls (narration + video) |
| `RUNPOD_ENDPOINT_ID` | Yes | LongCat avatar-video RunPod endpoint |
| `RUNPOD_KOKORO_ENDPOINT_ID` | Yes | Kokoro narration RunPod endpoint (`quzv9vacemmp6n`), see `video/kokoro-runpod/README.md` |
| `TIKTOK_CLIENT_KEY` | If using TikTok | TikTok OAuth client key |
| `TIKTOK_CLIENT_SECRET` | If using TikTok | TikTok OAuth client secret |
| `TIKTOK_CLIENT_KEY_SANDBOX` | If using sandbox | TikTok sandbox credentials |
| `TIKTOK_CLIENT_SECRET_SANDBOX` | If using sandbox | TikTok sandbox credentials |

`NEWS_API_KEY` and `HEYGEN_API_KEY` no longer exist anywhere in the
codebase — NewsAPI was fully replaced (2026-10-13) and HeyGen was fully
removed (earlier), not just deprecated.

Content ID format: `news_YYYYMMDD_HHMMSS` (e.g., `news_20261013_175637`)
Output video path: `{contentID}_final.mp4`

## Cost (updated 2026-10-13)

Real, measured per-video cost before this session's two optimizations below: **~$1.82**.
Breakdown (all measured directly, mostly via each API's own real usage/cost
fields, not estimated):

| Stage | Cost | Basis |
|---|---|---|
| Discovery (BigQuery) | $0.00 | ~50MB/day scanned; free 1TB/month tier |
| Discovery relevance scoring (Grok) | ~$0.05 | measured via `cost_in_usd_ticks` |
| Summary/metadata generation (Grok, self-fetched article) | ~$0.05 | measured via `cost_in_usd_ticks` |
| Background image (Grok) | $0.04 | per-image rate, pre-optimization |
| Narration (Kokoro, CPU) | ~$0.0003 | negligible |
| Avatar video (LongCat, A40 GPU) | $1.68 | measured: 82.4 min at $1.22/hr for a 65.4s/21-segment video |

Two cost optimizations implemented this session:

1. **Fixed anchor image** (`backgrounds/anchor_default.jpg`, reused every
   run instead of generated) — removes the $0.04/video image-generation
   line entirely.
2. **Shortened narration target** (150-200 words → 90-110 words, ~60s → ~40s
   spoken) — the avatar-video step was found to scale almost perfectly
   linearly with segment count (~$0.08/segment, ~zero fixed overhead,
   computed from two real data points: 17 segments/66.6 min vs 21
   segments/82.4 min), so a shorter target directly and proportionally cuts
   the dominant cost line. Estimated new video cost: ~$0.88-0.90 (not yet
   re-confirmed with a real production run at the new word count — treat as
   an estimate from the measured per-segment rate until a fresh real-run
   measurement exists).

**Estimated new total per video: ~$1.10-1.15** (not yet re-measured
end-to-end). At 300 videos/month, this projects to roughly **$330-345/month**
versus the pre-optimization ~$546/month — pending a real confirming run.

GPU tier was re-confirmed as already optimal via a live RunPod catalog check
this session: the current pool (A40/A6000, `AMPERE_48`) shares its $1.22/hr
serverless rate, and no cheaper card safely fits the model's real measured
VRAM footprint (~31-33GB peak/reserved) — the one cheaper option (32GB,
$1.15/hr) doesn't have enough headroom. Cold starts were also confirmed not
to be a meaningful cost factor (~7-8s overhead per run, ~$0.003) — keeping a
worker warm to avoid that would cost far more (~$878/month in idle GPU time
at current usage volume) than the problem it would solve.

## Not yet done

- Multi-article / batch processing — the pipeline currently processes exactly one article per run.
- Real end-to-end upload verification — upload code exists and is used in production for YouTube/TikTok, but no fully-documented real pipeline run has passed the upload flags yet.
- A fresh real-run cost measurement at the new 90-110 word narration target, to confirm the estimated ~$1.10-1.15/video figure above.

## Related

- [[news-fetching]] — Stage 4: GDELT discovery + Grok scoring
- [[metadata-generation]] — Stages 5-6: summary generation (self-fetch fix) + image
- [[video-generation]] — Stages 7-8: narration + AI avatar video
- [[manifest-system]] — Stage 9-10: content manifest storage
- [[upload-system]] — Stages 11-12: platform uploads
- [[2026-10-13-newsapi-to-gdelt-migration]] — Why news discovery was rebuilt
- [[2026-09-22-video-hosting-cloud-comparison]] — The RunPod/GPU decision behind stages 7-8 (video-step cost basis; narration-length assumption now changed, see Cost section above)
- `video/kokoro-runpod/README.md` / `video/longcat-runpod/README.md` — RunPod integration detail behind stages 7 and 8
