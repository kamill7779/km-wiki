# km-wiki MVP Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Build the minimal backend for the single-tenant, API-first `km-wiki` web application.

**Architecture:** The Go server exposes stable `/api/v1` contracts and stores all tenant data under `DATA_DIR`. The first implementation uses standard library HTTP, JSON, multipart upload, and filesystem persistence so the app remains easy to containerize and operate as a web single binary. LLM behavior is behind an interface; the app remains usable through deterministic fallback behavior when no API key is configured.

**Tech Stack:** Go 1.23, standard library `net/http`, file-based JSON/Markdown storage, React/Vite static assets served by the Go server later.

---

## Working Rules

- Work in `E:\Project\cloud-kmsoft-top\apps\km-wiki`.
- Do not implement frontend pages in this plan.
- Use @test-driven-development for each backend behavior.
- Use @systematic-debugging for every failing test or unexpected runtime behavior.
- Use @verification-before-completion before claiming the backend is done.
- Keep commits small and tied to each task.
- Run `gofmt` before every commit that touches Go files.
- Run `go test ./...` before every commit unless the step explicitly says to run a narrower failing test first.

## Task 1: HTTP API Foundation

**Files:**

- Modify: `server/cmd/main.go`
- Create: `server/internal/httpapi/server.go`
- Create: `server/internal/httpapi/response.go`
- Create: `server/internal/httpapi/response_test.go`
- Create: `server/internal/httpapi/server_test.go`

**Step 1: Write failing response envelope tests**

Create `server/internal/httpapi/response_test.go`:

```go
package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteJSONWrapsData(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteJSON(rec, http.StatusCreated, map[string]string{"id": "abc"})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q", got)
	}

	var body map[string]map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["data"]["id"] != "abc" {
		t.Fatalf("data.id = %q", body["data"]["id"])
	}
}

func TestWriteErrorWrapsError(t *testing.T) {
	rec := httptest.NewRecorder()

	WriteError(rec, http.StatusBadRequest, "KM_VALIDATION_FAILED", "bad input", map[string]string{"field": "name"})

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}

	var body struct {
		Error struct {
			Code    string            `json:"code"`
			Message string            `json:"message"`
			Details map[string]string `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "KM_VALIDATION_FAILED" {
		t.Fatalf("code = %q", body.Error.Code)
	}
	if body.Error.Details["field"] != "name" {
		t.Fatalf("details not preserved")
	}
}
```

**Step 2: Write failing server route tests**

Create `server/internal/httpapi/server_test.go`:

```go
package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	srv := NewServer(Config{DataDir: t.TempDir()})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)

	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAppInfo(t *testing.T) {
	srv := NewServer(Config{DataDir: t.TempDir(), Version: "test"})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/app", nil)

	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	var body struct {
		Data struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Name != "km-wiki" || body.Data.Version != "test" {
		t.Fatalf("unexpected app info: %+v", body.Data)
	}
}
```

**Step 3: Run tests to verify failure**

Run:

```powershell
go test ./internal/httpapi -run TestWriteJSONWrapsData
```

Expected: FAIL because `WriteJSON` and package files do not exist.

**Step 4: Implement minimal HTTP foundation**

Implement:

- `WriteJSON(w http.ResponseWriter, status int, data any)`
- `WriteList(w http.ResponseWriter, status int, data any, count int)`
- `WriteError(w http.ResponseWriter, status int, code, message string, details any)`
- `Server` struct with `Handler() http.Handler`
- `GET /health`
- `GET /api/v1/app`
- `main.go` reading `PORT`, `DATA_DIR`, and starting the server.

Use standard library only.

**Step 5: Verify and commit**

Run:

```powershell
gofmt -w cmd/main.go internal/httpapi
go test ./...
git add cmd/main.go internal/httpapi
git commit -m "feat: add km-wiki HTTP API foundation"
```

Expected: PASS.

## Task 2: Filesystem Storage Helpers

**Files:**

- Create: `server/internal/storage/storage.go`
- Create: `server/internal/storage/storage_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing tests for data directory bootstrap**

Create tests for:

- `New(dataDir)` creates `config`, `raw/sources`, `wiki/pages`, and `jobs`.
- Empty `dataDir` is rejected.
- `DataDir()` returns a cleaned absolute path.

Test skeleton:

```go
func TestNewCreatesDirectories(t *testing.T) {
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"config", "raw/sources", "wiki/pages", "jobs"} {
		if _, err := os.Stat(filepath.Join(store.DataDir(), rel)); err != nil {
			t.Fatalf("%s missing: %v", rel, err)
		}
	}
}
```

**Step 2: Write failing tests for slug/path safety**

Test cases:

```go
valid := []string{"example", "example-page-1"}
invalid := []string{"", "Example", "../x", "a/b", "a_b", ".hidden", "a\\b"}
```

Expected valid slugs pass and invalid slugs fail.

**Step 3: Write failing tests for atomic JSON and text writes**

Test:

- `WriteJSONAtomic("config/test.json", value)` then `ReadJSON`.
- `WriteTextAtomic("wiki/pages/example.md", "# Example")` then `ReadText`.
- Unsafe relative paths are rejected.

**Step 4: Run tests to verify failure**

Run:

```powershell
go test ./internal/storage
```

Expected: FAIL because storage package is not implemented.

**Step 5: Implement storage package**

Implement:

- `type Store struct { dataDir string }`
- `func New(dataDir string) (*Store, error)`
- `func (s *Store) DataDir() string`
- `func ValidateSlug(slug string) error`
- `func (s *Store) ReadJSON(rel string, dst any) error`
- `func (s *Store) WriteJSONAtomic(rel string, value any) error`
- `func (s *Store) ReadText(rel string) (string, error)`
- `func (s *Store) WriteTextAtomic(rel string, text string) error`
- safe relative path resolver.

Atomic write rules:

- Ensure parent directory exists.
- Write to `.<base>.tmp-*`.
- Close file.
- Rename to target.

**Step 6: Wire storage into server config**

Modify `httpapi.NewServer` to initialize storage and expose `dataDirReady` from `/api/v1/app`.

**Step 7: Verify and commit**

Run:

```powershell
gofmt -w internal/storage internal/httpapi
go test ./...
git add internal/storage internal/httpapi
git commit -m "feat: add file storage helpers"
```

Expected: PASS.

## Task 3: LLM Config API

**Files:**

- Create: `server/internal/config/config.go`
- Create: `server/internal/config/config_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing config service tests**

Test:

- Missing config returns empty defaults with `APIKeySet=false`.
- Saving config writes `config/llm.json`.
- Reading config masks API key preview.
- Updating with empty `apiKey` preserves existing key.
- Updating with `clearApiKey=true` removes key.

Use this model:

```go
type LLMConfig struct {
	Provider    string `json:"provider"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	APIKey      string `json:"apiKey,omitempty"`
	ClearAPIKey bool   `json:"clearApiKey,omitempty"`
}
```

**Step 2: Write failing HTTP tests**

Add tests for:

- `GET /api/v1/config/llm`
- `PUT /api/v1/config/llm`
- `POST /api/v1/config/llm/test`

For MVP, the test endpoint may only validate config shape and return success when base URL, model, and API key are present. A real remote request is not required in this task.

**Step 3: Run tests to verify failure**

Run:

```powershell
go test ./internal/config ./internal/httpapi -run Config
```

Expected: FAIL because handlers and config service do not exist.

**Step 4: Implement config service**

Implement:

- Default provider: `openai-compatible`.
- Default base URL: `https://api.openai.com/v1`.
- Mask preview as first 3 visible characters, ellipsis, last 4 when key length allows.
- Never return raw API key from read handlers.

**Step 5: Implement HTTP handlers**

Routes:

```text
GET  /api/v1/config/llm
PUT  /api/v1/config/llm
POST /api/v1/config/llm/test
```

Validation:

- Provider must be `openai-compatible`.
- Base URL, if set, must start with `http://` or `https://`.
- Model is required for test.
- API key is required for test.

**Step 6: Verify and commit**

Run:

```powershell
gofmt -w internal/config internal/httpapi
go test ./...
git add internal/config internal/httpapi
git commit -m "feat: add LLM config API"
```

Expected: PASS.

## Task 4: Source Upload and Source CRUD

**Files:**

- Create: `server/internal/sources/sources.go`
- Create: `server/internal/sources/sources_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing source service tests**

Test:

- Create source from filename and content.
- Reject unsupported extensions.
- Reject empty content.
- List sources newest first.
- Get source by ID.
- Delete source by ID.

Source metadata fields:

```go
type Source struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Filename     string `json:"filename"`
	ContentType  string `json:"contentType"`
	Size         int64  `json:"size"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
	IngestStatus string `json:"ingestStatus"`
	LastJobID     string `json:"lastJobId,omitempty"`
}
```

**Step 2: Write failing HTTP upload tests**

Use `multipart.NewWriter` and test:

- `POST /api/v1/sources` returns created source.
- `GET /api/v1/sources` includes it.
- `GET /api/v1/sources/{id}` returns metadata.
- `DELETE /api/v1/sources/{id}` removes it.

**Step 3: Run tests to verify failure**

Run:

```powershell
go test ./internal/sources ./internal/httpapi -run Source
```

Expected: FAIL because source service and handlers do not exist.

**Step 4: Implement source service**

Storage:

```text
raw/sources/{source_id}/original.md
raw/sources/{source_id}/meta.json
```

Rules:

- Preserve original filename in metadata only.
- Normalize title from filename without extension.
- Support `.md`, `.markdown`, `.txt`.
- For `.txt`, store as `original.md` with plain text content.

**Step 5: Implement HTTP handlers**

Routes:

```text
GET    /api/v1/sources
POST   /api/v1/sources
GET    /api/v1/sources/{id}
DELETE /api/v1/sources/{id}
```

**Step 6: Verify and commit**

Run:

```powershell
gofmt -w internal/sources internal/httpapi
go test ./...
git add internal/sources internal/httpapi
git commit -m "feat: add source upload API"
```

Expected: PASS.

## Task 5: Wiki Page CRUD

**Files:**

- Create: `server/internal/wiki/wiki.go`
- Create: `server/internal/wiki/wiki_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing wiki service tests**

Test:

- Create page with slug and Markdown content.
- List pages.
- Read page content.
- Update page content.
- Delete page.
- Extract title from frontmatter or `# Heading`.
- Extract `[[wikilink]]` links.

**Step 2: Write failing HTTP tests**

Test:

- `POST /api/v1/pages`
- `GET /api/v1/pages`
- `GET /api/v1/pages/{slug}`
- `PUT /api/v1/pages/{slug}`
- `DELETE /api/v1/pages/{slug}`

Request shape:

```json
{
  "slug": "example",
  "content": "# Example\n\nBody"
}
```

**Step 3: Run tests to verify failure**

Run:

```powershell
go test ./internal/wiki ./internal/httpapi -run Page
```

Expected: FAIL because wiki service and handlers do not exist.

**Step 4: Implement wiki service**

Storage:

```text
wiki/pages/{slug}.md
wiki/index.md
wiki/overview.md
wiki/log.md
```

Rules:

- Validate slug through `storage.ValidateSlug`.
- Page list reads all `.md` files under `wiki/pages`.
- Do not expose absolute paths.
- Preserve Markdown exactly on update, except optional newline normalization.

**Step 5: Implement HTTP handlers**

Routes:

```text
GET    /api/v1/pages
POST   /api/v1/pages
GET    /api/v1/pages/{slug}
PUT    /api/v1/pages/{slug}
DELETE /api/v1/pages/{slug}
```

**Step 6: Verify and commit**

Run:

```powershell
gofmt -w internal/wiki internal/httpapi
go test ./...
git add internal/wiki internal/httpapi
git commit -m "feat: add wiki page CRUD API"
```

Expected: PASS.

## Task 6: Jobs and Fallback Ingest

**Files:**

- Create: `server/internal/jobs/jobs.go`
- Create: `server/internal/jobs/jobs_test.go`
- Create: `server/internal/ingest/ingest.go`
- Create: `server/internal/ingest/ingest_test.go`
- Modify: `server/internal/sources/sources.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing job service tests**

Test:

- Create job.
- Mark running.
- Mark succeeded with outputs.
- Mark failed with error.
- List jobs newest first.
- Get missing job returns not found.

**Step 2: Write failing fallback ingest tests**

Test:

- Given a source and no LLM config, ingest creates a source summary page.
- Ingest updates `wiki/index.md`.
- Ingest appends `wiki/log.md`.
- Job outputs include generated page slug.
- Source `ingestStatus` becomes `succeeded`.

**Step 3: Write failing HTTP tests**

Test:

- `POST /api/v1/sources/{id}/ingest` returns `jobId`.
- `GET /api/v1/jobs/{id}` returns final status after in-process runner completes.

The first implementation may run ingest synchronously inside the handler after creating the job. Keep the API response shape as job-based so it can become async later without changing clients.

**Step 4: Run tests to verify failure**

Run:

```powershell
go test ./internal/jobs ./internal/ingest ./internal/httpapi -run "Job|Ingest"
```

Expected: FAIL because jobs and ingest are not implemented.

**Step 5: Implement job service**

Storage:

```text
jobs/{job_id}.json
```

Fields:

- `id`
- `type`
- `status`
- `sourceId`
- `createdAt`
- `startedAt`
- `finishedAt`
- `error`
- `outputs`

**Step 6: Implement fallback ingest**

Generated page slug:

- Prefer source title slug.
- If conflict, append `-2`, `-3`, etc.

Generated page content must include frontmatter and source excerpt.

Update `index.md` with at least:

```markdown
# Wiki Index

## Sources

- [[example]] - Generated from example.md
```

Append `log.md` with:

```markdown
## [2026-04-23] ingest | Example

- Source: src_...
- Outputs: example
```

**Step 7: Implement HTTP handlers**

Routes:

```text
POST /api/v1/sources/{id}/ingest
GET  /api/v1/jobs
GET  /api/v1/jobs/{id}
```

**Step 8: Verify and commit**

Run:

```powershell
gofmt -w internal/jobs internal/ingest internal/sources internal/httpapi
go test ./...
git add internal/jobs internal/ingest internal/sources internal/httpapi
git commit -m "feat: add ingest jobs with fallback wiki generation"
```

Expected: PASS.

## Task 7: Search and Graph APIs

**Files:**

- Create: `server/internal/search/search.go`
- Create: `server/internal/search/search_test.go`
- Create: `server/internal/graph/graph.go`
- Create: `server/internal/graph/graph_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing search tests**

Test:

- Query matches page title.
- Query matches page body.
- Results include slug, title, and snippet.
- Empty query returns validation error.
- Limit defaults to 20 and caps at 50.

**Step 2: Write failing graph tests**

Given pages:

```markdown
# A

Links to [[b]] and [[Missing Page]].
```

and:

```markdown
# B
```

Expected:

- Nodes include existing pages.
- Edges include `a -> b`.
- Missing targets may be omitted in MVP.

**Step 3: Write failing HTTP tests**

Test:

- `GET /api/v1/search?q=term`
- `GET /api/v1/graph`

**Step 4: Run tests to verify failure**

Run:

```powershell
go test ./internal/search ./internal/graph ./internal/httpapi -run "Search|Graph"
```

Expected: FAIL because packages and routes do not exist.

**Step 5: Implement search service**

MVP algorithm:

- Lowercase query and content.
- Score title match higher than body match.
- Snippet is 160 characters around first body match.
- Sort by score descending, then title ascending.

**Step 6: Implement graph service**

MVP algorithm:

- Build node list from wiki page metadata.
- Extract wikilinks with regex `\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`.
- Normalize targets to slugs.
- Add edges only to existing pages.

**Step 7: Implement HTTP handlers**

Routes:

```text
GET /api/v1/search
GET /api/v1/graph
```

**Step 8: Verify and commit**

Run:

```powershell
gofmt -w internal/search internal/graph internal/httpapi
go test ./...
git add internal/search internal/graph internal/httpapi
git commit -m "feat: add wiki search and graph APIs"
```

Expected: PASS.

## Task 8: Chat Fallback API

**Files:**

- Create: `server/internal/chat/chat.go`
- Create: `server/internal/chat/chat_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing chat service tests**

Test:

- Chat uses search to select relevant pages.
- Without LLM config, answer includes deterministic fallback text.
- Response includes page references.
- Empty message is rejected.

Expected fallback format:

```text
No LLM is configured. Here are the most relevant wiki excerpts:

1. Example
...
```

**Step 2: Write failing HTTP tests**

Test:

- `POST /api/v1/chat` with message returns answer and references.
- Empty message returns `KM_VALIDATION_FAILED`.

**Step 3: Run tests to verify failure**

Run:

```powershell
go test ./internal/chat ./internal/httpapi -run Chat
```

Expected: FAIL because chat package and route do not exist.

**Step 4: Implement chat fallback service**

Input:

```go
type Request struct {
	Message        string `json:"message"`
	ConversationID string `json:"conversationId,omitempty"`
	MaxPages       int    `json:"maxPages,omitempty"`
}
```

Output:

```go
type Response struct {
	Answer     string      `json:"answer"`
	References []Reference `json:"references"`
}
```

Use search with `maxPages`, default 6, cap 10.

**Step 5: Implement HTTP handler**

Route:

```text
POST /api/v1/chat
```

**Step 6: Verify and commit**

Run:

```powershell
gofmt -w internal/chat internal/httpapi
go test ./...
git add internal/chat internal/httpapi
git commit -m "feat: add wiki-grounded chat fallback"
```

Expected: PASS.

## Task 9: LLM Client Interface and Testable OpenAI-Compatible Client

**Files:**

- Create: `server/internal/llm/llm.go`
- Create: `server/internal/llm/llm_test.go`
- Modify: `server/internal/config/config.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1: Write failing interface tests with httptest**

Create an `httptest.Server` that mimics:

```json
{
  "choices": [
    {
      "message": {
        "content": "hello"
      }
    }
  ]
}
```

Test:

- Client posts to `{baseUrl}/chat/completions`.
- Authorization header is `Bearer <apiKey>`.
- Model and messages are sent.
- Response content is returned.
- Non-2xx response becomes an error.

**Step 2: Run tests to verify failure**

Run:

```powershell
go test ./internal/llm
```

Expected: FAIL because LLM package is not implemented.

**Step 3: Implement LLM interface**

```go
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Client interface {
	Complete(ctx context.Context, messages []Message) (string, error)
}
```

Implement OpenAI-compatible client:

- Base URL trimming handles trailing slash.
- Endpoint path is `/chat/completions`.
- Timeout defaults to 60 seconds.
- Temperature can be fixed at `0.1` for ingest and chat MVP.

**Step 4: Upgrade config test endpoint**

Change `POST /api/v1/config/llm/test` to make a tiny request through the client when config is complete.

Request message:

```text
Reply with exactly: ok
```

For tests, inject a fake or use httptest base URL.

**Step 5: Verify and commit**

Run:

```powershell
gofmt -w internal/llm internal/config internal/httpapi
go test ./...
git add internal/llm internal/config internal/httpapi
git commit -m "feat: add OpenAI-compatible LLM client"
```

Expected: PASS.

## Task 10: LLM-Powered Ingest Patch Flow

**Files:**

- Modify: `server/internal/ingest/ingest.go`
- Modify: `server/internal/ingest/ingest_test.go`
- Modify: `server/internal/llm/llm.go`

**Step 1: Write failing typed patch parser tests**

Test:

- Valid JSON patch creates pages, index, overview, and log entry.
- Invalid JSON falls back to a failed job with useful error.
- Unsafe slug is rejected.
- Empty page content is rejected.

Patch contract:

```go
type WikiPatch struct {
	Pages            []PatchPage `json:"pages"`
	IndexMarkdown    string      `json:"indexMarkdown"`
	OverviewMarkdown string      `json:"overviewMarkdown"`
	LogEntryMarkdown string      `json:"logEntryMarkdown"`
}

type PatchPage struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Type    string   `json:"type"`
	Content string   `json:"content"`
	Sources []string `json:"sources"`
	Related []string `json:"related"`
}
```

**Step 2: Write failing fake LLM ingest test**

Inject a fake LLM client returning a valid JSON patch. Confirm:

- Generated patch page is written.
- `index.md` is replaced.
- `overview.md` is replaced.
- `log.md` is appended.
- Job output includes page slugs.

**Step 3: Run tests to verify failure**

Run:

```powershell
go test ./internal/ingest -run "Patch|LLM"
```

Expected: FAIL because patch flow does not exist.

**Step 4: Implement prompt builder**

Prompt requirements:

- Include source filename, source ID, source content.
- Include current index and overview.
- Require JSON only.
- Require pages to use safe slugs.
- Require frontmatter in page content.
- Require source ID in every page source list.

Keep prompt builder as a pure function with tests for key instructions.

**Step 5: Implement LLM patch flow**

Behavior:

- If config has no API key, use fallback ingest.
- If LLM call fails, mark job failed. Do not silently fallback because the user configured LLM and needs visibility.
- If patch validation fails, mark job failed with `KM_JOB_FAILED`-style error text.
- If patch has no pages, mark failed.

**Step 6: Verify and commit**

Run:

```powershell
gofmt -w internal/ingest internal/llm
go test ./...
git add internal/ingest internal/llm
git commit -m "feat: add LLM wiki patch ingest"
```

Expected: PASS.

## Task 11: Static Asset Serving and Docker Smoke

**Files:**

- Modify: `server/cmd/main.go`
- Modify: `server/internal/httpapi/server.go`
- Modify: `Dockerfile`
- Modify: `README.md`

**Step 1: Write failing static serving test**

Create an `httptest` case:

- Given a temporary public directory with `index.html`.
- `GET /` returns it.
- Unknown non-API route such as `/wiki/example` returns `index.html`.
- Unknown `/api/v1/nope` returns JSON 404.

**Step 2: Run test to verify failure**

Run:

```powershell
go test ./internal/httpapi -run Static
```

Expected: FAIL because static serving is not implemented.

**Step 3: Implement static serving**

Add `PublicDir` to `httpapi.Config`.

Rules:

- API routes keep JSON behavior.
- `/health` stays plain health response.
- If `PUBLIC_DIR` or `/srv/public` exists, serve static files.
- For SPA routes, serve `index.html`.
- If no public directory exists, `/` can return a small text or JSON message saying backend is running.

**Step 4: Update Dockerfile only if needed**

Ensure runtime sets:

```text
DATA_DIR=/data
PUBLIC_DIR=/srv/public
PORT=3000
```

The existing Dockerfile already copies web build to `/srv/public`; keep it if still correct.

**Step 5: Update README run instructions**

Add backend commands:

```powershell
cd apps/km-wiki/server
$env:DATA_DIR="$PWD\.data"
go run ./cmd/main.go
```

Add smoke endpoints:

```text
GET http://localhost:3000/health
GET http://localhost:3000/api/v1/app
```

**Step 6: Verify and commit**

Run:

```powershell
gofmt -w cmd/main.go internal/httpapi
go test ./...
git add cmd/main.go internal/httpapi ..\Dockerfile ..\README.md
git commit -m "feat: serve API and static web assets"
```

Expected: PASS.

## Task 12: End-to-End Backend Smoke Test

**Files:**

- Create: `server/internal/httpapi/e2e_test.go`
- Modify: any package only if the test exposes a real bug.

**Step 1: Write failing e2e test**

Test the API flow using `httptest`:

1. `GET /health`.
2. Upload a Markdown source.
3. Trigger ingest.
4. Fetch job.
5. List pages.
6. Fetch generated page.
7. Search for a source term.
8. Call chat fallback.
9. Fetch graph.

**Step 2: Run test to verify failure or pass**

Run:

```powershell
go test ./internal/httpapi -run TestE2E
```

Expected: It may pass if previous tasks are complete. If it fails, use @systematic-debugging and fix the real issue.

**Step 3: Run full verification**

Run:

```powershell
go test ./...
go run ./cmd/main.go
```

For `go run`, start with:

```powershell
$env:DATA_DIR="$PWD\.data-smoke"
$env:PORT="3000"
go run ./cmd/main.go
```

Then manually check:

```powershell
Invoke-RestMethod http://localhost:3000/health
Invoke-RestMethod http://localhost:3000/api/v1/app
```

Stop the server after verification.

**Step 4: Commit**

Run:

```powershell
git add internal/httpapi
git commit -m "test: add backend e2e smoke coverage"
```

Expected: commit succeeds.

## Completion Checklist

Before calling the implementation complete:

- Run `go test ./...` from `server`.
- Run the manual `/health` and `/api/v1/app` smoke check.
- Confirm no raw API key appears in any GET response.
- Confirm uploaded sources and generated pages are under `DATA_DIR`, not the repo.
- Confirm `git status --short` only shows intended files before final commit.
- Use @verification-before-completion.

