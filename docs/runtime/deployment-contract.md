# km-wiki Deployment Contract

## Container Requirements

- **Persistent Volume**: `/data` must be mounted to a platform-provided persistent volume (PVC). All sources, pages, jobs, and configuration are stored here.
- **Non-root execution**: Container runs as non-root user `app` (UID 1000).
- **Security context**: Platform must ensure `/data` is writable by the container user. Required Kubernetes `securityContext`:
  ```yaml
  securityContext:
    runAsUser: 1000
    runAsGroup: 1000
    fsGroup: 1000
  ```
- **Readiness**: Service is only ready after `DATA_DIR` bootstrap (directory creation) and job recovery scan complete. Use `GET /health` for readiness probe.
- **Restart recovery**: On container restart, all `queued`/`running` jobs are automatically marked as `failed` with `KM_JOB_INTERRUPTED`. Source and page data persists.

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `PORT` | `3000` | HTTP listen port |
| `DATA_DIR` | `/data` | Data directory root |
| `PUBLIC_DIR` | (empty) | Static frontend assets directory |
| `MAX_UPLOAD_BYTES` | `10485760` | Max upload file size (10 MB) |

## Storage Layout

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

## Health & Readiness

- `GET /health` returns 200 only when:
  - `DATA_DIR` initialized successfully
  - Base directories created
  - Job recovery scan completed
- `GET /api/v1/app` returns application metadata and capabilities.

## Network

- Single port (default 3000)
- No external dependencies required (LLM is optional)
- API available at `/api/v1/*`
- Static frontend at `/` (if `PUBLIC_DIR` is set)
