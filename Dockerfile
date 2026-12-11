# syntax=docker/dockerfile:1.7
#
# Multi-stage build for openwrt-controller.
#   1. Build the Vue.js frontend SPA
#   2. Build the Go backend (static, CGO disabled)
#   3. Minimal Alpine runtime, non-root user, read-only friendly
#
# Pinned versions are intentional. Bump via PR after reviewing the
# upstream release notes; do not use `latest` / `alpine` rolling tags.

# ── Stage 1: Frontend builder ────────────────────────────────────────────────
FROM node:22.13.0-alpine AS frontend-builder
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ── Stage 2: Go backend builder ──────────────────────────────────────────────
FROM golang:1.26.12-alpine3.24 AS backend-builder
WORKDIR /app
# Allow auto toolchain switch if go.mod requests a newer Go than the
# base image ships with. Pinned in go.mod to a single toolchain version.
ENV GOTOOLCHAIN=auto
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux \
    go build -ldflags="-w -s" \
    -o /out/openwrt-controller \
    ./cmd/openwrt-controller

# ── Stage 3: Runtime image ───────────────────────────────────────────────────
FROM alpine:3.21.3

# Runtime dependencies only. tzdata is needed for correct local-time
# timestamps in the audit log; ca-certificates for outbound HTTPS
# (InfluxDB over TLS, GitHub-style webhooks, etc.); iperf3 and iputils-ping
# for Sentinel's bounded diagnostic probes.
RUN apk add --no-cache ca-certificates tzdata wget iperf3 iputils-ping \
    && addgroup -S -g 10001 app \
    && adduser  -S -u 10001 -G app app

WORKDIR /app

# Copy built assets
COPY --from=backend-builder /out/openwrt-controller /app/openwrt-controller
COPY --from=frontend-builder /app/web/dist           /app/web/dist
COPY devices/agent.sh                                /app/devices/agent.sh

# Ownership: pre-create mount points owned by app:app (uid 10001) so named
# volumes inherit non-root ownership under read_only rootfs.
RUN mkdir -p /app/certs /app/data /etc/openwrt-controller \
    && chown -R app:app /app /etc/openwrt-controller

# Drop privileges. HEALTHCHECK runs as app, server runs as app.
USER app:app

# Expose server port (also documented in docker-compose.yml).
EXPOSE 3000 8443

# Defaults. All secrets MUST be provided at runtime — no defaults for
# DATABASE_URL, JWT_SECRET, INFLUX_TOKEN, etc.
ENV PORT=3000 \
    INFLUX_ORG=openwrthub \
    INFLUX_BUCKET=telemetry

# Liveness probe — process is up and serving the configured HTTP(S) listener.
# The TLS probe deliberately skips certificate validation because it runs
# against loopback; external clients must validate the configured certificate.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD if [ "${REQUIRE_TLS:-false}" = "true" ]; then wget --no-check-certificate -qO- "https://127.0.0.1:${HTTPS_PORT:-8443}/healthz"; else wget -qO- "http://127.0.0.1:${PORT:-3000}/healthz"; fi || exit 1

# Run application
ENTRYPOINT ["/app/openwrt-controller"]
