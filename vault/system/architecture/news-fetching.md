---
type: architecture
component: news-fetching
status: current
created: 2026-03-17
updated: 2026-10-13
tags: [news, gdelt, bigquery, grok, discovery]
---

## Overview

`ParseNewsArticles()` in `news/parseNewsArticles.go` no longer calls NewsAPI —
`NEWS_API_KEY` has been removed from the codebase entirely. It now runs a
five-stage discovery pipeline against Google's public `gdelt-bq` BigQuery
dataset (the GDELT Project — a free, real-time global news/event database,
confirmed by GDELT's own published terms to allow unrestricted commercial use)
and a single batched Grok relevance-scoring call:

1. **Finance discovery** — query GDELT's GKG table for economic-theme articles
   from major financial wires
2. **Politics discovery** — query GDELT's Events table for hard-news political
   actions from named institutions
3. **Title extraction** — pull each candidate's headline out of a GKG metadata
   field (neither source table has a dedicated title column)
4. **Relevance & significance scoring** — one batched Grok call scores every
   candidate and flags cross-domain duplicates of the same story
5. **Selection** — the highest-scored candidate above a minimum bar wins;
   nothing clearing the bar is a clean failure, not a silent fallback

This replaced NewsAPI primarily because of a licensing problem, not a
technical one — see [[2026-10-13-newsapi-to-gdelt-migration]] for the full
reasoning trail (NewsAPI's free tier is licensed for "development and
testing" only, not the "production and published" use this pipeline makes of
it; several other candidate sources were evaluated and rejected before GDELT).

## Why two different query strategies for finance vs. politics

The two topics are deliberately NOT queried the same way:

- **Finance** uses a **domain allowlist** (15 major financial wires). This is
  the right call for finance specifically: genuinely market-moving financial
  news (a Fed statement, an IMF report, bank earnings) is wire-driven —
  virtually every major outlet gets it from the same primary sources near-
  simultaneously, so restricting to known-reputable wires cuts small-cap PR
  noise (debt-financing press releases, junior mining reports, single-stock
  analyst notes) without missing real stories.
- **Politics** has **no domain allowlist**. A real test case — a federal
  search of a sitting Representative's home — broke across 10+ regional and
  affiliate outlets (Fox affiliates, regional newspapers, a homeland-security
  trade publication) before any short list of "major national brands" would
  have covered it. An allowlist here would have missed the story entirely.
  Precision instead comes from requiring a **named political institution** as
  a matched actor (see below), not from which domain published it.

## How It Works

### Stage 1 — Finance discovery (`fetchFinanceCandidates`)

Queries `gdelt-bq.gdeltv2.gkg_partitioned`:

- `V2Themes LIKE '%ECON_STOCKMARKET%' AND V2Themes LIKE '%ECON_INTEREST_RATES%'`
  — two economic themes ANDed together. Single-theme matching alone was
  tested and found far too noisy (unrelated articles merely mentioning stocks
  or rates in passing); requiring both brought real-world precision from
  roughly 1-in-3 relevant to consistently on-topic.
- `TranslationInfo IS NULL` — restricts to original-English sources. GDELT
  tags machine-translated articles; without this filter, foreign-language
  financial coverage (that happens to mention a US topic) slips through.
- `SourceCommonName IN UNNEST(financial_wires)` — the 15-domain allowlist
  (see `financialWires` in `news/parseNewsArticles.go`: Reuters, Bloomberg,
  CNBC, WSJ, FT, Barron's, MarketWatch, AP, The Economist, Business Insider,
  Forbes, Fortune, Investor's Business Daily, Axios, Yahoo Finance).
- Deduplicated by `DocumentIdentifier` (GDELT re-scans the same URL across
  multiple 15-minute snapshots, producing near-duplicate rows otherwise).

### Stage 2 — Politics discovery (`fetchPoliticsCandidates`)

Queries `gdelt-bq.gdeltv2.events_partitioned`, **not** GKG. GKG's topic themes
(`GENERAL_GOVERNMENT`, `LEGISLATION`) were tried first and found to skew
toward procedural/legislative news; Events' CAMEO action codes capture actual
hard-news events instead:

- `EventCode IN ('173','172','174')` — arrest/detain/charge, impose sanction,
  expel/deport, respectively. (An earlier version also included `091`,
  investigate crime/corruption, but this fired on routine local criminal
  investigations unrelated to politics and was dropped.)
- `Actor1CountryCode = 'USA' OR Actor2CountryCode = 'USA' OR ActionGeo_CountryCode = 'US'`
  — restricts to US-related events.
- `Actor1Type1Code IN ('GOV','ELI','JUD') OR Actor2Type1Code IN (...)` — one
  actor must be typed government/elite/judiciary.
- `actor IN UNNEST(political_institutions)` — the actor must additionally be
  one of 20 specifically **named** institutions (`politicalInstitutions` in
  code: The White House, Congress, Senate, Supreme Court, Federal Court,
  Attorney General, Secretary of State, Cabinet, FBI, DHS, ICE, DOJ, Pentagon,
  State Department, Treasury, CIA, Homeland Security, etc.) — not a generic
  role word. GOV/ELI/JUD alone matches generic words like "AUTHORITIES" or
  "JUDGE" on ordinary local crime reporting; requiring a named institution cut
  candidate volume from 809/day → 217/day → 21/day across successive
  tightenings, while shifting the sample from mostly routine crime to mostly
  genuine political events.

**A real, structural limitation, by design, not a bug to chase away in SQL**:
GDELT's actor tagging is per-sentence dictionary matching, not subject
detection — it splits an article into sentences, matches any phrase against
an actor dictionary and any verb phrase against the CAMEO code list, and pairs
whichever actor appeared nearest the matched verb in that one sentence. An
incidental mention of "the Attorney General" anywhere in a long article can
tag the whole article, regardless of whether that's its actual subject. This
residual noise (observed ~10-15% even after the institution-name filter) is
not solvable with more SQL — it's handled downstream by Stage 4 instead.

Events has no title column; this query joins to GKG on
`gkg.DocumentIdentifier = events.SOURCEURL` to reach one.

### Stage 3 — Title extraction

Neither `gkg_partitioned` nor `events_partitioned` has a dedicated headline
field. GKG's `Extras` column embeds a `<PAGE_TITLE>...</PAGE_TITLE>` tag on
most records; both discovery queries extract it via
`REGEXP_EXTRACT(Extras, r'<PAGE_TITLE>(.*?)</PAGE_TITLE>')` and candidates
with no extractable title are filtered out. `runDiscoveryQuery` also decodes
HTML entities in the extracted title (`html.UnescapeString`).

### Stage 4 — Relevance & significance scoring (`scoreCandidates`)

Structured signals run out at this point — `NumSources`/`NumMentions` on the
Events table are per-row, not per-story (a single real story's own rows
individually showed counts of 1-3, not an aggregate); clustering by
`Actor1Name`/`Actor2Name` collapses unrelated stories together, since GDELT's
actor extraction is often just a bare country name like "UNITED STATES."

Instead, one Grok (`grok-3`) call is given every candidate's title, topic
(finance/politics), source domain, and matched CAMEO actor/event code, and
asked to score each 0-10 on two combined criteria — genuine relevance (not an
incidental mention) and real-world significance (not routine local crime, not
a stock-forum post, not a single company's press release) — and to flag
cross-domain duplicates of the same underlying story. This is **one call per
pipeline run, not one call per candidate** — the whole daily pool (typically
~30, observed as high as ~120 on a busy news day) is scored together. Cost:
~$0.05/run, measured directly via the API's own `cost_in_usd_ticks` field.

### Stage 5 — Selection

The candidate with the highest score wins. If the best score is below
`minRelevanceScore` (currently 5.0), the run fails cleanly
(`log.Fatal`) rather than falling back to a low-quality pick — a quiet news
day producing nothing worth a video is an accepted, expected outcome, not an
error condition to route around.

## Data Structures

```go
type AiArticleParameters struct {
    ArticleUrl   string `json:"articleUrl"`
    ArticleTitle string `json:"articleTitle"`
}

type discoveryCandidate struct {
    ID        int
    URL       string
    Domain    string
    Title     string
    Topic     string // "finance" or "politics"
    Actor     string // politics only
    EventCode string // politics only
}
```

`AiArticleParameters` is unchanged — it's still the only thing this stage
hands downstream, same shape NewsAPI's version always returned.

## Key Files

- `news/parseNewsArticles.go` — `ParseNewsArticles()`, both discovery queries
  and their fetch functions, `scoreCandidates`, the `financialWires` and
  `politicalInstitutions` lists

## Dependencies

- Depends on: `GCP_PROJECT_ID` env var (BigQuery, authenticated via
  Application Default Credentials through the already-logged-in `gcloud` CLI
  — no separate API key needed), `X_AI_KEY` (the Grok scoring call), the
  `cloud.google.com/go/bigquery` Go module
- Used by: `main.go` (result passed to `news.GenerateEnrichedNewsContent`,
  unchanged contract)

## Configuration

| Env Var | Description |
|---------|-------------|
| `GCP_PROJECT_ID` | GCP project BigQuery queries run under (billed project; GDELT's own dataset is free/public) |
| `X_AI_KEY` | Also used here for the Stage 4 scoring call |

**BigQuery cost**: ~50MB scanned per run across both queries — well inside the
1TB/month free tier (BigQuery Sandbox). Effectively $0/month at any
realistic run volume for this project.

## Not yet done

- The Stage 4 scoring rubric/prompt could be tuned further with more real
  samples; it hasn't been validated against a large, diverse sample beyond
  this session's live tests.
- No minimum-pool-size fallback behavior beyond the relevance-score floor —
  e.g. no logic to widen the BigQuery time window if a run's pool is unusually
  thin.
- The 20-institution politics allowlist was built to cover the one real test
  case found during development; it may need expansion as more real
  misses/hits are observed in production.

## Related

- [[pipeline-overview]] — Where this fits in the pipeline
- [[2026-10-13-newsapi-to-gdelt-migration]] — Why NewsAPI was replaced and why GDELT was chosen over several other alternatives
- [[gdelt-bigquery]] — GDELT/BigQuery integration details (schema, access, licensing)
- [[metadata-generation]] — Next stage: processes the selected article
