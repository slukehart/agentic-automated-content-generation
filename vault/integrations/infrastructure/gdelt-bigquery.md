---
type: integration
service: gdelt-bigquery
category: infrastructure
status: implemented
auth_method: iam
created: 2026-10-13
updated: 2026-10-13
tags: [news, gdelt, bigquery, discovery]
---

## Overview

The GDELT Project (Global Database of Events, Language, and Tone) is a free,
continuously-updated, real-time database of global news events, published as
public BigQuery datasets under `gdelt-bq`. This pipeline queries it directly
via the official `cloud.google.com/go/bigquery` Go client to discover
candidate finance and politics articles, replacing NewsAPI entirely (see
[[2026-10-13-newsapi-to-gdelt-migration]] for why).

## Authentication

BigQuery access uses Google Cloud **Application Default Credentials** via the
already-authenticated `gcloud` CLI on the host machine — not a separate API
key. The querying GCP project (set via `GCP_PROJECT_ID`) is billed for query
processing; the GDELT dataset itself is Google-hosted public data with no
separate access fee.

## Licensing

Confirmed from GDELT's own published terms (not a third-party summary):

> "All datasets released by the GDELT Project are available for unlimited and
> unrestricted use for any academic, commercial, or governmental use of any
> kind without fee." Redistribution/rehosting is explicitly permitted, with
> citation/link-back as the only requirement.

This was the deciding factor after NewsAPI's free tier was found to be
licensed for "development and testing" only (its paid "Business" tier is
required for "production and published" use, which is what this pipeline
does) — see [[2026-10-13-newsapi-to-gdelt-migration]] for the full survey of
alternatives that were also considered and rejected before landing on GDELT.

## Tables Used

Two tables, both **day-partitioned** (`_PARTITIONTIME`) twins of GDELT's
full historical tables — partition filtering is what keeps query cost low
(an unfiltered query can scan hundreds of GB; a same-day-partitioned query
scans tens of MB):

- **`gdelt-bq.gdeltv2.gkg_partitioned`** (GKG — Global Knowledge Graph): one
  row per article per 15-minute scan, with free-text theme tags
  (`V2Themes`), source domain (`SourceCommonName`), a translation marker
  (`TranslationInfo` — non-null means machine-translated from another
  language), and a metadata blob (`Extras`) that often embeds the page's
  `<PAGE_TITLE>` tag — used for article discovery-by-topic (finance).
- **`gdelt-bq.gdeltv2.events_partitioned`**: structured actor-to-actor
  events coded against the CAMEO taxonomy (e.g. code `173` = arrest/detain,
  `172` = impose sanction, `174` = expel/deport), with actor names, actor
  type codes (`GOV`/`ELI`/`JUD`/etc.), and country/geo fields — used for
  discovering hard-news political *actions* rather than topic-tagged
  articles. Has no title field; joined to GKG on URL when one is needed.

See `news/parseNewsArticles.go` for the exact query shapes against each
table, and [[news-fetching]] for why each table was matched to its
topic (GKG for finance, Events for politics — not interchangeable).

## Known Mechanics Worth Knowing

- **Freshness**: confirmed empirically to lag real time by under 15 minutes —
  not an artificial embargo like NewsAPI's. The GDELT project itself
  continuously ingests and re-scans global news.
- **Re-scanning produces near-duplicate rows**: the same article can appear
  in GKG across multiple 15-minute scan windows with slightly different
  `Extras` content. Both discovery queries dedupe by URL
  (`DocumentIdentifier`/`SOURCEURL`).
- **Actor tagging is per-sentence dictionary matching, not subject
  detection** — see [[news-fetching]]'s politics-discovery section
  for the real consequence of this (incidental actor mentions tagging
  unrelated articles) and why it's handled downstream rather than chased away
  in SQL.
- **A fixed domain allowlist is the wrong fix for noise on the politics
  side** — tested directly, and a real story broke across 10+ regional
  outlets before any major national brand covered it. It's the right fix for
  finance, where coverage is wire-driven. Don't assume one approach
  generalizes to the other topic.

## Real Cost

- ~50MB scanned per run across both discovery queries — inside BigQuery's
  free 1TB/month tier (BigQuery Sandbox) at any realistic run volume for this
  project. Effectively **$0/month**.
- No per-row or per-query licensing fee from GDELT itself.

## Rate Limits & Quotas

None observed specific to GDELT's BigQuery tables beyond standard BigQuery
project quotas. (Separately: GDELT's own REST API, `api.gdeltproject.org`,
has a documented ~1 request/5 seconds rate limit and was found unreliable
to query directly from this development environment — **this pipeline does
not use that REST API at all**; it queries BigQuery exclusively, which has no
comparable per-request throttling.)

## Implementation Status

Implemented and live-verified multiple times this session, including a real
end-to-end paid pipeline run that correctly selected a genuine, on-topic
finance story.

## Related

- [[news-fetching]] — How this pipeline consumes GDELT (exact query shapes, why GKG vs Events per topic)
- [[2026-10-13-newsapi-to-gdelt-migration]] — Why GDELT was chosen over NewsAPI and several other alternatives
