# Architecture

How each component of the pipeline works.

## Contents

- [[pipeline-overview]] — End-to-end pipeline: news fetch → metadata → video → upload
- [[news-fetching]] — NewsAPI article retrieval, first-article selection
- [[metadata-generation]] — Grok-3 single-call summary + 6-platform metadata generation
- [[video-generation]] — AI avatar video generation via RunPod Serverless (Kokoro narration + LongCat-Video-Avatar-1.5)
- [[manifest-system]] — Thread-safe JSON content manifest with CRUD operations
- [[upload-system]] — YouTube OAuth upload + TikTok PKCE inbox upload
