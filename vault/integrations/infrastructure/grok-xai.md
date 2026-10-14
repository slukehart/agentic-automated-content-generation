---
type: integration
service: grok-xai
category: infrastructure
status: implemented
auth_method: api-key
created: 2026-03-17
updated: 2026-10-13
tags: [grok, xai, llm, images]
---

## Overview

Three X.AI API calls are used in the pipeline, across two different endpoint
shapes:

1. **grok-4.7 via the Responses API** (`/v1/responses`, no tools) — generate
   the news summary and all platform metadata in one call, from real article
   text fetched by this codebase (not by the model). Changed this session
   from `grok-3` via chat completions — see [[metadata-generation]].
2. **grok-3 via chat completions** — new this session: score GDELT discovery
   candidates for relevance/significance (one batched call per pipeline run,
   not per candidate). See [[news-fetching]].
3. **grok-imagine-image-2.0 image generation** — generate a photorealistic
   newsroom/anchor background image. Only called once now (on first run, or
   if the fixed asset is deleted) instead of every run — see
   [[pipeline-overview]]'s cost section.

## Authentication

- **Auth**: Bearer token via `Authorization: Bearer {X_AI_KEY}` header
- **Key env var**: `X_AI_KEY` (loaded from `.env` via `godotenv`)
- **Go clients**: `github.com/SimonMorphy/grok-go` for the chat-completions
  call (discovery scoring); raw `net/http` for both the Responses API call
  and the image call (the `grok-go` library only wraps `/v1/chat/completions`,
  not `/v1/responses`)

## API 1: grok-4.7 Responses API (summary + platform metadata)

**Purpose**: Generate news summary + full platform metadata in one call, from
real fetched article content.

**Endpoint**: `POST https://api.x.ai/v1/responses`

**Request body** (raw HTTP, not via `grok-go`):
```json
{
  "model": "grok-4.7",
  "input": [
    {"role": "system", "content": "..."},
    {"role": "user", "content": "..."}
  ]
}
```
No `tools` field — this is a plain, non-agentic completion. An earlier
version of this call used x.ai's `web_search` tool to let the model fetch
the article itself; that was measured at ~30x the cost (~$0.54/call vs
~$0.05/call) for no quality benefit over fetching the article ourselves, so
it was reverted. See [[2026-10-13-newsapi-to-gdelt-migration]] for the real
cost comparison.

**Response shape differs from chat completions** — text lives at
`output[].content[].text` for items where `output[].type == "message"`, not
`choices[0].message.content`. See `xaiResponsesResponse.outputText()` in
`news/metadata_generation.go`.

**Usage**: `GenerateEnrichedNewsContent()` — fetches the real article text
itself first (`fetchArticleText()`), then sends system prompt (from
`metadata.MetadataGenerationPrompt()`) and user prompt (from
`metadata.UserPromptForArticle(title, url, articleText)` — note the new third
parameter) to this endpoint; returns `EnrichedNewsContent` with `Summary` and
`LLMMetadataResponse`.

`GenerateBatchNewsReportSummaries()` (the old deprecated batch/summary-only
function, previously noted here) **has been deleted** — it was unused dead
code.

**Response handling**: unchanged — strips ` ```json ` / ` ``` ` before
unmarshaling into `metadata.LLMMetadataResponse`.

Source: `news/metadata_generation.go`.

## API 2: grok-3 Chat Completions (discovery relevance scoring — new)

**Purpose**: Score every GDELT discovery candidate (typically ~30/day) for
genuine relevance and real-world significance, and flag cross-domain
duplicates, in one batched call.

**Client setup**: same `grok-go` pattern as before —
```go
client, err := grok.NewClientWithOptions(apiKey, grok.WithTimeout(2*time.Minute))
```

**Request parameters**:
- `Model`: `"grok-3"` (kept here specifically — this call has no agentic
  tool use and no article-text payload, so grok-3's higher per-token rate
  doesn't matter much at this small input size; grok-4.7 was reserved for the
  summary call above where the cheaper rate matters more against a much
  larger article-text input)
- `Temperature`: `0.2` (lower than the summary call — this is a scoring task,
  not generative writing)
- `MaxTokens`: `6000`

**Usage**: `scoreCandidates()` in `news/parseNewsArticles.go`. Measured cost:
~$0.05/run via the API's own `cost_in_usd_ticks` field.

Source: `news/parseNewsArticles.go`.

## API 3: grok-imagine-image-2.0 Image Generation

**Purpose**: Generate a newsroom/anchor background image.

**Endpoint**: `POST https://api.x.ai/v1/images/generations`

**Request body**:
```json
{
  "model": "grok-imagine-image-2.0",
  "prompt": "...",
  "n": 1,
  "response_format": "b64_json",
  "aspect_ratio": "9:16"
}
```
(Corrected model name — the previous version of this note said
`grok-2-image`; the code has always actually sent `grok-imagine-image-2.0`.
This was a pre-existing documentation error, unrelated to this session's
other changes, fixed while this file was already being rewritten.)

**Response**: `data[0].b64_json` — base64-encoded JPEG image (Grok returns
JPEG regardless of format requested).

**Client**: Raw `net/http` with 5-minute timeout.

**Output**: Image decoded from base64 and saved to
`backgrounds/newsroom_{timestamp}.jpg`.

**Called far less often now**: `main.go` reuses a fixed
`backgrounds/anchor_default.jpg` across every video instead of calling this
endpoint on every run — see [[pipeline-overview]]'s cost section. This
endpoint is now only hit if that fixed asset is ever missing.

Source: `news/metadata_generation.go` — `GenerateNewsroomBackground()`.

## Notes

- All three calls share the same `X_AI_KEY`.
- Two different endpoint families are now in play: `/v1/chat/completions`
  (via `grok-go`, used for discovery scoring) and `/v1/responses` (raw HTTP,
  used for summary generation) — don't assume one client/response-parsing
  pattern covers both.
- The summary-generation call is the most latency/cost-sensitive step now
  that it includes real article text (up to 12,000 chars) in its input.
- If the LLM wraps its JSON in markdown code blocks, the stripping logic in
  `GenerateEnrichedNewsContent()` handles it.
- x.ai's older `search_parameters` live-search feature on chat completions
  has been removed by x.ai (confirmed returns `410`) — don't reach for it if
  agentic search is ever reconsidered; the current path is `/v1/responses`
  with a `web_search` tool, which this pipeline deliberately does not use
  (see API 1 above for why).

## Related

- [[metadata-generation]] — How the pipeline uses grok-4.7 for summary generation
- [[news-fetching]] — How the pipeline uses grok-3 for discovery scoring
- [[2026-10-13-newsapi-to-gdelt-migration]] — The real cost comparison behind the self-fetch vs. agentic-search decision
- [[summary-tuning]] — Quality tuning for Grok summary output
