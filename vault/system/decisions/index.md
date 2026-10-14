# Decisions

Records of non-obvious decisions and their rationale.

## Contents

- [[2026-03-16-custom-model-over-heygen]] — Replace HeyGen with custom AWS GPU video model for cost scaling (AWS plan never built — see below for what replaced it)
- [[video-avatar-model-selection]] — LongCat-Video-Avatar-1.5 + Kokoro-82M chosen over MuseTalk/LatentSync + Chatterbox, on license and architecture-fit grounds
- [[2026-09-22-video-hosting-cloud-comparison]] — RunPod Serverless on an A40 48GB GPU, with real measured cost/VRAM data and a survey of cheaper alternatives (all ruled out)
- [[2026-10-13-newsapi-to-gdelt-migration]] — Replace NewsAPI with GDELT's public BigQuery dataset after discovering NewsAPI's free tier is licensed for development/testing only, not the production/published use this pipeline makes of it; surveys and rejects several other sources (Guardian, GNews, NewsData.io, and direct scraping of Apple News/WSJ/Google News/Yahoo) along the way
