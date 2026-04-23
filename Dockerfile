# --- Build frontend ---
FROM node:22-alpine AS web-build
WORKDIR /build
COPY web/package.json web/package-lock.json* ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY web/ ./
RUN npm run build

# --- Build server ---
FROM golang:1.23-alpine AS server-build
WORKDIR /build
COPY server/go.mod server/go.sum* ./
RUN go mod download 2>/dev/null || true
COPY server/ ./
RUN CGO_ENABLED=0 go build -o /km-wiki ./cmd/main.go

# --- Runtime ---
FROM alpine:3.20
RUN apk add --no-cache ca-certificates
RUN adduser -D -h /home/app app

COPY --from=server-build /km-wiki /usr/local/bin/km-wiki
COPY --from=web-build /build/dist /srv/public

ENV PUBLIC_DIR=/srv/public

USER app
WORKDIR /data
EXPOSE 3000

ENTRYPOINT ["km-wiki"]
