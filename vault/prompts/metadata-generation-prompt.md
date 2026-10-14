# Metadata Generation Prompt

## Overview

This is the system prompt used in `metadata/prompts.go` → `MetadataGenerationPrompt()`. It is passed to `grok-4.7` via x.ai's Responses API (changed from `grok-3` via chat completions this session) as a single call that generates the news summary and all platform metadata simultaneously.

The user prompt is constructed by `UserPromptForArticle(articleTitle, articleURL, articleText)` — **note the new third parameter**, a breaking signature change this session. `articleText` is the real article body, fetched directly by `fetchArticleText()` in Go before this prompt is built — see [[metadata-generation]] for why. Grok is **no longer asked to fetch the article itself**; the old prompt's "visit the URL" instruction was removed because the actual API call never had browsing capability, and Grok was observed fabricating details (including a wrong publish year) to compensate.

---

## What the System Prompt Asks For

The prompt instructs Grok to act as a "professional multi-platform content strategist and news writer" and to:

1. Read the article text provided in the user prompt (fetched directly from the source, not by the model)
2. Base the summary strictly on that text — no supplementing from general knowledge, no guessing at specifics the text doesn't contain
3. Generate a broadcast-quality news summary (**90-110 words**, down from 150-200)
4. Create platform-specific metadata for six platforms: YouTube, TikTok, Instagram, Twitter/X, Facebook, and LinkedIn

All of this is returned in a single JSON response — no markdown, no code blocks, raw JSON only.

---

## Expected JSON Output Schema

```json
{
  "summary": "90-110 word broadcast news summary",
  "seo": {
    "primary_keywords": ["keyword1", "keyword2", "keyword3"],
    "secondary_keywords": ["keyword4", "keyword5"],
    "topics": ["Topic1", "Topic2"],
    "sentiment": "positive|negative|neutral",
    "target_audience": ["audience1", "audience2"]
  },
  "platforms": {
    "youtube": {
      "title": "Engaging title (max 100 chars)",
      "description": "Detailed description with keywords (max 1000 chars recommended)",
      "tags": ["tag1", "tag2", "tag3"],
      "timestamps": [
        {"time": "0:00", "label": "Introduction"},
        {"time": "0:10", "label": "Key Point 1"},
        {"time": "0:22", "label": "Key Point 2"},
        {"time": "0:33", "label": "Conclusion"}
      ]
    },
    "tiktok": {
      "caption": "Hook + value + CTA (max 150 chars for best performance)",
      "hashtags": ["hashtag1", "hashtag2", "hashtag3"]
    },
    "instagram": {
      "caption": "Caption with emojis and line breaks (5-10 hashtags at end)",
      "hashtags": ["hashtag1", "hashtag2", "hashtag3"]
    },
    "twitter": {
      "tweet": "Concise hook with question or CTA (max 280 chars)",
      "hashtags": ["hashtag1", "hashtag2"]
    },
    "facebook": {
      "message": "Longer-form post with emotional hook",
      "link_description": "Preview text for link sharing"
    },
    "linkedin": {
      "post_text": "Professional tone, industry insights, thought leadership angle",
      "hashtags": ["ProfessionalHashtag1", "ProfessionalHashtag2"]
    }
  }
}
```

Note the YouTube timestamp example changed from 4 markers over ~45s (`0:00/0:15/0:30/0:45`) to 4 markers over ~33s (`0:00/0:10/0:22/0:33`), matching the shorter target video length.

This maps directly to `metadata.LLMMetadataResponse` in `metadata/types.go`. After parsing, `ConvertToContentItem()` in `news/metadata_generation.go` enriches the struct with platform defaults (privacy status, category IDs, etc.) before writing to the manifest.

---

## Platform-Specific Formatting Rules

Unchanged this session.

**YouTube**
- Title: front-load keywords, 60–70 chars optimal (max 100)
- Description: first 150 chars appear before "Show more" — make them count
- Max 1000 chars recommended (prompt notes YouTube does not afford more)
- Tags: 3–5 highly relevant, not generic
- Timestamps: improve watch time, use 4 markers (intro, 2 key points, conclusion)

**TikTok**
- Caption: hook in first 3 seconds of text, create FOMO, max 150 chars for performance
- Hashtags: 3–5 trending + niche (prompt discourages 30+)
- CTA: "Follow for more" or engagement prompt

**Instagram Reels**
- Caption: start with emoji, short paragraphs, first line hooks scrollers
- Hashtags: 5–10 mix of popular + niche (not maxing out at 30)
- Location tag included if relevant to the story

**Twitter/X**
- Tweet: question, stat, or provocative framing, max 280 chars
- Hashtags: 1–2 max (more hurt engagement per prompt guidance)
- Thread starter format suggested: "🧵 Here's what you need to know"

**Facebook**
- Emotional hook: surprise, curiosity, concern
- Longer content performs well (300–500 words)
- Ask questions to drive comments
- Paragraph breaks for readability

**LinkedIn**
- Professional tone, industry insights, thought leadership
- "Hot take" or industry trend as opener
- Tag relevant companies/people in post_text
- 3–5 professional hashtags

---

## Summary Requirements (from prompt, updated 2026-10-13)

- **90-110 words** (was 150-200) — ~40 seconds spoken (was ~60)
- Neutral, factual, authoritative tone (broadcast style)
- Engaging hook to open
- **Prioritize the two most important points/developments**, each with only
  essential supporting context — explicitly instructed not to try to cover
  every point the article makes, since the tighter word budget doesn't allow
  it (this instruction is new; the old prompt had no guidance on what to cut
  when a long article couldn't fit in 150-200 words either, it just didn't
  need to cut as aggressively)
- Cite the original source
- No speculation, opinions, or emotional language
- Meaningful conclusion conveying the article's main point
- **Never state a publication date unless the article text itself states
  one** — new rule, directly added in response to the hallucinated-date bug
  (see [[metadata-generation]])

---

## Fallback / Verification Behavior (changed this session)

Old behavior: if the article URL was inaccessible, Grok was instructed to
independently find the story from AP/Reuters/BBC/Guardian/Al Jazeera, and
only return empty JSON if no outlet confirmed it.

**New behavior**: there is no "find it elsewhere" fallback anymore, because
the model is never asked to search — the article text is handed to it
directly or not at all. If `fetchArticleText()` fails and returns `""`, the
user prompt says so explicitly ("article text could not be fetched — use
VERIFICATION rules"), and the system prompt instructs Grok to return empty
strings/arrays rather than inventing content. Callers should still validate
that `summary` is non-empty before proceeding, same as before.

---

## What Works Well

- Single-call efficiency unchanged: one API call returns summary + all six platforms' metadata + SEO info.
- JSON-only output instruction reduces post-processing friction; caller still strips markdown fences defensively.
- Platform character limits and hashtag counts are encoded directly in the prompt.
- **The self-fetch fix closed a real correctness gap** — verified live, the new prompt + real article text produces summaries with specific, accurate details (named reports, real figures) that a title-only guess could never have produced, and no fabricated dates.

## What Could Be Improved

- Temperature/consistency notes from the old version still apply — not re-verified this session.
- **The YouTube description cap** inconsistency (prompt says 1000 chars, `YouTubeMetadata` type comment says 5000) — not addressed this session, still worth fixing.
- **No output length hint per-platform** for Facebook — unchanged.
- `fetchArticleText()`'s extraction is a generic text-node walk (see [[metadata-generation]]), not an article-body-specific extractor — could occasionally include boilerplate alongside real article text within its 12,000-char cap. Not observed to cause problems in live testing.
- The two-key-points instruction hasn't been stress-tested against very dense or very sparse source articles — worth watching in production.

## Related

- [[metadata-generation]] — Architecture of the metadata generation system, including the self-fetch fix
- [[2026-10-13-newsapi-to-gdelt-migration]] — The real cost comparison behind choosing self-fetch over agentic web search
- [[grok-xai]] — API integration details
- [[summary-tuning]] — Updated tuning notes for the new word count target
