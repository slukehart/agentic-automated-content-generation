# Knowledge Vault

Top-level map of the project knowledge base.

## Contents

- [[goals]] — Project goals (human-authored)
- [[roadmap]] — Project roadmap and phases (human-authored)
- [[pipeline-overview]] — End-to-end pipeline architecture
- [[news-fetching]] — News discovery via GDELT BigQuery + Grok relevance scoring (replaced NewsAPI, 2026-10-13)
- [[metadata-generation]] — Grok-powered summary (self-fetched article text) and platform metadata
- [[video-generation]] — AI avatar video generation via RunPod Serverless (Kokoro + LongCat-Video-Avatar-1.5)
- [[manifest-system]] — JSON content manifest with thread-safe operations
- [[upload-system]] — YouTube and TikTok upload controllers
- [[2026-03-16-custom-model-over-heygen]] — Decision: replace HeyGen with custom model
- [[video-avatar-model-selection]] — Decision: LongCat-Video-Avatar-1.5 + Kokoro-82M over MuseTalk/LatentSync + Chatterbox
- [[2026-09-22-video-hosting-cloud-comparison]] — Decision: RunPod Serverless on an A40 GPU, with real cost/VRAM data
- [[2026-10-13-newsapi-to-gdelt-migration]] — Decision: replace NewsAPI with GDELT BigQuery + Grok, after a licensing-driven survey of alternatives
- [[gdelt-bigquery]] — GDELT/BigQuery integration details (schema, access, licensing)
- [[grok-xai]] — Grok/X.AI API integration details
- [[youtube-api]] — YouTube Data API v3 integration
- [[tiktok-api]] — TikTok Content Posting API integration
- [[instagram-api]] — Instagram API (planned)
- [[twitter-api]] — Twitter API (planned)
- [[facebook-api]] — Facebook API (planned)
- [[linkedin-api]] — LinkedIn API (planned)
- [[metadata-generation-prompt]] — Prompt engineering for metadata generation (updated 2026-10-13: self-fetch, 90-110 words)
- [[summary-tuning]] — Summary quality tuning notes (updated 2026-10-13: word-count cut for GPU cost reasons)
