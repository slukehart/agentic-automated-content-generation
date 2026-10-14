# Architecture

How each component of the pipeline works.

## Contents

- [[pipeline-overview]] — End-to-end pipeline: news fetch → metadata → video → upload
- [[news-fetching]] — GDELT BigQuery discovery (finance + politics) + Grok relevance scoring, replaced NewsAPI 2026-10-13
- [[metadata-generation]] — Grok-4.7 summary (self-fetched article text, fixes a hallucination bug) + 6-platform metadata generation
- [[video-generation]] — AI avatar video generation via RunPod Serverless (Kokoro narration + LongCat-Video-Avatar-1.5)
- [[manifest-system]] — Thread-safe JSON content manifest with CRUD operations
- [[upload-system]] — YouTube OAuth upload + TikTok PKCE inbox upload
