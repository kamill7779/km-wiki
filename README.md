# km-wiki

云知识库应用。参考 llm-wiki 核心思想，自研。

上传文档 → LLM 分析 → 生成结构化 Wiki → 对话查询。

运行在 cloud.kmsoft.top 平台的用户容器中。

## Quick Start

### Docker

```bash
docker build -t km-wiki:local .
docker run --rm -d --name km-wiki -p 3000:3000 \
  -v "$(pwd)/tmp-data:/data" \
  -e DATA_DIR=/data \
  -e PUBLIC_DIR=/srv/public \
  -e PORT=3000 \
  km-wiki:local
```

### Local Development (Go 1.23+)

```bash
cd server
DATA_DIR=./tmp-data PORT=3000 go run ./cmd/main.go
```

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `PORT` | `3000` | HTTP listen port |
| `DATA_DIR` | `/data` | Data directory root |
| `PUBLIC_DIR` | (empty) | Static frontend assets |
| `MAX_UPLOAD_BYTES` | `10485760` | Max upload size |

## API Documentation

- OpenAPI spec: [`docs/api/openapi.yaml`](docs/api/openapi.yaml)
- Deployment contract: [`docs/runtime/deployment-contract.md`](docs/runtime/deployment-contract.md)

## Architecture

```
client → Go HTTP API → DATA_DIR file storage
               |
               → Optional LLM Provider (OpenAI-compatible)
```

All endpoints at `/api/v1/*`. Key flows:

1. **Configure** LLM API Key (optional)
2. **Upload** source materials (.md/.txt)
3. **Ingest** into structured Wiki pages
4. **Browse/Edit** wiki pages with revision control
5. **Search** across wiki content
6. **Chat** with wiki (LLM-powered or fallback)
