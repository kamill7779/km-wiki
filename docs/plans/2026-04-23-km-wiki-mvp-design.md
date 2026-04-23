# km-wiki MVP 设计

日期：2026-04-23  
状态：经多 agent 评审后收束版  
仓库：`apps/km-wiki`

## 目标

将 `km-wiki` 构建为一个最小可运行、API 优先、单租户的 Web 单体应用。

第一版必须打通如下闭环：

1. 配置 LLM API Key。
2. 上传原始资料。
3. 将资料摄入为持久化 Markdown Wiki。
4. 通过稳定 HTTP API 浏览、编辑、搜索和对话。
5. 以云平台容器方式运行，并满足重启恢复与持久化要求。

这里的“Web 控制”不是把前端做重，而是把后端契约做强。未来 Web、移动端、自动化客户端都应复用同一套 `/api/v1` 接口。

## 参考理念

`resources/llm_wiki` 提供的是产品思想，不是实现模板。

本项目保留的核心思想：

- 原始资料是不可变证据层。
- Wiki 是持续积累、持续维护的知识层。
- `index.md` 是导航层，帮助人类和 LLM 找到相关页面。
- `overview.md` 是高层综合层，用来描述整套知识库当前覆盖范围。
- `log.md` 是演化层，记录每次 ingest 和关键维护动作。
- 对话优先基于 Wiki 回答，而不是每次只从原始资料重新拼接答案。

本项目刻意不照搬的内容：

- Tauri 或本地桌面文件系统耦合。
- 复杂前端 store 架构。
- Embedding、外部搜索、复杂图谱分析、review queue、批处理队列。
- 过早引入数据库、消息队列、对象存储。

## 范围

本期包含：

- Go HTTP 服务。
- 同一进程托管静态 Web 资源。
- 基于 `DATA_DIR` 的单租户文件持久化。
- LLM 配置 API，支持 Key 输入、脱敏读取、连通性测试。
- 资料上传、列表、读取和受限删除。
- Ingest 任务创建、轮询和重启恢复。
- Wiki 普通页面 CRUD。
- 特殊文档 `index.md`、`overview.md`、`log.md` 的 API 可见性。
- 简单搜索。
- 基于 wikilink 的简单图谱接口。
- Wiki-first chat API。
- 无 LLM 时的可用降级路径。
- OpenAPI 文档产物。

本期不包含：

- 用户登录、注册、Session、RBAC、多租户隔离。
- 平台实例生命周期管理。
- 实时 WebSocket 流式传输。
- 向量检索、RAG 基础设施、外部检索代理。
- 协同编辑。
- 计费、限流、审计日志。

认证委托给平台。`km-wiki` 仅管理应用级 LLM Key，不承担用户认证逻辑。

## 云平台运行前提

`km-wiki` 的运行背景不是本地工具，而是云平台中的单容器应用。设计必须显式满足以下前提：

- 单实例对应单租户数据目录。
- `/data` 必须挂载到平台提供的持久化卷。
- 容器使用非 root 运行时，平台必须保证 `/data` 对该 UID/GID 可写。
- 平台部署模板需要提供合适的 `securityContext`，例如 `runAsUser`、`runAsGroup`、`fsGroup`，或者等价的初始化授权策略。
- 服务只有在 `DATA_DIR` 初始化成功后才能宣告就绪。
- 容器重启后，`sources/pages/jobs` 数据必须可恢复。
- 启动时必须扫描未完成 job，并将其标记为中断失败。

这些前提是应用契约的一部分，即使部署模板位于平台仓库，也必须在 `km-wiki` 文档中写清楚。

## 架构

整体形态：

```text
client -> Go HTTP API -> DATA_DIR 文件存储
                 |
                 -> 可选 LLM Provider
```

后端模块建议：

```text
cmd/main.go               启动入口、环境变量、优雅退出
internal/httpapi          路由、JSON envelope、错误处理、日志
internal/storage          安全路径、原子写、写锁、临时目录提交
internal/config           LLM 配置读写与测试
internal/sources          原始资料上传、列表、删除规则
internal/jobs             任务状态持久化与启动恢复
internal/wiki             页面与特殊文档读写、revision 校验
internal/ingest           fallback ingest + LLM ingest patch
internal/search           文本搜索
internal/graph            wikilink 图谱提取
internal/chat             Wiki-first 对话
internal/llm              OpenAI-compatible 抽象客户端
docs/api                  OpenAPI 契约文件
```

架构原则：

- 后端不暴露真实文件路径。
- 所有写操作都通过统一服务层，不能让 handler 直接写盘。
- 普通页面写入、特殊文档写入、ingest patch 应用共用一个全局 wiki mutation lock。
- 手工编辑和 ingest 都必须走 revision 或锁约束，避免双端覆盖。
- LLM 只提出结构化 patch；最终 frontmatter、写盘和校验由服务端负责。

## 存储布局

默认 `DATA_DIR=/data`。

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

存储规则：

- 所有写入必须原子化：先写临时文件，再 rename。
- 多文件提交必须先完成全量校验，再在临时目录构造最终产物，最后在锁内一次提交。
- `slug` 只允许小写字母、数字和连字符。
- 禁止绝对路径、`..`、反斜杠、隐藏遍历。
- 上传文件名仅作为元数据，不参与最终存储路径。

## 核心标识

- `source_id`：如 `src_20260423_153000_ab12`
- `job_id`：如 `job_20260423_153001_cd34`
- `slug`：如 `renewable-energy`
- `revision`：页面或特殊文档的并发控制版本号，可使用递增整数或内容哈希

## 数据契约

### LLM 配置

第一版只支持 OpenAI-compatible 契约。

写入请求：

```json
{
  "provider": "openai-compatible",
  "baseUrl": "https://api.openai.com/v1",
  "model": "gpt-5-mini",
  "apiKey": "secret"
}
```

读取响应必须脱敏：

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

### 资料（Source）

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

删除语义：

- 未 ingest、未被页面引用的 source 可以删除。
- 已 ingest 或已被任意页面引用的 source，`DELETE` 返回 `409 KM_CONFLICT`。
- MVP 不自动级联删除 Wiki 页面。

### 任务（Job）

Job 必须是强类型对象，不能只暴露模糊 `outputs`。

```json
{
  "id": "job_20260423_153001_cd34",
  "type": "ingest",
  "status": "running",
  "sourceId": "src_20260423_153000_ab12",
  "createdAt": "2026-04-23T15:30:01+08:00",
  "updatedAt": "2026-04-23T15:30:10+08:00",
  "startedAt": "2026-04-23T15:30:02+08:00",
  "finishedAt": null,
  "warnings": [],
  "result": {
    "pages": [
      { "slug": "example", "title": "Example", "op": "upsert" }
    ],
    "specialDocs": ["index", "overview", "log"]
  },
  "error": null
}
```

错误对象：

```json
{
  "code": "KM_JOB_INTERRUPTED",
  "message": "Job interrupted by process restart",
  "details": {
    "phase": "apply-patch"
  }
}
```

状态集合：

- `queued`
- `running`
- `succeeded`
- `failed`

### 页面（Page）

```json
{
  "slug": "example",
  "title": "Example",
  "type": "source",
  "summary": "One-line summary",
  "updatedAt": "2026-04-23T15:31:00+08:00",
  "revision": 3,
  "sources": ["src_20260423_153000_ab12"],
  "links": ["related-topic"]
}
```

页面保存必须带 revision：

```json
{
  "content": "# Example\n\nBody",
  "revision": 3
}
```

如果服务端 revision 不匹配，返回 `409 KM_CONFLICT`。

### 特殊文档（Special Wiki Doc）

用于直接查看和管理 `index.md`、`overview.md`、`log.md`。

```json
{
  "name": "index",
  "title": "Wiki Index",
  "updatedAt": "2026-04-23T15:31:00+08:00",
  "revision": 5,
  "readonly": false,
  "content": "# Wiki Index\n\n..."
}
```

规则：

- `index`：可读，可人工编辑。
- `overview`：可读，可人工编辑。
- `log`：可读，默认只追加、只读。

### WikiPatch

LLM 不直接生成“带 frontmatter 的最终文件”，而是生成服务端可校验的结构化 patch。

```json
{
  "pages": [
    {
      "op": "upsert",
      "slug": "example",
      "title": "Example",
      "type": "source",
      "bodyMarkdown": "# Example\n\n...",
      "sources": ["src_20260423_153000_ab12"],
      "related": []
    }
  ],
  "indexMarkdown": "# Wiki Index\n\n...",
  "overviewMarkdown": "# Wiki Overview\n\n...",
  "logEntryMarkdown": "## [2026-04-23] ingest | Example\n\n..."
}
```

规则：

- `op` 第一版只允许 `upsert`。
- `bodyMarkdown` 只包含正文，不包含 frontmatter。
- frontmatter 始终由服务端根据结构化字段生成。
- patch 必须在服务端完成 slug、sources、type、空内容、冲突、目标文件集合的校验。

## API 规范

所有业务接口都位于 `/api/v1`。

成功 envelope：

```json
{
  "data": {}
}
```

列表 envelope：

```json
{
  "data": [],
  "meta": {
    "count": 0,
    "nextCursor": null
  }
}
```

错误 envelope：

```json
{
  "error": {
    "code": "KM_VALIDATION_FAILED",
    "message": "Validation failed",
    "details": {}
  }
}
```

### 列表查询约定

所有列表接口统一支持：

- `limit`
- `cursor`
- `sort`

其中：

- 默认 `limit=20`
- 最大 `limit=100`
- `meta.nextCursor` 为空表示到尾部

MVP 可以先用简单游标实现，但契约必须先定下来。

### 错误码族

- `KM_VALIDATION_FAILED`
- `KM_NOT_FOUND`
- `KM_CONFLICT`
- `KM_WIKI_BUSY`
- `KM_STORAGE_ERROR`
- `KM_LLM_NOT_CONFIGURED`
- `KM_LLM_REQUEST_FAILED`
- `KM_JOB_FAILED`
- `KM_JOB_INTERRUPTED`
- `KM_INTERNAL_ERROR`

### 并发与写入约定

- 对同一 source，如果已有 `queued|running` ingest job，再次触发 ingest 返回 `409 KM_CONFLICT`。
- Wiki 相关写入共用全局 mutation lock。
- 普通页面和特殊文档的人工保存必须带 revision。
- Ingest patch 应用必须“先校验、后 staging、再锁内提交”。

## API 接口

### 应用

```text
GET /health
GET /api/v1/app
```

`/health` 只有在核心依赖可用时返回 200，至少包括：

- `DATA_DIR` 初始化成功
- 基础目录已建立
- 任务恢复扫描已完成

### LLM 配置

```text
GET  /api/v1/config/llm
PUT  /api/v1/config/llm
POST /api/v1/config/llm/test
```

`/test` 必须在配置完整时执行一次真实最小请求，而不是仅做字段校验。

### 资料

```text
GET    /api/v1/sources
POST   /api/v1/sources
GET    /api/v1/sources/{id}
DELETE /api/v1/sources/{id}
POST   /api/v1/sources/{id}/ingest
```

约束：

- 上传使用 `multipart/form-data`。
- 使用 `http.MaxBytesReader` 控制上传上限。
- 支持 `.md`、`.markdown`、`.txt`。
- 预留 MVP+1：`POST /api/v1/sources/text` 供自动化客户端直接提交文本。

### 任务

```text
GET /api/v1/jobs
GET /api/v1/jobs/{id}
```

`GET /api/v1/jobs` 至少支持：

- `status`
- `limit`
- `cursor`

### 普通 Wiki 页面

```text
GET    /api/v1/pages
POST   /api/v1/pages
GET    /api/v1/pages/{slug}
PUT    /api/v1/pages/{slug}
DELETE /api/v1/pages/{slug}
```

### 特殊 Wiki 文档

```text
GET /api/v1/wiki/special/{name}
PUT /api/v1/wiki/special/{name}
```

其中 `{name}` 仅允许：

- `index`
- `overview`
- `log`

规则：

- `log` 的 `PUT` 默认返回 `409 KM_CONFLICT` 或 `405`。
- `index` 与 `overview` 的 `PUT` 需要 revision。

### 搜索

```text
GET /api/v1/search?q=keyword&limit=20&cursor=
```

搜索结果应返回：

- `slug`
- `title`
- `type`
- `snippet`
- `score`

### 图谱

```text
GET /api/v1/graph
```

### 对话

```text
POST /api/v1/chat
```

请求：

```json
{
  "message": "What does this wiki say about X?",
  "conversationId": "client-side-id",
  "maxPages": 6
}
```

说明：

- `conversationId` 第一版只作为客户端分组标识，不承诺服务端持久化会话。
- 如果已配置 LLM，服务端必须先检索 Wiki 页面和特殊文档，再调用 LLM 生成回答。
- 如果未配置 LLM，服务端返回确定性 fallback 摘要。
- 响应必须带 `references`。

## Ingest 设计

Ingest 是本项目最重要的后端行为。

### 触发语义

1. 校验 source 存在。
2. 如果该 source 已有未完成 ingest job，返回 `409 KM_CONFLICT`。
3. 创建 job，并记录状态迁移。

### 读取上下文

服务端需要读取：

- source 正文与元数据
- `index.md`
- `overview.md`
- 最多 5 个相关既有页面

相关页面选择策略可以简单，但必须存在，例如：

- 基于 source 标题词和正文关键词与 page title/body 的文本匹配
- 从 `index.md` 找到最相关条目

这样才能保留 `llm_wiki` 的“增量维护现有知识页”思想，而不是退化成“每个 source 只生成一页”。

### 降级路径

如果未配置 LLM：

- 生成 source summary 页
- 更新 `index.md`
- 更新 `overview.md`
- 追加 `log.md`

系统仍然可用。

### LLM 路径

如果已配置 LLM：

1. 构造结构化 prompt，要求仅返回 `WikiPatch` JSON。
2. 把 source、`index.md`、`overview.md`、相关页面上下文传给模型。
3. 校验 patch。
4. 生成最终 frontmatter。
5. 在临时目录中准备页面与特殊文档。
6. 在全局 mutation lock 内一次提交。
7. 更新 job、source、warnings。

### 启动恢复

应用启动时必须扫描 `jobs/*.json`：

- 将 `queued` 或 `running` job 标记为 `failed`
- 使用 `KM_JOB_INTERRUPTED`
- 回写 source 的 `ingestStatus`

这样前端和运维都能看到“上一轮在重启时中断”。

## 对话设计

对话不是直接面向原始资料，而是面向 Wiki。

### 已配置 LLM

流程：

1. 搜索普通页面。
2. 读取 `index.md` 与 `overview.md`。
3. 选取最多 `maxPages` 个页面作为上下文。
4. 调用 LLM 输出答案。
5. 返回 `answer + references`。

### 未配置 LLM

流程：

1. 搜索普通页面。
2. 拼接最相关片段。
3. 返回确定性答案和引用列表。

## 前端页面需求

此处只定义前端需要的页面和能力，不实现前端。

### 设置页

能力：

- 查看当前脱敏配置
- 输入 base URL / model / API Key
- 测试连通性
- 清理或更新 Key

### 资料页

能力：

- 上传 `.md/.markdown/.txt`
- 查看资料列表与 ingest 状态
- 打开资料元数据
- 触发 ingest
- 删除未被引用的资料

### 活动页

能力：

- 查看 job 列表
- 按状态过滤
- 查看 warnings / error / 产物
- 从 job 跳转到页面

### Wiki 页

能力：

- 浏览普通页面
- 新建页面
- 编辑页面
- 基于 revision 保存
- 删除页面

### Wiki 首页/特殊文档面板

能力：

- 查看 `index`
- 查看 `overview`
- 查看 `log`
- 手工编辑 `index` 与 `overview`
- `log` 只读

### 搜索页

能力：

- 搜索页面
- 显示 snippet
- 跳转到页面

### 对话页

能力：

- 发送问题
- 展示 answer
- 展示 references
- LLM 未配置时显示 fallback 模式提示

### 图谱页

能力：

- 首版只需消费 `GET /api/v1/graph`
- 即使前端先只做列表视图，后端数据契约也必须稳定

## 测试策略

必须覆盖：

- slug/path 校验
- 原子写
- 列表分页与 envelope
- LLM Key 脱敏
- 上传大小限制
- source 删除冲突
- revision 冲突
- fallback ingest
- LLM ingest patch 校验
- 相关页面选择
- startup job recovery
- LLM chat 与 fallback chat
- 特殊文档读写
- 图谱提取

还必须覆盖容器运行验证：

1. `docker build` 成功。
2. `docker run` 成功。
3. `/health` 与 `/api/v1/app` 可访问。
4. `/data` 可写。
5. 完成一次 source upload -> ingest -> pages -> chat。
6. 容器重启后，source/page/job 仍存在。

## 实施顺序

1. HTTP 骨架、健康检查、启动约束
2. 存储层、原子写、mutation lock
3. LLM 配置 API 与真实 test
4. Source API
5. Page API + 特殊文档 API + revision
6. Jobs 与启动恢复
7. Fallback ingest
8. Search + Graph
9. Chat fallback
10. OpenAI-compatible LLM client
11. LLM ingest patch
12. LLM-backed Wiki Chat
13. OpenAPI、日志、优雅退出
14. Docker/运行时/persistence 验证
