# km-wiki MVP 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 构建 `km-wiki` 最小可运行后端，使其能在云平台容器中完成 `配置 Key -> 上传资料 -> ingest -> 浏览/编辑 -> 搜索/对话` 的完整闭环。

**Architecture:** 服务端以 Go 标准库 HTTP 为基础，所有业务能力暴露为稳定的 `/api/v1` 契约，数据统一落盘到 `DATA_DIR`。LLM 只是可插拔能力层；未配置 LLM 时系统必须仍然可用，已配置 LLM 时则补齐 Wiki-first ingest 与 Wiki-first chat。

**Tech Stack:** Go 1.23、`net/http`、文件型 JSON/Markdown 存储、OpenAI-compatible HTTP 客户端、同容器静态资源托管。

---

## 工作规则

- 工作目录：`E:\Project\cloud-kmsoft-top\apps\km-wiki`
- 本计划只实现后端与运行契约，不实现前端页面代码。
- 每个任务都遵循 TDD：先写失败测试，再实现，再验证。
- 所有写盘逻辑必须通过统一存储层，禁止 handler 直接操作文件。
- 所有 Wiki 写入共享全局 mutation lock。
- 普通页面和特殊文档保存必须有 revision 冲突检测。
- 每次提交前运行 `gofmt` 和该任务对应的验证命令。
- 所有 `git add` / `git commit` 示例默认在仓库根目录 `apps/km-wiki` 执行；如果前一条命令进入了 `server`，提交前先 `cd ..`。
- 每个任务完成后再继续下一任务，不跨任务堆改动。

## Task 1：HTTP 骨架与启动就绪约束

**Files:**

- Modify: `server/cmd/main.go`
- Create: `server/internal/httpapi/server.go`
- Create: `server/internal/httpapi/response.go`
- Create: `server/internal/httpapi/server_test.go`
- Create: `server/internal/httpapi/response_test.go`

**Step 1：先写失败测试**

覆盖：

- `GET /health` 返回 200。
- `GET /api/v1/app` 返回 `name/version/dataDirReady/capabilities`。
- 如果启动前 `DATA_DIR` 初始化失败，`main` 或 server factory 返回错误。

建议测试断言：

```go
type appInfo struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	DataDirReady bool   `json:"dataDirReady"`
}
```

**Step 2：运行测试确认失败**

Run:

```powershell
cd server
go test ./internal/httpapi -run "Health|App"
```

Expected：FAIL，因为 server/response 还不存在。

**Step 3：实现最小 HTTP 基础设施**

实现：

- `WriteJSON`
- `WriteList`
- `WriteError`
- `Server` 结构体
- `GET /health`
- `GET /api/v1/app`
- `main.go` 读取 `PORT`、`DATA_DIR`、`PUBLIC_DIR`

要求：

- 只有在依赖初始化成功后才开始监听。
- `/health` 不能在未初始化成功时假装健康。

**Step 4：补充 capability 字段**

`GET /api/v1/app` 至少返回：

```json
{
  "data": {
    "name": "km-wiki",
    "version": "0.1.0",
    "dataDirReady": true,
    "capabilities": {
      "sourceUpload": true,
      "ingest": true,
      "chat": true,
      "graph": true
    }
  }
}
```

**Step 5：验证并提交**

Run:

```powershell
cd server
gofmt -w cmd/main.go internal/httpapi
go test ./internal/httpapi
cd ..
git add server/cmd/main.go server/internal/httpapi
git commit -m "feat: add HTTP API skeleton and readiness checks"
```

Expected：PASS。

## Task 2：存储层、原子写与 Wiki 写锁

**Files:**

- Create: `server/internal/storage/storage.go`
- Create: `server/internal/storage/storage_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

测试点：

- `New(dataDir)` 创建 `config/raw/sources/wiki/pages/jobs`
- `ValidateSlug` 拒绝非法 slug
- `ResolveRelativePath` 拒绝 `..`、绝对路径、反斜杠
- `WriteJSONAtomic` / `WriteTextAtomic` 成功
- `WithWikiMutationLock` 串行执行

建议非法 slug 集合：

```go
invalid := []string{"", "A", "../x", "a/b", "a_b", ".hidden", "a\\b"}
```

**Step 2：运行测试确认失败**

Run:

```powershell
cd server
go test ./internal/storage
```

Expected：FAIL。

**Step 3：实现存储层**

实现：

- `type Store struct`
- `func New(dataDir string) (*Store, error)`
- `func (s *Store) DataDir() string`
- `func ValidateSlug(slug string) error`
- `func (s *Store) ReadText(rel string) (string, error)`
- `func (s *Store) WriteTextAtomic(rel string, content string) error`
- `func (s *Store) ReadJSON(rel string, dst any) error`
- `func (s *Store) WriteJSONAtomic(rel string, v any) error`
- `func (s *Store) WithWikiMutationLock(fn func() error) error`

**Step 4：实现 staged write 能力**

为后续 patch 提前补一个能力：

- 创建临时目录
- 在临时目录写入目标文件
- 校验完成后再提交到正式目录

第一版可以只暴露辅助函数，不急着被业务层调用。

**Step 5：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/storage internal/httpapi
go test ./internal/storage ./internal/httpapi
cd ..
git add server/internal/storage server/internal/httpapi
git commit -m "feat: add storage layer and wiki mutation lock"
```

Expected：PASS。

## Task 3：LLM 配置 API 与真实连通性测试

**Files:**

- Create: `server/internal/config/config.go`
- Create: `server/internal/config/config_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

测试点：

- 空配置读取时返回默认值与 `apiKeySet=false`
- 保存配置后落盘 `config/llm.json`
- 读取结果永不返回原始 API Key
- 空 `apiKey` 更新时保留已有 key
- `clearApiKey=true` 时清空 key

**Step 2：补 HTTP 层失败测试**

覆盖：

- `GET /api/v1/config/llm`
- `PUT /api/v1/config/llm`
- `POST /api/v1/config/llm/test`

其中 `/test` 必须通过可注入 fake client 或 `httptest.Server` 做“真实最小请求”，不能只是本地字段校验。

**Step 3：运行失败测试**

Run:

```powershell
cd server
go test ./internal/config ./internal/httpapi -run "Config|LLM"
```

Expected：FAIL。

**Step 4：实现配置服务**

字段：

```go
type LLMConfig struct {
	Provider    string `json:"provider"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	APIKey      string `json:"apiKey,omitempty"`
	ClearAPIKey bool   `json:"clearApiKey,omitempty"`
}
```

约束：

- `provider` 第一版只允许 `openai-compatible`
- `baseUrl` 必须是 `http://` 或 `https://`
- 预览值只显示前 3 位和后 4 位

**Step 5：实现 HTTP handler**

Routes:

```text
GET  /api/v1/config/llm
PUT  /api/v1/config/llm
POST /api/v1/config/llm/test
```

`/test` 发送最小消息：

```text
Reply with exactly: ok
```

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/config internal/httpapi
go test ./internal/config ./internal/httpapi
go test ./...
cd ..
git add server/internal/config server/internal/httpapi
git commit -m "feat: add LLM config API and real connection test"
```

## Task 4：Source 上传、列表与安全删除

**Files:**

- Create: `server/internal/sources/sources.go`
- Create: `server/internal/sources/sources_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

覆盖：

- 创建 source
- 仅支持 `.md/.markdown/.txt`
- 空文件拒绝
- 超过 `MAX_UPLOAD_BYTES` 拒绝
- 列表支持 `limit/cursor/sort`
- 未 ingest 的 source 可删除
- 已 ingest 或被页面引用的 source 删除返回 `409`

**Step 2：写 HTTP 上传失败测试**

使用 `multipart.NewWriter` 覆盖：

- `POST /api/v1/sources`
- `GET /api/v1/sources`
- `GET /api/v1/sources/{id}`
- `DELETE /api/v1/sources/{id}`

**Step 3：运行测试确认失败**

Run:

```powershell
cd server
go test ./internal/sources ./internal/httpapi -run "Source|Upload"
```

Expected：FAIL。

**Step 4：实现 Source 服务**

目录结构：

```text
raw/sources/{source_id}/original.md
raw/sources/{source_id}/meta.json
```

要求：

- `.txt` 也以文本形式保存到 `original.md`
- 标题默认由文件名推导
- `http.MaxBytesReader` 强制大小上限
- 默认上限通过环境变量 `MAX_UPLOAD_BYTES` 配置

**Step 5：实现 HTTP handler**

Routes:

```text
GET    /api/v1/sources
POST   /api/v1/sources
GET    /api/v1/sources/{id}
DELETE /api/v1/sources/{id}
```

删除规则：

- 若 `ingestStatus != pending` 或任一页面 `sources` 引用该 source，则返回 `409 KM_CONFLICT`

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/sources internal/httpapi
go test ./internal/sources ./internal/httpapi
go test ./...
cd ..
git add server/internal/sources server/internal/httpapi
git commit -m "feat: add source upload and safe delete API"
```

## Task 5：普通页面 API、特殊文档 API 与 revision 冲突控制

**Files:**

- Create: `server/internal/wiki/wiki.go`
- Create: `server/internal/wiki/wiki_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

普通页面：

- 新建页面
- 列表页面
- `GET /api/v1/pages` 支持 `limit/cursor/sort`
- 读取页面
- revision 正确时更新成功
- revision 过期时返回 `409`
- 删除页面
- 提取标题与 wikilinks

特殊文档：

- 读取 `index`
- 读取 `overview`
- 读取 `log`
- 更新 `index/overview` 需要 revision
- 更新 `log` 返回冲突或方法不允许

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/wiki ./internal/httpapi -run "Page|Special|Revision"
```

Expected：FAIL。

**Step 3：实现 Wiki 服务**

目录：

```text
wiki/pages/{slug}.md
wiki/index.md
wiki/overview.md
wiki/log.md
```

revision 建议实现：

- 第一版直接用内容哈希或递增版本号
- 读接口返回 revision
- 写接口要求客户端回传 revision

**Step 4：实现普通页面与特殊文档接口**

Routes:

```text
GET    /api/v1/pages
POST   /api/v1/pages
GET    /api/v1/pages/{slug}
PUT    /api/v1/pages/{slug}
DELETE /api/v1/pages/{slug}
GET    /api/v1/wiki/special/{name}
PUT    /api/v1/wiki/special/{name}
```

**Step 5：把 log 设为只读**

`PUT /api/v1/wiki/special/log` 直接返回错误，不开放手工修改。

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/wiki internal/httpapi
go test ./internal/wiki ./internal/httpapi
go test ./...
cd ..
git add server/internal/wiki server/internal/httpapi
git commit -m "feat: add wiki pages, special docs, and revision checks"
```

## Task 6：Job 服务与启动恢复

**Files:**

- Create: `server/internal/jobs/jobs.go`
- Create: `server/internal/jobs/jobs_test.go`
- Modify: `server/cmd/main.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

覆盖：

- 创建 job
- 状态变更为 `running/succeeded/failed`
- `warnings`、`result.pages`、`error.code/message/details`
- 按 `status/limit/cursor` 列表
- 启动恢复时把 `queued/running` 标成 `failed + KM_JOB_INTERRUPTED`

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/jobs -run "Job|Recover"
```

Expected：FAIL。

**Step 3：实现 Job 服务**

字段至少包括：

```go
type JobError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type JobResultPage struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Op    string `json:"op"`
}
```

**Step 4：实现启动恢复**

在 `main.go` 启动阶段：

- 先初始化 storage
- 再加载 job 服务
- 扫描并修复中断 job
- 最后才启动 HTTP server

**Step 5：实现 HTTP 查询接口**

Routes:

```text
GET /api/v1/jobs
GET /api/v1/jobs/{id}
```

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w cmd/main.go internal/jobs internal/httpapi
go test ./internal/jobs ./internal/httpapi
go test ./...
cd ..
git add server/cmd/main.go server/internal/jobs server/internal/httpapi
git commit -m "feat: add job persistence and startup recovery"
```

## Task 7：Fallback ingest、重复触发冲突与 overview 更新

**Files:**

- Create: `server/internal/ingest/ingest.go`
- Create: `server/internal/ingest/ingest_test.go`
- Modify: `server/internal/sources/sources.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

覆盖：

- 无 LLM 时 ingest 成功
- 生成 source summary 页
- 更新 `index.md`
- 更新 `overview.md`
- 追加 `log.md`
- job `result.pages` 正确
- source `ingestStatus` 正确
- 同一 source 在 `queued|running` 时重复 ingest 返回 `409`

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/ingest ./internal/httpapi -run "Fallback|Ingest|Conflict"
```

Expected：FAIL。

**Step 3：实现 fallback ingest**

最小生成页要求：

```markdown
---
type: source
title: Example
created: 2026-04-23
updated: 2026-04-23
sources:
  - src_...
tags: []
related: []
---

# Example

## Source Excerpt
...
```

**Step 4：在锁内提交特殊文档**

使用 `WithWikiMutationLock` 串行更新：

- 普通页面
- `index.md`
- `overview.md`
- `log.md`

**Step 5：实现 HTTP 路由**

Route:

```text
POST /api/v1/sources/{id}/ingest
```

第一版允许同步执行 job，但 API 契约保持 job 化：

```json
{
  "data": {
    "jobId": "job_..."
  }
}
```

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/ingest internal/sources internal/httpapi
go test ./internal/ingest ./internal/httpapi
go test ./...
cd ..
git add server/internal/ingest server/internal/sources server/internal/httpapi
git commit -m "feat: add fallback ingest and duplicate-ingest guard"
```

## Task 8：搜索与图谱接口

**Files:**

- Create: `server/internal/search/search.go`
- Create: `server/internal/search/search_test.go`
- Create: `server/internal/graph/graph.go`
- Create: `server/internal/graph/graph_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

搜索覆盖：

- 命中标题
- 命中正文
- 返回 snippet 和 score
- 支持 `limit/cursor`
- 空查询返回 `KM_VALIDATION_FAILED`

图谱覆盖：

- 提取现有页面之间的 wikilink
- 不存在的目标第一版可忽略

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/search ./internal/graph ./internal/httpapi -run "Search|Graph"
```

Expected：FAIL。

**Step 3：实现搜索**

第一版算法：

- 标题命中权重大于正文命中
- snippet 截取首个命中附近 160 字符
- 简单排序：`score desc, title asc`

**Step 4：实现图谱**

正则：

```go
var wikilinkRe = regexp.MustCompile(`\[\[([^\]|]+)(?:\|[^\]]+)?\]\]`)
```

**Step 5：实现 HTTP handler**

Routes:

```text
GET /api/v1/search
GET /api/v1/graph
```

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/search internal/graph internal/httpapi
go test ./internal/search ./internal/graph ./internal/httpapi
go test ./...
cd ..
git add server/internal/search server/internal/graph server/internal/httpapi
git commit -m "feat: add search and graph APIs"
```

## Task 9：无 LLM 时的 Wiki-first Chat 降级路径

**Files:**

- Create: `server/internal/chat/chat.go`
- Create: `server/internal/chat/chat_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

覆盖：

- 空消息返回校验错误
- 未配置 LLM 时，从搜索结果生成确定性 fallback 答案
- `references` 正确
- `conversationId` 只作为客户端分组值传入，不要求服务端持久化

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/chat ./internal/httpapi -run "Chat|Fallback"
```

Expected：FAIL。

**Step 3：实现 fallback chat**

输入：

```go
type ChatRequest struct {
	Message        string `json:"message"`
	ConversationID string `json:"conversationId,omitempty"`
	MaxPages       int    `json:"maxPages,omitempty"`
}
```

输出：

```go
type ChatResponse struct {
	Answer     string      `json:"answer"`
	References []Reference `json:"references"`
}
```

**Step 4：上下文选择**

无 LLM 时也要先：

- 搜索普通页面
- 读取 `index.md` 与 `overview.md`
- 再生成 fallback 答案

**Step 5：实现 HTTP 路由**

Route:

```text
POST /api/v1/chat
```

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/chat internal/httpapi
go test ./internal/chat ./internal/httpapi
go test ./...
cd ..
git add server/internal/chat server/internal/httpapi
git commit -m "feat: add fallback wiki chat API"
```

## Task 10：OpenAI-compatible LLM 客户端

**Files:**

- Create: `server/internal/llm/llm.go`
- Create: `server/internal/llm/llm_test.go`
- Modify: `server/internal/config/config.go`

**Step 1：写失败测试**

使用 `httptest.Server` 模拟：

- `POST {baseUrl}/chat/completions`
- 带 `Authorization: Bearer ...`
- 发送 `model`、`messages`
- 成功返回内容
- 非 2xx 返回错误

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/llm
```

Expected：FAIL。

**Step 3：实现接口**

```go
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Client interface {
	Complete(ctx context.Context, messages []Message) (string, error)
}
```

**Step 4：实现 OpenAI-compatible client**

要求：

- 自动 trim base URL 末尾 `/`
- 固定 endpoint：`/chat/completions`
- 默认超时 60 秒
- 不记录原始 API Key 到日志

**Step 5：把 config `/test` 改成真实请求**

复用该 client 发送最小请求，替换 Task 3 中的本地 stub 行为。

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/llm internal/config
go test ./internal/llm ./internal/config
go test ./...
cd ..
git add server/internal/llm server/internal/config
git commit -m "feat: add OpenAI-compatible LLM client"
```

## Task 11：LLM ingest patch、相关页面选择与 staged apply

**Files:**

- Modify: `server/internal/ingest/ingest.go`
- Modify: `server/internal/ingest/ingest_test.go`
- Modify: `server/internal/wiki/wiki.go`
- Modify: `server/internal/storage/storage.go`

**Step 1：写失败测试**

覆盖：

- 已配置 LLM 时，调用 LLM 获取结构化 patch
- patch 允许更新现有页面
- patch 使用 `op=upsert`
- patch 中 `bodyMarkdown` 不带 frontmatter
- 服务端生成最终 frontmatter
- 读取 `source + index + overview + 最多 5 个相关页面`
- patch 校验失败则 job 失败

**Step 2：补 related pages 选择测试**

给出几页现有页面，验证 ingest 前能选出最相关的最多 5 页。

**Step 3：运行失败测试**

Run:

```powershell
cd server
go test ./internal/ingest -run "Patch|Related|LLM"
```

Expected：FAIL。

**Step 4：实现 patch 契约**

```go
type PatchPage struct {
	Op           string   `json:"op"`
	Slug         string   `json:"slug"`
	Title        string   `json:"title"`
	Type         string   `json:"type"`
	BodyMarkdown string   `json:"bodyMarkdown"`
	Sources      []string `json:"sources"`
	Related      []string `json:"related"`
}
```

**Step 5：实现 staged apply**

流程：

1. 校验 patch
2. 生成最终 frontmatter
3. 在临时目录写出普通页面与特殊文档
4. 在 `WithWikiMutationLock` 内一次提交

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/ingest internal/wiki internal/storage
go test ./internal/ingest
go test ./...
cd ..
git add server/internal/ingest server/internal/wiki server/internal/storage
git commit -m "feat: add LLM ingest patch with staged apply"
```

## Task 12：已配置 LLM 时的 Wiki-backed Chat

**Files:**

- Modify: `server/internal/chat/chat.go`
- Modify: `server/internal/chat/chat_test.go`
- Modify: `server/internal/httpapi/server.go`

**Step 1：写失败测试**

覆盖：

- 已配置 LLM 时，chat 会读取 `index.md`、`overview.md` 和命中的普通页面
- 会调用 LLM client
- 返回 `answer + references`
- 未配置 LLM 时仍走 fallback
- `maxPages` 默认 6，最大 10

**Step 2：运行失败测试**

Run:

```powershell
cd server
go test ./internal/chat ./internal/httpapi -run "Chat|LLM"
```

Expected：FAIL。

**Step 3：实现上下文构造**

上下文最少包括：

- 用户问题
- `index.md`
- `overview.md`
- Top N 普通页面标题与内容

**Step 4：实现 LLM chat**

提示词要求：

- 明确只能依据给定 Wiki 内容作答
- 如果上下文不足，直接说明
- 必须输出可关联到 `references` 的回答

**Step 5：保持响应契约稳定**

无论 fallback 还是 LLM，都返回：

```json
{
  "data": {
    "answer": "...",
    "references": []
  }
}
```

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w internal/chat internal/httpapi
go test ./internal/chat ./internal/httpapi
go test ./...
cd ..
git add server/internal/chat server/internal/httpapi
git commit -m "feat: add LLM-backed wiki chat"
```

## Task 13：强 API 文档、结构化日志与优雅退出

**Files:**

- Create: `docs/api/openapi.yaml`
- Create: `docs/runtime/deployment-contract.md`
- Modify: `server/cmd/main.go`
- Modify: `server/internal/httpapi/server.go`
- Modify: `README.md`

**Step 1：写失败测试**

至少覆盖：

- 请求日志 middleware 会记录 method/path/status/latency
- 日志中不出现原始 API Key
- 优雅退出时 HTTP server 能在超时内关闭

**Step 2：实现 OpenAPI 文档**

要求：

- 写出所有 query params
- 写出成功 envelope 与错误 envelope
- 写出列表 `meta.nextCursor`
- 写出主要响应 schema
- 至少覆盖以下路径：
  - `/api/v1/app`
  - `/api/v1/config/llm`
  - `/api/v1/sources`
  - `/api/v1/jobs`
  - `/api/v1/pages`
  - `/api/v1/wiki/special/{name}`
  - `/api/v1/search`
  - `/api/v1/graph`
  - `/api/v1/chat`

**Step 3：实现部署契约文档**

`docs/runtime/deployment-contract.md` 至少写清：

- `/data` 必须是持久卷
- 非 root 运行
- `securityContext` 需要保证 `/data` 可写
- readiness 依赖 storage bootstrap
- 重启后 jobs 恢复语义

**Step 4：实现日志与优雅退出**

要求：

- stdout 结构化日志
- 禁止打印原始 API Key
- 处理 `SIGTERM`
- shutdown timeout 明确

**Step 5：更新 README**

加入：

- 本地运行命令
- 关键环境变量
- API 文档位置
- 部署契约位置

**Step 6：验证并提交**

Run:

```powershell
cd server
gofmt -w cmd/main.go internal/httpapi
go test ./internal/httpapi
go test ./...
cd ..
git add docs/api/openapi.yaml docs/runtime/deployment-contract.md README.md server/cmd/main.go server/internal/httpapi
git commit -m "docs: add API and deployment contracts"
```

## Task 14：静态资源托管、镜像可复现构建与容器冒烟

**Files:**

- Modify: `server/internal/httpapi/server.go`
- Modify: `server/internal/httpapi/server_test.go`
- Modify: `Dockerfile`
- Modify: `web/package.json`
- Create or Modify: `web/package-lock.json`
- Modify: `README.md`
- Create: `server/internal/httpapi/e2e_test.go`

**Step 1：写失败测试**

覆盖：

- `GET /` 可返回静态首页
- 非 API 路由 fallback 到 `index.html`
- 不存在的 API 返回 JSON 404

**Step 2：解决可复现前端构建**

必须二选一，但结果必须可复现：

- 保留 `npm ci`，补齐 `web/package-lock.json`
- 或显式修改 Dockerfile 与构建流程，但最终要能稳定重建

第一版推荐补 lockfile。

**Step 3：实现静态资源托管**

规则：

- `/api/*` 始终由后端处理
- `/health` 单独保留
- 有 `PUBLIC_DIR` 时托管 SPA
- 没有 `PUBLIC_DIR` 时 `/` 可以返回后端运行提示

**Step 4：运行容器构建冒烟**

Run:

```powershell
docker build -t km-wiki:local .
docker run --rm -d --name km-wiki-smoke -p 3000:3000 -v "${PWD}\\tmp-data:/data" -e DATA_DIR=/data -e PUBLIC_DIR=/srv/public -e PORT=3000 km-wiki:local
```

然后验证：

```powershell
Invoke-RestMethod http://localhost:3000/health
Invoke-RestMethod http://localhost:3000/api/v1/app
```

**Step 5：验证持久化重启**

在容器内完成一次：

- 上传 source
- ingest
- 查看 page

然后：

```powershell
docker restart km-wiki-smoke
```

重启后再次确认：

- source 还在
- page 还在
- jobs 可见

最后清理：

```powershell
docker rm -f km-wiki-smoke
```

**Step 6：验证并提交**

Run:

```powershell
cd server
go test ./internal/httpapi
go test ./...
cd ..
git add Dockerfile README.md web/package.json web/package-lock.json server/internal/httpapi
git commit -m "feat: add static serving and container smoke coverage"
```

## 完成前总验证

在声称计划可执行或实现完成前，必须运行：

```powershell
cd server
go test ./...
cd ..
```

以及容器冒烟：

```powershell
docker build -t km-wiki:local .
docker run --rm -d --name km-wiki-final -p 3000:3000 -v "${PWD}\\tmp-data-final:/data" -e DATA_DIR=/data -e PUBLIC_DIR=/srv/public -e PORT=3000 km-wiki:local
Invoke-RestMethod http://localhost:3000/health
Invoke-RestMethod http://localhost:3000/api/v1/app
docker rm -f km-wiki-final
```

最后人工核对：

- `GET` 配置接口不返回原始 API Key
- `jobs` 返回强类型 `result/warnings/error`
- `pages` 与 `wiki/special` 有 revision 保护
- 对同一 source 的重复 ingest 返回 `409`
- 无 LLM 时 ingest/chat 可用
- 有 LLM 时 ingest/chat 都会调用 LLM
- `index/overview/log` 可见
- `/data` 重启后可恢复
- `git status --short` 只包含本次改动

