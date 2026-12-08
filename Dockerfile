# Multi-stage: web → Go (CGO off) → Debian slim runtime (glibc ≥ 2.35 for LanceDB).
FROM node:22-bookworm AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./internal/web/dist
ENV CGO_ENABLED=0
RUN go build -o /out/server ./cmd/server && go build -o /out/ingest ./cmd/ingest

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
  && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=build /out/server /out/ingest /app/
# Pre-built LanceDB index is copied at image build time (do not ingest on the live server).
RUN mkdir -p /app/data/lancedb
COPY data/lancedb/ /app/data/lancedb/
ENV ADDR=:8080 LANCEDB_PATH=/app/data/lancedb
EXPOSE 8080
USER nobody
CMD ["/app/server"]
