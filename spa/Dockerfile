# Multi-stage build for scheff-spa.
#
# Stage 1: compile the Go binary against the pinned stdlib + nothing else.
#          The static assets (tokens.css, logo, favicon) and the hello
#          template are //go:embed-ed into the binary, so nothing has to
#          ship alongside it at runtime.
#
# Stage 2: alpine runtime. We use alpine instead of distroless because
#          docker compose healthchecks need a shell utility (wget) to
#          probe /healthz. Alpine is ~7 MB, has wget by default, and
#          drops to a non-root user immediately.

FROM golang:1.26.11-alpine AS builder
WORKDIR /src

# Cache deps first so source-code edits don't invalidate the dep layer.
COPY go.mod go.sum ./
RUN go mod download

# All of spa/ (.dockerignore drops tests and the build files), so a new
# package or source file can't be left out of the image: listing them
# one by one missed R4's runner/ and questions.go. CI builds this image.
COPY . ./

# Strip symbols and disable CGO for a small static binary that runs on
# any glibc-or-musl host.
RUN CGO_ENABLED=0 GOOS=linux \
    go build -ldflags="-s -w" -o /scheff-spa .

# ─── Runtime stage ─────────────────────────────────────────────────────
FROM alpine:3.23
RUN adduser -D -u 1000 scheff
COPY --from=builder /scheff-spa /usr/local/bin/scheff-spa
USER scheff
EXPOSE 8444

# Healthcheck — even though docker compose declares its own, putting the
# probe in the Dockerfile is the security-canonical place per CKV_DOCKER_2
# / trivy DS-0026. It also means anyone running this image standalone
# (without compose) gets liveness reporting for free.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=5 \
    CMD wget -qO- http://127.0.0.1:8444/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/scheff-spa"]
