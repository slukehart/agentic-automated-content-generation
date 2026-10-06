---
type: architecture
component: pipeline
status: current
created: 2026-03-17
updated: 2026-10-06
tags: [pipeline, orchestration, runpod]
---

## Overview

`main.go` is the single entry point that orchestrates the full end-to-end content
generation pipeline: from fetching a live news article through generating an AI
avatar video and optionally uploading to YouTube or TikTok. Verified working
fully end-to-end, with both RunPod Serverless endpoints live, on a real run
(2026-10-06): fetched a real article, generated a 187-word summary, generated
a composited avatar+background image, generated narration via the Kokoro
endpoint, and produced a 61.3s final video on the LongCat/A40 endpoint. An
earlier run (2026-09-30, 52.2s output) verified the same flow before the
Kokoro step was migrated off a local subprocess onto its own endpoint.

## How It Works

The pipeline runs sequentially in one process:

1. **Parse CLI flags** — `flag.Parse()` reads `-upload-youtube`, `-upload-tiktok`, and `-sandbox`
2. **Load environment** — `godotenv.Load()` reads `.env` for local dev; production uses system env or cloud secrets
3. **Initialize manifest** — `metadata.NewManifestManager("content_manifest.json")`
4. **Fetch news** — `news.ParseNewsArticles()` → returns `AiArticleParameters{ArticleUrl, ArticleTitle}` (the single most popular current headline; the function fetches NewsAPI's full top-headlines list but only returns the first result — batch/multi-article processing is not implemented)
5. **Generate metadata** — `news.GenerateEnrichedNewsContent(article)` → single Grok API call produces a 150-200 word summary (targeted to ~60 seconds of narration) + all platform metadata
6. **Generate avatar+background image** — `news.GenerateNewsroomBackground("")` → Grok's `grok-imagine-image-2.0` generates a single photorealistic image with the avatar and newsroom background already composited (depth-separated: subject sharp, background softer) — this single-image requirement comes from how the avatar video model works (see step 7)
7. **Generate narration** — `video.GenerateNarration(enrichedContent.Summary, audioPath)` → submits the summary text to the Kokoro-82M RunPod Serverless endpoint, writes the returned WAV
8. **Generate avatar video** — `video.GenerateAvatarVideo(backgroundResult.ImagePath, audioPath, "", finalPath)` → submits the composited image + narration WAV to the LongCat-Video-Avatar-1.5 RunPod Serverless endpoint, polls until complete, writes the resulting MP4
9. **Build ContentItem** — `news.ConvertToContentItem(...)` assembles the full manifest record
10. **Save to manifest** — `manifestManager.AddItem(contentItem)`
11. **Optional upload to YouTube** — `media.UploadVideoToYouTube(&contentItem)` if `-upload-youtube` flag is set
12. **Optional upload to TikTok** — `media.UploadVideoToTikTok(&contentItem, sandbox)` if `-upload-tiktok` flag is set
13. **Update manifest with upload status** — `manifestManager.UpdateItem(contentItem)` after each upload attempt

Steps 7 and 8 are each a RunPod Serverless HTTP job submission with polling —
step 8 in particular can take 10-70+ minutes depending on narration length and
RunPod GPU-capacity queue wait, so this is not a fast, interactive pipeline run.

## CLI Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-upload-youtube` | false | Upload generated video to YouTube after creation |
| `-upload-tiktok` | false | Upload generated video to TikTok after creation |
| `-sandbox` | false | Use TikTok sandbox environment for testing |

## Key Files

- `main.go` — pipeline orchestration, all stages wired together here
- `news/parseNewsArticles.go` — stage 4: NewsAPI fetch
- `news/metadata_generation.go` — stages 5 and 6: Grok LLM summary + image generation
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
| `NEWS_API_KEY` | Yes | NewsAPI authentication |
| `X_AI_KEY` | Yes | Grok LLM + image generation |
| `RUNPOD_API_KEY` | Yes | Authenticates both RunPod Serverless calls (narration + video) |
| `RUNPOD_ENDPOINT_ID` | Yes | LongCat avatar-video RunPod endpoint |
| `RUNPOD_KOKORO_ENDPOINT_ID` | Yes | Kokoro narration RunPod endpoint (`quzv9vacemmp6n`), see `video/kokoro-runpod/README.md` |
| `TIKTOK_CLIENT_KEY` | If using TikTok | TikTok OAuth client key |
| `TIKTOK_CLIENT_SECRET` | If using TikTok | TikTok OAuth client secret |
| `TIKTOK_CLIENT_KEY_SANDBOX` | If using sandbox | TikTok sandbox credentials |
| `TIKTOK_CLIENT_SECRET_SANDBOX` | If using sandbox | TikTok sandbox credentials |

`HEYGEN_API_KEY` no longer exists anywhere in the codebase — HeyGen was fully
removed, not just deprecated.

Content ID format: `news_YYYYMMDD_HHMMSS` (e.g., `news_20260930_202332`)
Output video path: `{contentID}_final.mp4`

## Not yet done

- Multi-article / batch processing — the pipeline currently processes exactly one article per run; running it for, say, 10 articles in a batch would need `ParseNewsArticles` changed to return a slice and the rest of the pipeline looped per article, plus some way to avoid re-processing an article already in the manifest.
- Real end-to-end upload verification — upload code exists and is used in production for YouTube/TikTok, but neither fully-documented real pipeline run (2026-09-30, 2026-10-06) passed the upload flags, so manifest status for those items is empty.

## Related

- [[news-fetching]] — Stage 4: article retrieval
- [[metadata-generation]] — Stages 5-6: summary + platform metadata + avatar/background image
- [[video-generation]] — Stages 7-8: narration + AI avatar video
- [[manifest-system]] — Stage 9-10: content manifest storage
- [[upload-system]] — Stages 11-12: platform uploads
- [[2026-09-22-video-hosting-cloud-comparison]] — the RunPod/GPU decision behind stages 7-8, including real cost/VRAM data
- `video/kokoro-runpod/README.md` / `video/longcat-runpod/README.md` — the RunPod integration detail behind stages 7 and 8 respectively
