---
type: decision
component: news-fetching
status: accepted
created: 2026-10-13
context: "NewsAPI's free tier was discovered to be licensed for development/testing only, not the production/published use this pipeline makes of it. A wide survey of alternatives — including several scraping approaches explicitly considered and rejected on licensing grounds — led to GDELT's public BigQuery dataset as the replacement."
tags: [news-fetching, licensing, gdelt, bigquery, newsapi, cost]
---

## Decision

`news.ParseNewsArticles()` no longer uses NewsAPI at all. It now sources
candidate articles from GDELT's public BigQuery dataset (free, confirmed
commercially-licensed), scored for relevance/significance by one batched Grok
call. See [[news-fetching]] for the implementation and
[[gdelt-bigquery]] for the GDELT integration itself.

A related sub-decision is folded into this note: the summary-generation step
(`GenerateEnrichedNewsContent`) was separately found to have a real
correctness bug (fabricating details, including a wrong publish date, for
genuine current articles) caused by a prompt that assumed URL-browsing
capability the actual API call never had. The fix — fetching the article
ourselves rather than using an AI-agentic web-search tool — is documented
here because the cost comparison between the two approaches is a real,
measured, and easily-forgotten number.

## Context

NewsAPI's own pricing page states its free "Developer" tier is "for
development and testing of **all project types**," with a documented 24-hour
publish delay, while its paid "Business" tier ($449/mo as checked) is
explicitly "for production and published commercial projects," with
real-time articles. This pipeline publishes finished videos to YouTube/TikTok
— "production and published" by NewsAPI's own definition — which the free
tier the codebase was actually using does not cover. This was true since
NewsAPI was first integrated into this project, not something this session's
changes introduced; it simply hadn't been checked against NewsAPI's actual
terms until this session.

## Options Considered

Each of the following was evaluated on its own terms — read directly from
official pricing/terms pages, not inferred — before GDELT was found:

1. **Pay for NewsAPI's Business tier** ($449/mo) — technically simplest (same
   code, same API shape), but expensive for this project's scale and doesn't
   address that the underlying problem (licensing cost of commercial news
   redistribution) would recur with any similar paid aggregator.
2. **Guardian Open Platform** — real `politics`/`business` sections, generous
   free-tier request limits, but its free "Developer" key is explicitly
   non-commercial only per Guardian's own access page; commercial use
   requires a custom-priced commercial key. Rejected: same licensing problem
   as NewsAPI's free tier, just from a different vendor.
3. **GNews / NewsData.io** — both have real article-category filtering, but
   GNews's free tier is non-commercial only, and both have multi-hour publish
   delays on their free tiers (12h+, vs. NewsAPI's 24h) — doesn't fix the
   underlying licensing-cost problem, only shifts the delay slightly.
4. **Scraping Apple News, The Wall Street Journal, Google News, or Yahoo
   News directly** — explicitly considered and rejected. Checked each
   platform's own current terms directly (not assumed): all five prohibit
   automated/scraped access in their own terms (Apple's Media Services
   Terms: "You may not use any software, device, automated process... to
   scrape... any portion of the Content"; Dow Jones/WSJ's subscriber
   agreement specifically names "data mining, text mining, or trend
   analysis" as prohibited; Google's Terms of Service bars automated access
   exceeding human browsing rate; Yahoo's terms bar "robots, spiders,
   scrapers... without express prior permission"), and separately, all
   license content for **personal, non-commercial use only** regardless of
   how it's accessed — meaning even a legitimately-authenticated personal
   subscription (e.g. a personal WSJ account) does not carry a license to
   build commercial derivative video content from the articles, independent
   of the scraping-mechanics problem. Both problems are independent and each
   alone is disqualifying.
5. **GDELT Project's public BigQuery dataset** — chosen. GDELT's own terms
   state data is available "for unlimited and unrestricted use for any
   academic, commercial, or governmental use of any kind without fee." Real,
   not third-party-summarized: confirmed on GDELT's own published terms page.
   Genuinely real-time (confirmed empirically, <15 min lag, vs. NewsAPI's
   documented 24h embargo), and queryable with far more precision than a
   keyword-search API (BigQuery SQL over structured theme tags and CAMEO
   event codes, not a single text query parameter).

## Rationale

GDELT solves the actual problem (a free source whose own terms affirmatively
permit commercial reuse) rather than working around NewsAPI's restriction or
finding a differently-restricted substitute. The tradeoff is real engineering
cost: GDELT is a structured event database, not a "give me today's top
headline" API, so discovering good candidates required building real
query/filtering logic (see [[news-fetching]]) rather than a single
GET request. That engineering cost was worth paying once, in exchange for a
source with no recurring licensing bill and no commercial-use restriction to
later discover the hard way.

**Real measured volume funnel for the politics discovery query** (CAMEO
codes, no domain allowlist — see [[news-fetching]] for why no
allowlist):

| Filter | Unique candidates/day |
|---|---|
| CAMEO codes only, US-related | 809 |
| + GOV/ELI/JUD actor-type required | 217 |
| + named institution required (not a generic role word) | 21 |

**Real measured result for the finance discovery query** (GKG themes +
financial-wire allowlist — see [[news-fetching]] for why an
allowlist is right here specifically): cut an unfiltered theme-only pool from
~98/day (dominated by single-company press-release noise) to ~11/day, zero
small-cap noise in the sample.

### Sub-decision: self-fetch vs. agentic web search, for the separate summary-generation bug

Once `GenerateEnrichedNewsContent`'s hallucination bug was found (see
[[metadata-generation]] for the full bug description), two fixes
were built and measured, not just reasoned about:

| Approach | Cost/call (measured via `cost_in_usd_ticks`) | Mechanism |
|---|---|---|
| Original (broken) | $0.018 | Plain completion, title only, fabricates content |
| Agentic `web_search` tool (`grok-4.7` + 3 autonomous searches) | $0.536 | Correct output, but model ran its own searches and pulled ~100x more tokens |
| **Self-fetch (kept)** | **$0.051** | Plain Go HTTP GET + HTML-to-text, fed to a non-agentic `grok-4.7` completion |

Self-fetching is ~10.5x cheaper than the agentic-search approach for
identical output quality, because the model is never asked to find the
article — it's handed the one URL already known and the real content from
it. The lesson generalizes: an agentic tool is the expensive option when the
target is already known; it earns its cost only when genuine open-ended
search is needed, which this use case never was.

## Consequences

- `news/parseNewsArticles.go` fully rewritten; `NEWS_API_KEY` removed from
  the codebase. New required env var: `GCP_PROJECT_ID`.
- `news/metadata_generation.go` and `metadata/prompts.go` also rewritten as
  part of the same effort — see [[metadata-generation]].
- New direct Go dependencies: `cloud.google.com/go/bigquery`,
  `golang.org/x/net/html`.
- `vault/integrations/infrastructure/newsapi.md` and
  `vault/system/architecture/news-fetching.md` are now fully superseded —
  recommend deletion/replacement, see this session's summary.
- Discovery cost is effectively $0 (BigQuery free tier) + ~$0.05/run (Grok
  scoring) + ~$0.05/run (Grok summary generation) — see [[pipeline-overview]]
  for the full per-video cost breakdown including the video-generation step,
  which still dominates total cost.
- The politics discovery query's residual noise (~10-15%, from GDELT's
  per-sentence actor-tagging mechanics) is an accepted, understood limitation
  handled by Stage 4 scoring, not something to re-litigate without new
  evidence that it's actually causing bad selections in production.

## Related

- [[news-fetching]] — The implementation this decision produced
- [[gdelt-bigquery]] — GDELT/BigQuery integration details and licensing quote
- [[metadata-generation]] — The related summary-generation bug fix
- [[pipeline-overview]] — Full pipeline cost context
