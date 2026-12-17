# Content Generation Automation

Go-based pipeline that fetches news, generates AI metadata + video, and uploads to social platforms.

## Codebase

- **Language:** Go
- **Entry point:** `main.go`
- **Pipeline:** news discovery (GDELT BigQuery + Grok relevance scoring) → metadata generation (Grok, self-fetches the article) → narration (Kokoro-82M, RunPod Serverless CPU) → avatar video (LongCat-Video-Avatar-1.6, RunPod Serverless GPU) → upload (YouTube, TikTok)
- **Key packages:** `news/`, `metadata/`, `video/`, `media/`
- **Video inference services:** `video/longcat-runpod/` (avatar video, targets an A40 48GB serverless endpoint; the 1.6 build is not deployed yet and the endpoint currently has no network volume -- see its README) and `video/kokoro-runpod/` (narration TTS, deployed on a CPU serverless endpoint)
- **Config:** Environment variables — `GCP_PROJECT_ID` (BigQuery news discovery, uses Application Default Credentials via `gcloud`), `X_AI_KEY`, `TIKTOK_CLIENT_KEY`, `TIKTOK_CLIENT_SECRET`, `RUNPOD_API_KEY`, `RUNPOD_ENDPOINT_ID` (LongCat), `RUNPOD_KOKORO_ENDPOINT_ID` (Kokoro, deployed), `HF_TOKEN` (model downloads)

## Knowledge Vault (`vault/`)

Obsidian-based knowledge base documenting this project. Use it as primary context before exploring code.

### Searching the vault

- **Semantic search:** `smart-connections` MCP — use for conceptual queries ("how does upload work?")
- **Keyword/hybrid search:** `qmd` MCP — use for specific lookups (e.g., `search "manifest"`)
- **Direct read:** `vault/` folder tree when you know the exact file
- **Orientation:** Each vault subfolder has an `index.md` listing its contents — read these first

### Writing to the vault

- **Never** write directly to vault folders
- Draft to `vault/.drafts/` using templates from `vault/templates/`
- Include `draft_reason` in frontmatter explaining why this note is worth keeping
- Notify the user so they can review and promote to the correct folder
- If `.drafts/` has pending notes, use date-prefixed filenames and warn user

### When to draft a vault note

- New component built or significantly changed → architecture note
- Non-obvious decision made → decision note
- Something broke or was surprising → lesson note
- New external service integrated → integration note
- Do NOT draft for: small bug fixes, config tweaks, formatting changes

### Index maintenance

- Every vault subfolder has an `index.md` listing its contents
- **When you create or delete a vault file, update the `index.md` in that folder**
- Keep index entries as one-line descriptions, not full summaries

## Conventions

- Commit messages: short, imperative, lowercase
- Vault notes use YAML frontmatter (see `vault/templates/`)
- Use `[[wiki-links]]` between vault notes for Obsidian graph connectivity
