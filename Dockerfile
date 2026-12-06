# syntax=docker/dockerfile:1

# --- Stage 1: build the SPA ---
FROM --platform=$BUILDPLATFORM oven/bun:1.4.5 AS frontend
WORKDIR /app
COPY web/package.json web/bun.lock ./web/
RUN cd web && bun install --frozen-lockfile
COPY web ./web
# vite outputs to ../internal/web/dist; ensure the parent exists.
RUN mkdir -p internal/web && cd web && bun run build

# --- Stage 2: build the static Go binary ---
FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS backend
WORKDIR /app
COPY go.mod go.sum ./
# Copy only what the server build needs (generated code is committed).
COPY cmd ./cmd
COPY internal ./internal
COPY gen ./gen
COPY --from=frontend /app/internal/web/dist ./internal/web/dist
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -tags netgo,osusergo \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /server ./cmd/server
RUN mkdir -p /runtime/data/uploads

# --- Stage 3: minimal runtime (no glibc) ---
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /home/nonroot
COPY --from=backend /server /server
# Docker initializes a new named volume from this directory and its owner.
COPY --from=backend --chown=65532:65532 /runtime/ /home/nonroot/
EXPOSE 8080
USER 65532:65532
# distroless has no curl; the binary probes its own /readyz (DB ping).
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 \
    CMD ["/server", "healthcheck"]
# Provide DB_DRIVER/DB_DSN and JWT_SECRET at runtime. SQLite is ephemeral
# unless its database file is kept on a volume.
ENTRYPOINT ["/server"]
