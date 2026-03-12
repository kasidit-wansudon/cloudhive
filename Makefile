# ==============================================================================
# CloudHive Makefile
# ==============================================================================

# ── Variables ─────────────────────────────────────────────────────────────────
GO          := go
BINARY_NAME := cloudhive
VERSION     := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
BUILD_TIME  := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS     := -ldflags="-w -s -X main.version=$(VERSION) -X main.buildTime=$(BUILD_TIME)"
GOFLAGS     := -trimpath
COVERAGE    := coverage.out
MIGRATE_DIR := migrations
DB_DSN      ?= postgres://cloudhive:cloudhive_secret@localhost:5432/cloudhive?sslmode=disable

.PHONY: all build run test test-coverage lint fmt vet docker-build docker-up \
        docker-down migrate-up migrate-down migrate-create generate clean help

# ── Default ───────────────────────────────────────────────────────────────────
all: lint test build

# ── Build ─────────────────────────────────────────────────────────────────────
build: ## Build the API and worker binaries
	@echo "==> Building $(BINARY_NAME) $(VERSION)..."
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) $(LDFLAGS) -o bin/$(BINARY_NAME) ./cmd/api
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) $(LDFLAGS) -o bin/$(BINARY_NAME)-worker ./cmd/worker
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) $(LDFLAGS) -o bin/$(BINARY_NAME)-migrate ./cmd/migrate
	@echo "==> Binaries written to ./bin/"

run: ## Run the API server locally
	$(GO) run ./cmd/api

# ── Testing ───────────────────────────────────────────────────────────────────
test: ## Run all tests
	$(GO) test -race -count=1 ./...

test-coverage: ## Run tests with coverage report
	$(GO) test -race -coverprofile=$(COVERAGE) -covermode=atomic ./...
	$(GO) tool cover -func=$(COVERAGE)
	$(GO) tool cover -html=$(COVERAGE) -o coverage.html
	@echo "==> Coverage report: coverage.html"

# ── Code Quality ──────────────────────────────────────────────────────────────
lint: ## Run golangci-lint
	@which golangci-lint > /dev/null 2>&1 || (echo "Installing golangci-lint..." && go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest)
	golangci-lint run ./...

fmt: ## Format Go source files
	$(GO) fmt ./...
	@echo "==> Source files formatted"

vet: ## Run go vet
	$(GO) vet ./...

# ── Docker ────────────────────────────────────────────────────────────────────
docker-build: ## Build Docker image
	docker build -t $(BINARY_NAME):$(VERSION) -t $(BINARY_NAME):latest .

docker-up: ## Start all containers with docker-compose
	docker compose up -d
	@echo "==> Stack is running. API: http://localhost:8080  Mailhog: http://localhost:8025"

docker-down: ## Stop and remove all containers
	docker compose down -v --remove-orphans

# ── Migrations ────────────────────────────────────────────────────────────────
migrate-up: ## Run database migrations
	@which migrate > /dev/null 2>&1 || (echo "Installing golang-migrate..." && go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest)
	migrate -path $(MIGRATE_DIR) -database "$(DB_DSN)" up

migrate-down: ## Rollback the last migration
	migrate -path $(MIGRATE_DIR) -database "$(DB_DSN)" down 1

migrate-create: ## Create a new migration (usage: make migrate-create NAME=add_feature)
	@test -n "$(NAME)" || (echo "ERROR: NAME is required. Usage: make migrate-create NAME=add_feature" && exit 1)
	migrate create -ext sql -dir $(MIGRATE_DIR) -seq $(NAME)

# ── Code Generation ──────────────────────────────────────────────────────────
generate: ## Generate swagger docs and mocks
	@which swag > /dev/null 2>&1 || (echo "Installing swag..." && go install github.com/swaggo/swag/cmd/swag@latest)
	swag init -g cmd/api/main.go -o docs/swagger
	$(GO) generate ./...
	@echo "==> Code generation complete"

# ── Cleanup ───────────────────────────────────────────────────────────────────
clean: ## Remove build artifacts and caches
	rm -rf bin/ $(COVERAGE) coverage.html
	$(GO) clean -cache -testcache
	@echo "==> Clean complete"

# ── Help ──────────────────────────────────────────────────────────────────────
help: ## Show this help message
	@echo "CloudHive $(VERSION) — available targets:"
	@echo ""
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'
	@echo ""
