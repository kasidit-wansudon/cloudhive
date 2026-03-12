# =============================================================================
# Stage 1: Build
# =============================================================================
FROM golang:1.22-alpine AS builder

# Install build dependencies
RUN apk add --no-cache git ca-certificates tzdata

# Set working directory
WORKDIR /app

# Copy dependency manifests first for layer caching
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download && go mod verify

# Copy source code
COPY . .

# Build the API binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-w -s -X main.version=$(git describe --tags --always --dirty 2>/dev/null || echo dev) \
    -X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    -trimpath \
    -o /app/bin/cloudhive ./cmd/api

# Build the worker binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-w -s" \
    -trimpath \
    -o /app/bin/cloudhive-worker ./cmd/worker

# Build the migrate binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-w -s" \
    -trimpath \
    -o /app/bin/cloudhive-migrate ./cmd/migrate

# =============================================================================
# Stage 2: Runtime
# =============================================================================
FROM alpine:3.19

# Install runtime dependencies
RUN apk add --no-cache ca-certificates tzdata curl \
    && addgroup -S cloudhive \
    && adduser -S -G cloudhive -h /home/cloudhive -s /sbin/nologin cloudhive

# Copy timezone data from builder
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo

# Copy binaries from builder
COPY --from=builder /app/bin/cloudhive /usr/local/bin/cloudhive
COPY --from=builder /app/bin/cloudhive-worker /usr/local/bin/cloudhive-worker
COPY --from=builder /app/bin/cloudhive-migrate /usr/local/bin/cloudhive-migrate

# Copy migrations
COPY --from=builder /app/migrations /migrations

# Set ownership
RUN chown -R cloudhive:cloudhive /usr/local/bin/cloudhive* /migrations

# Switch to non-root user
USER cloudhive

# Expose API port
EXPOSE 8080

# Health check
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:8080/health || exit 1

# Default entrypoint runs the API server
ENTRYPOINT ["cloudhive"]
