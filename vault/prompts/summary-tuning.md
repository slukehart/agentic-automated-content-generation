# Summary Tuning

## Overview

The news summary is generated as part of the single metadata generation call in `news/metadata_generation.go` → `GenerateEnrichedNewsContent()`. There is no separate summary-only call — the summary is the `summary` field in the JSON response from `MetadataGenerationPrompt()`. This session also changed **how** the model gets article content (real fetched text, not a URL it can't actually browse) — see [[metadata-generation]] for that fix; this note covers the length/tone tuning only.

---

## Generation Parameters (updated 2026-10-13)

| Parameter     | Value         | Previously |
|---------------|---------------|------------|
| Model         | grok-4.7      | grok-3     |
| Endpoint      | `/v1/responses` (no tools) | `/v1/chat/completions` |
| Article text input | Real fetched text, capped 12,000 chars | none (title + URL only) |
| Timeout       | 5 minutes     | 5 minutes (unchanged) |
| API           | X.AI (x.ai)   | unchanged  |

`grok-4.7` was chosen specifically for its lower per-token rate ($2/$6 per M
in/out vs grok-3's $3/$15) — see [[2026-10-13-newsapi-to-gdelt-migration]] for
why this is safe now (no agentic search overhead inflating the token count).

---

## Target Length and Tone (changed 2026-10-13)

- **Word count: 90-110 words** (was 150-200)
- **Tone:** Neutral, factual, authoritative — broadcast news style (unchanged)
- **Delivery target: ~40 seconds of spoken audio** (was ~60s), at the same
  150 words/min ≈ 2.5 words/sec rate used elsewhere in the codebase

**Why this changed — a real cost finding, not a style preference.** The
avatar-video generation step (RunPod/LongCat on an A40 GPU) was found to
scale almost perfectly linearly with narration segment count: ~$0.08/segment,
with essentially zero fixed overhead (computed from two real data points —
17 segments/66.6 min vs 21 segments/82.4 min — see
[[2026-10-13-newsapi-to-gdelt-migration]] and [[pipeline-overview]] for the
full cost context). Since GPU video generation is ~90%+ of total per-video
cost, cutting narration length directly and proportionally cuts the dominant
cost line, with roughly zero waste from fixed overhead being spread across
fewer segments. A deliberate content trade-off was made explicit at the same
time: the prompt now asks for **two** key points within the tighter budget
(not one), to preserve some substance rather than collapsing to a single
fact.

The word count and estimated speaking duration are still calculated the same
way, post-generation, in `ConvertToContentItem()`:

```go
wordCount := len(strings.Fields(enriched.Summary))
estimatedDuration := int(float64(wordCount) / 2.5) // 2.5 words/sec = 150 words/min
```

Both values are stored in `ContentInfo.WordCount` and `ContentInfo.EstimatedDurationSecs` in the manifest. This formula/code is unchanged — only the target the prompt asks the model to hit has changed.

---

## Prompt-Enforced Summary Rules (updated 2026-10-13)

From the system prompt:

1. Start with an engaging hook
2. Use neutral, factual, authoritative tone — no speculation, opinions, or emotional language
3. **Prioritize the two most important points/developments**, each with only essential supporting context — explicit instruction added this session, since 90-110 words is a genuinely tight budget for a full article and the model needs guidance on what to cut
4. Cite the original source
5. Meaningful conclusion that conveys the article's main point
6. **Never state a publication date unless the article text itself states one** — added this session, directly in response to a real hallucinated-date bug (see [[metadata-generation]])

---

## Quality Observations (live-verified this session, real articles)

**Confirmed working at the new target:**
- Real test (2026-10-13): a 110-word summary of a real IMF bond-yield/AI-debt
  story correctly surfaced two distinct points — the AI-debt-vs-sovereign-
  bonds competition risk, and the broader yield-spike/asset-devaluation risk
  — rather than collapsing to one fact, with correct source attribution and
  no fabricated date.
- Word count adherence was tight in testing: two separate live runs landed at
  106 and 110 words, both within the 90-110 target.

**Carried over from before (not re-verified this session, may still apply):**
- Model variability can push word count slightly outside the target range;
  no enforcement or retry exists if the range is missed.
- No explicit sentence-count or max-sentence-length guidance.
- Source-citation phrasing is still inconsistent in form (outlet name vs.
  "according to [URL]" vs. omitted) even though citation itself is required.

**New, specific to the tighter budget — worth watching in production:**
- The two-key-points instruction hasn't been stress-tested against very
  dense articles (where two points may not do the story justice) or very
  sparse ones (where finding two distinct points may be a stretch). Only
  tested against one real article type (a multi-faceted macro/finance story)
  so far.

**Potential improvements (carried over, not addressed this session):**
- Add a post-generation word count check and retry if outside the 90-110 range
- Add explicit instruction on sentence length/count for TTS pacing
- Add a required first-sentence attribution format

## Related

- [[metadata-generation]] — Architecture of the system these notes apply to, including the self-fetch fix
- [[2026-10-13-newsapi-to-gdelt-migration]] — The real cost data behind the word-count change
- [[pipeline-overview]] — Full pipeline cost context
- [[grok-xai]] — API powering the summary generation
