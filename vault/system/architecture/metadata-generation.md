---
type: architecture
component: metadata
status: current
created: 2026-03-17
updated: 2026-10-13
tags: [metadata, grok, llm, hallucination-fix]
---

## Overview

`news/metadata_generation.go` makes the API calls that turn a selected
article into a broadcast summary, platform metadata, and the anchor image.
This session fixed a real correctness bug in the summary call
(`GenerateEnrichedNewsContent` was fabricating facts, including a wrong
publish year, for genuine current articles) and separately shortened the
target summary length for GPU cost reasons (see [[pipeline-overview]]).

## How It Works

### Text Metadata: `GenerateEnrichedNewsContent`

**The bug, and why it existed**: the system prompt told Grok to "visit the
article URL provided... read the full article content," but the actual API
call was a plain `/v1/chat/completions` request with zero browsing/tool
capability — a gap that predated this session, not introduced by it. Without
real content, Grok pattern-matched the headline against its training data and
fabricated specifics. Confirmed directly: a genuine same-day 2026 article
about IMF bond-yield warnings came back from the old code with a summary
ending "...reported by Business Insider on October 2024" — a real 2024 IMF
report on a similar topic the model actually knew about, incorrectly
attributed to the current story.

**Two fixes were tried; the second one is what shipped.**

1. *Agentic web search* (not kept) — switched to x.ai's `/v1/responses`
   endpoint with the `web_search` tool (requires `grok-4.7`; x.ai's older
   `search_parameters` chat-completions approach has been removed and now
   returns `410`). This worked correctly — real content, no fabrication — but
   cost ~30x more per call (~$0.54, measured via the API's own
   `cost_in_usd_ticks` field) than a plain completion, because the model ran
   3 autonomous searches and pulled in ~100x more input tokens, for no
   benefit over just fetching the one URL already known.
2. *Self-fetch* (kept) — a plain Go HTTP GET to `article.ArticleUrl`
   (`fetchArticleText`), HTML-to-text extraction via `golang.org/x/net/html`
   (strips `script`/`style`/`nav`/`header`/`footer`/`svg`, collapses
   whitespace, caps at 12,000 chars), fed directly into a **non-agentic**
   `grok-4.7` completion via the Responses API. Measured cost: ~$0.05/call —
   ~10.5x cheaper than the agentic approach, same corrected output quality.
   `grok-4.7` was kept (not reverted to `grok-3`) purely for its lower
   per-token rate ($2/$6 per M in/out vs grok-3's $3/$15) — safe to do once
   there's no agentic search overhead inflating token usage. There is **no**
   `web_search`/tool-use anywhere in the final code (confirmed via grep for
   `web_search`/`Tools:` across `news/` and `metadata/` — zero matches).

See [[2026-10-13-newsapi-to-gdelt-migration]] for the full reasoning and real
cost numbers behind picking self-fetch over agentic search.

Flow:

1. Fetch the real article text (`fetchArticleText`); on any failure this
   returns `""` rather than erroring — the prompt is written to handle an
   empty article text by refusing to fabricate content, not to error out.
2. Build the prompt via `metadata.UserPromptForArticle(title, url, articleText)`
   — note the **new third parameter**; this is a breaking signature change
   from the pre-session version.
3. POST to `https://api.x.ai/v1/responses` with model `grok-4.7`, no `tools`.
4. Parse the Responses API's `output[].content[].text` shape (different from
   chat completions' `choices[0].message.content` — see `xaiResponsesResponse.outputText()`).
5. Strip markdown fences, unmarshal into `metadata.LLMMetadataResponse`.

### Image Generation: `GenerateNewsroomBackground`

Unchanged this session except for **how often it's called** — see
[[pipeline-overview]]'s cost-optimization section: `main.go` now reuses one
fixed image across every video instead of calling this on every run. The
function itself (model `grok-imagine-image-2.0`, POST to
`/v1/images/generations`, saves as `backgrounds/newsroom_{timestamp}.jpg`) is
untouched and still exists for the one-time bootstrap case.

## LLM Response Schema

Unchanged — `LLMMetadataResponse{Summary, SEO, Platforms}`, see
`metadata/types.go`.

## System Prompt Details (from `metadata/prompts.go`)

- **No longer instructs Grok to "visit the URL."** It now explicitly tells
  the model to work strictly from the article text provided in the user
  prompt, not to supplement from general knowledge, and never to state a
  publication date unless the article text itself states one.
- **Summary target cut from 150-200 words (~60s spoken) to 90-110 words
  (~40s spoken)** — a deliberate cost trade-off (see [[pipeline-overview]]),
  explicitly asking for the **two** most important points/developments within
  that tighter budget (not one), each with only its most essential supporting
  context.
- Platform-specific metadata rules (YouTube/TikTok/Instagram/Twitter/
  Facebook/LinkedIn) unchanged.
- The old "if article is inaccessible, find the story from AP/Reuters/BBC/
  Guardian" fallback instruction is gone — replaced by "if the article text
  provided is empty or too short, return empty strings/arrays rather than
  inventing content," since the model no longer has (or is asked to use) any
  path to independently find the story elsewhere.

## Key Files

- `news/metadata_generation.go` — `GenerateEnrichedNewsContent`,
  `fetchArticleText`, `extractVisibleText`, `GenerateNewsroomBackground`,
  `ConvertToContentItem`
- `metadata/prompts.go` — `MetadataGenerationPrompt()`,
  `UserPromptForArticle(title, url, articleText)`
- `metadata/types.go` — `LLMMetadataResponse` and platform metadata structs

## Dependencies

- Depends on: `X_AI_KEY`, `golang.org/x/net/html` (new this session, direct
  dependency), x.ai's Responses API (`/v1/responses`)
- Used by: `main.go`; output feeds `news.ConvertToContentItem` and the
  manifest

## Configuration

| Env Var | Description |
|---------|-------------|
| `X_AI_KEY` | X.AI API key for the text (Responses API) and image endpoints |

| Parameter | Value |
|-----------|-------|
| Text model | `grok-4.7` (was `grok-3`) |
| Text endpoint | `/v1/responses`, no tools (was `/v1/chat/completions` via `grok-go`) |
| Article text cap | 12,000 chars |
| Image model | `grok-imagine-image-2.0` |
| Timeouts | 5 min (text + image calls), 20s (article fetch) |

## Not yet done

- No retry/backoff if the article fetch returns a non-200 or malformed HTML —
  it just falls back to the empty-text path.
- `fetchArticleText`'s extraction is a generic text-node walk, not an
  article-body-specific extractor (e.g. no readability-style main-content
  detection) — it can include leftover boilerplate (nav text that isn't in
  `skipTags`, cookie banners, etc.) within the 12,000-char cap alongside the
  real article text. Not observed to cause quality problems in live testing,
  but not specifically guarded against either.

## Related

- [[pipeline-overview]] — Where this fits in the pipeline; the cost math behind the word-count cut
- [[2026-10-13-newsapi-to-gdelt-migration]] — Full reasoning for self-fetch vs agentic search, with real cost comparison
- [[grok-xai]] — API integration details for Grok
- [[metadata-generation-prompt]] — Updated prompt engineering details
- [[video-generation]] — Next stage: uses the summary for narration
