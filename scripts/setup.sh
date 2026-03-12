#!/usr/bin/env bash
# ==============================================================================
# CloudHive — Development Environment Setup
# ==============================================================================
set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

info()  { echo -e "${GREEN}[INFO]${NC}  $*"; }
warn()  { echo -e "${YELLOW}[WARN]${NC}  $*"; }
fail()  { echo -e "${RED}[FAIL]${NC}  $*"; exit 1; }

# ── Check required dependencies ───────────────────────────────────────────────
info "Checking dependencies..."

command -v go      >/dev/null 2>&1 || fail "Go is not installed. Install from https://go.dev/dl/"
command -v docker  >/dev/null 2>&1 || fail "Docker is not installed. Install from https://docs.docker.com/get-docker/"

GO_VERSION=$(go version | awk '{print $3}' | sed 's/go//')
info "  Go:     ${GO_VERSION}"
info "  Docker: $(docker --version | awk '{print $3}' | tr -d ',')"

if command -v node >/dev/null 2>&1; then
  info "  Node:   $(node --version)"
else
  warn "  Node.js not found — optional, needed for frontend development"
fi

# ── Create .env from template ─────────────────────────────────────────────────
if [ ! -f .env ]; then
  info "Creating .env from .env.example..."
  cp .env.example .env
  info "  Edit .env with your local configuration"
else
  info ".env already exists, skipping"
fi

# ── Start infrastructure services ─────────────────────────────────────────────
info "Starting infrastructure services (postgres, redis, nats, mailhog)..."
docker compose up -d postgres redis nats mailhog

info "Waiting for PostgreSQL to be ready..."
until docker compose exec -T postgres pg_isready -U cloudhive -d cloudhive >/dev/null 2>&1; do
  sleep 1
done
info "  PostgreSQL is ready"

# ── Run database migrations ───────────────────────────────────────────────────
info "Running database migrations..."
if command -v migrate >/dev/null 2>&1; then
  migrate -path migrations -database "postgres://cloudhive:cloudhive_secret@localhost:5432/cloudhive?sslmode=disable" up
else
  warn "golang-migrate not found, installing..."
  go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
  migrate -path migrations -database "postgres://cloudhive:cloudhive_secret@localhost:5432/cloudhive?sslmode=disable" up
fi

# ── Done ──────────────────────────────────────────────────────────────────────
echo ""
info "============================================"
info "  CloudHive development environment is ready!"
info "============================================"
info ""
info "  API server:  make run          (http://localhost:8080)"
info "  Full stack:  make docker-up    (all services)"
info "  Mailhog UI:  http://localhost:8025"
info "  NATS monitor: http://localhost:8222"
info ""
