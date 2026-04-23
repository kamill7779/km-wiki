# km-wiki MVP Design

Date: 2026-04-23
Status: Approved for implementation planning
Repository: `apps/km-wiki`

## Goal

Build `km-wiki` as a minimal runnable, API-first, single-tenant web application.

The first version must prove the core loop:

1. Configure an LLM API key.
2. Upload source documents.
3. Ingest sources into a persistent Markdown wiki.
4. Browse, search, edit, and query the wiki through stable HTTP APIs.

The app is controlled from the web, but the backend contract is the product boundary. Future web, mobile, or automation clients should call the same `/api/v1` APIs.

## Reference Idea

`resources/llm_wiki` provides the product philosophy, not an implementation to copy.

The ideas to keep:

- Raw sources are immutable evidence.
- The generated wiki is a persistent, compounding knowledge artifact.
- `index.md` helps humans and LLMs navigate the wiki.
- `log.md` records how the wiki evolved.
- Chat should answer from the wiki first, not repeatedly rediscover knowledge only from raw files.

The ideas to avoid in the MVP:

- Tauri/local filesystem coupling.
- Large frontend state architecture.
- Embeddings, external search, graph communities, review workflows, and batch queues.
- Complex multi-provider UI behavior before the backend API is stable.

## Scope

In scope:

- Go HTTP server.
- Static web hosting from the same binary/container.
- Single-tenant file storage under `DATA_DIR`.
- LLM configuration API with API key input and masked reads.
- Source upload and source listing.
- Ingest job creation and status tracking.
- Markdown wiki page listing, reading, editing, deleting.
- Simple wiki search.
- Simple graph extraction from wikilinks.
- Chat API that uses wiki content as context.
- Fallback behavior when no LLM is configured.

Out of scope:

- User login, registration, sessions, RBAC, teams, and tenant isolation.
- Platform instance lifecycle.
- Frontend implementation beyond documenting required pages and flows.
- Vector database, PostgreSQL, SQLite, Redis, message queues, or object storage.
- Collaborative editing.
- Real-time websocket streaming.
- Billing, rate limits, and audit logs.

Authentication is delegated to the platform. `km-wiki` only stores the application-level LLM API key.

## Architecture

`km-wiki` is a single container:

```text
client -> Go HTTP API -> file storage under DATA_DIR
                 |
                 -> optional LLM provider
```

Backend modules:

```text
cmd/main.go              server bootstrap
internal/httpapi         routing, JSON envelopes, middleware
internal/config          LLM config read/write/test
internal/storage         safe path handling, atomic file writes, JSON helpers
internal/sources         source upload, metadata, deletion
internal/jobs            persisted job state
internal/ingest          source-to-wiki pipeline
internal/wiki            page CRUD, index/log helpers
internal/search          simple text search over wiki pages
internal/graph           wikilink graph extraction
internal/chat            wiki-grounded Q&A
internal/llm             provider-neutral LLM interface
```

The API layer must not expose filesystem paths directly. It returns IDs, slugs, timestamps, and API resource URLs.

## Storage Layout

Default `DATA_DIR` is `/data`.

```text
/data/
  config/
    llm.json
  raw/
    sources/
      {source_id}/
        original.md
        meta.json
  wiki/
    pages/
      {slug}.md
    index.md
    overview.md
    log.md
  jobs/
    {job_id}.json
```

All writes should be atomic: write to a temporary file, then rename.

IDs:

- `source_id`: generated stable ID, for example `src_20260423_153000_ab12`.
- `job_id`: generated stable ID, for example `job_20260423_153001_cd34`.
- `slug`: lowercase kebab-case page identifier.

Path safety rules:

- Reject `..`, absolute paths, backslashes, empty path segments, and hidden path traversal.
- Slugs may contain only lowercase letters, numbers, and hyphens.
- Uploaded file names are metadata only; storage path is based on `source_id`.

## Data Contracts

### LLM Config

The first backend implementation should support an OpenAI-compatible chat API shape because it works for OpenAI and many gateway providers.

```json
{
  "provider": "openai-compatible",
  "baseUrl": "https://api.openai.com/v1",
  "model": "gpt-5-mini",
  "apiKey": "secret"
}
```

`GET /config/llm` must mask secrets:

```json
{
  "data": {
    "provider": "openai-compatible",
    "baseUrl": "https://api.openai.com/v1",
    "model": "gpt-5-mini",
    "apiKeySet": true,
    "apiKeyPreview": "sk-...abcd"
  }
}
```

### Source

```json
{
  "id": "src_20260423_153000_ab12",
  "title": "example",
  "filename": "example.md",
  "contentType": "text/markdown",
  "size": 12034,
  "createdAt": "2026-04-23T15:30:00+08:00",
  "updatedAt": "2026-04-23T15:30:00+08:00",
  "ingestStatus": "pending",
  "lastJobId": "job_20260423_153001_cd34"
}
```

### Job

```json
{
  "id": "job_20260423_153001_cd34",
  "type": "ingest",
  "status": "queued",
  "sourceId": "src_20260423_153000_ab12",
  "createdAt": "2026-04-23T15:30:01+08:00",
  "startedAt": null,
  "finishedAt": null,
  "error": null,
  "outputs": []
}
```

Allowed job statuses:

- `queued`
- `running`
- `succeeded`
- `failed`

### Page

```json
{
  "slug": "example",
  "title": "Example",
  "type": "source",
  "summary": "One-line summary",
  "updatedAt": "2026-04-23T15:31:00+08:00",
  "sources": ["src_20260423_153000_ab12"],
  "links": ["related-topic"]
}
```

Page Markdown should include YAML frontmatter:

```yaml
---
type: source
title: Example
created: 2026-04-23
updated: 2026-04-23
sources:
  - src_20260423_153000_ab12
tags: []
related: []
---
```

## API Standards

All application APIs use `/api/v1`.

Success envelope:

```json
{
  "data": {}
}
```

List envelope:

```json
{
  "data": [],
  "meta": {
    "count": 0
  }
}
```

Error envelope:

```json
{
  "error": {
    "code": "KM_VALIDATION_FAILED",
    "message": "Validation failed",
    "details": {}
  }
}
```

Error code families:

- `KM_VALIDATION_FAILED`
- `KM_NOT_FOUND`
- `KM_CONFLICT`
- `KM_STORAGE_ERROR`
- `KM_LLM_NOT_CONFIGURED`
- `KM_LLM_REQUEST_FAILED`
- `KM_JOB_FAILED`
- `KM_INTERNAL_ERROR`

## API Surface

### App

```text
GET /health
GET /api/v1/app
```

`GET /api/v1/app` returns build/runtime capabilities:

```json
{
  "data": {
    "name": "km-wiki",
    "version": "0.1.0",
    "dataDirReady": true,
    "llmConfigured": false,
    "capabilities": {
      "sourceUpload": true,
      "ingest": true,
      "chat": true,
      "graph": true
    }
  }
}
```

### LLM Config

```text
GET  /api/v1/config/llm
PUT  /api/v1/config/llm
POST /api/v1/config/llm/test
```

`PUT` accepts the full config. If `apiKey` is empty and an existing key is present, preserve the existing key unless `clearApiKey` is true.

### Sources

```text
GET    /api/v1/sources
POST   /api/v1/sources
GET    /api/v1/sources/{id}
DELETE /api/v1/sources/{id}
POST   /api/v1/sources/{id}/ingest
```

`POST /api/v1/sources` accepts `multipart/form-data` with a `file` field. MVP supports `.md` and `.txt`.

`POST /api/v1/sources/{id}/ingest` creates a job and returns immediately:

```json
{
  "data": {
    "jobId": "job_20260423_153001_cd34"
  }
}
```

### Jobs

```text
GET /api/v1/jobs
GET /api/v1/jobs/{id}
```

The MVP can run jobs in-process with goroutines. Job state is persisted so refreshes do not lose status.

### Wiki Pages

```text
GET    /api/v1/pages
POST   /api/v1/pages
GET    /api/v1/pages/{slug}
PUT    /api/v1/pages/{slug}
DELETE /api/v1/pages/{slug}
```

`GET /api/v1/pages/{slug}` returns:

```json
{
  "data": {
    "page": {
      "slug": "example",
      "title": "Example",
      "type": "source",
      "updatedAt": "2026-04-23T15:31:00+08:00",
      "sources": ["src_20260423_153000_ab12"],
      "links": ["related-topic"]
    },
    "content": "# Example\n\n..."
  }
}
```

`PUT` accepts Markdown content and optional metadata fields. The server validates slug and preserves safe frontmatter.

### Search

```text
GET /api/v1/search?q=keyword&limit=20
```

MVP search is simple text search over wiki page titles and bodies. Return snippets and matched page metadata.

### Graph

```text
GET /api/v1/graph
```

The graph is derived from `[[wikilink]]` references in page bodies.

```json
{
  "data": {
    "nodes": [
      { "id": "example", "label": "Example", "type": "source" }
    ],
    "edges": [
      { "source": "example", "target": "related-topic", "type": "wikilink" }
    ]
  }
}
```

### Chat

```text
POST /api/v1/chat
```

Request:

```json
{
  "message": "What does this wiki say about X?",
  "conversationId": "optional-client-id",
  "maxPages": 6
}
```

Response:

```json
{
  "data": {
    "answer": "Answer based on wiki pages...",
    "references": [
      { "slug": "example", "title": "Example" }
    ]
  }
}
```

If no LLM is configured, return a deterministic fallback answer containing the best matching snippets and references.

## Ingest Design

The ingest pipeline should be conservative and observable.

Steps:

1. Load source metadata and content.
2. Read existing `wiki/index.md` and `wiki/overview.md` if present.
3. If no LLM is configured, generate a fallback source summary page.
4. If LLM is configured, ask the LLM for a structured `WikiPatch`.
5. Validate every proposed page slug and Markdown payload.
6. Write pages atomically.
7. Update `index.md`, `overview.md`, and append `log.md`.
8. Mark job as succeeded or failed.

The backend should prefer a typed patch contract over free-form file blocks.

```json
{
  "pages": [
    {
      "slug": "example",
      "title": "Example",
      "type": "source",
      "content": "# Example\n\n...",
      "sources": ["src_20260423_153000_ab12"],
      "related": []
    }
  ],
  "indexMarkdown": "# Index\n\n...",
  "overviewMarkdown": "# Overview\n\n...",
  "logEntryMarkdown": "## [2026-04-23] ingest | Example\n\n..."
}
```

This differs from `llm_wiki` file blocks because the backend owns validation and write semantics. The LLM proposes content; the server decides what is allowed to hit disk.

Minimum fallback source page:

```markdown
---
type: source
title: Example
created: 2026-04-23
updated: 2026-04-23
sources:
  - src_20260423_153000_ab12
tags: []
related: []
---

# Example

This page was generated without an LLM. It preserves the uploaded source as an initial wiki artifact.

## Source Excerpt

...
```

## Frontend Page Requirements

This design does not implement frontend code. It defines the pages the frontend will need.

### Setup Page

Purpose: configure LLM access.

Required functions:

- View masked current LLM config.
- Enter API key, base URL, and model.
- Test connection.
- Show clear success/failure state.

APIs:

- `GET /api/v1/config/llm`
- `PUT /api/v1/config/llm`
- `POST /api/v1/config/llm/test`

### Sources Page

Purpose: manage raw documents.

Required functions:

- Upload `.md` and `.txt`.
- List sources.
- Open source metadata.
- Trigger ingest.
- Delete source.
- Link to latest ingest job.

APIs:

- `GET /api/v1/sources`
- `POST /api/v1/sources`
- `GET /api/v1/sources/{id}`
- `DELETE /api/v1/sources/{id}`
- `POST /api/v1/sources/{id}/ingest`

### Activity Page

Purpose: inspect ingest progress and failures.

Required functions:

- List jobs newest first.
- View job status, timestamps, outputs, and errors.
- Jump from job outputs to generated pages.

APIs:

- `GET /api/v1/jobs`
- `GET /api/v1/jobs/{id}`

### Wiki Page

Purpose: browse and edit generated knowledge.

Required functions:

- List pages.
- Open page content.
- Create a manual page.
- Edit and save Markdown.
- Delete page.
- Show page source references and wikilinks.

APIs:

- `GET /api/v1/pages`
- `POST /api/v1/pages`
- `GET /api/v1/pages/{slug}`
- `PUT /api/v1/pages/{slug}`
- `DELETE /api/v1/pages/{slug}`

### Search Page

Purpose: find wiki pages quickly.

Required functions:

- Search by keyword.
- Show snippets.
- Open matching page.

API:

- `GET /api/v1/search`

### Chat Page

Purpose: ask questions against the wiki.

Required functions:

- Send a question.
- Show answer.
- Show cited wiki pages.
- Work in fallback snippet mode when no LLM is configured.

API:

- `POST /api/v1/chat`

### Graph Page

Purpose: visualize relationships later without changing backend.

MVP frontend may show a simple table first. The backend should already expose graph-ready data.

API:

- `GET /api/v1/graph`

## Testing Strategy

Backend tests should cover:

- Safe slug and path validation.
- Atomic JSON and Markdown storage helpers.
- LLM config masking and key preservation.
- Source upload validation.
- Ingest fallback path without LLM.
- Ingest patch validation with a fake LLM.
- Page CRUD.
- Search snippets.
- Graph extraction from wikilinks.
- Chat fallback without LLM.

Manual smoke test:

1. Start server with a temporary `DATA_DIR`.
2. Open `/health`.
3. Upload a `.md` source.
4. Trigger ingest.
5. Confirm job succeeds.
6. Confirm a page appears.
7. Search for a term from the source.
8. Ask chat a question and confirm references are returned.

## Implementation Order

1. HTTP API skeleton and JSON envelope.
2. Storage helpers and data directory bootstrap.
3. LLM config API.
4. Source upload/list/get/delete.
5. Page CRUD.
6. Job persistence and ingest fallback.
7. Typed LLM interface and OpenAI-compatible client.
8. LLM ingest patch flow with fake-client tests.
9. Search, graph, and chat fallback.
10. Static web serving remains minimal until frontend implementation starts.

