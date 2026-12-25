# CloudHive Setup Guide

This guide walks through setting up CloudHive for local development from a fresh clone.

---

## Prerequisites

Ensure the following tools are installed:

| Tool              | Version   | Purpose                               |
|-------------------|-----------|---------------------------------------|
| Go                | 1.26+     | Backend compilation and testing       |
| Docker            | 24+       | Container runtime                     |
| Docker Compose    | 2.20+     | Multi-container orchestration         |
| Node.js           | 22+       | Frontend build toolchain              |
| npm               | 10+       | Frontend package management           |
| golangci-lint     | 2.16+     | Go linter (installed automatically)   |

Optional but recommended:

- [Make](https://www.gnu.org/software/make/) for running Makefile targets
- [Stripe CLI](https://stripe.com/docs/stripe-cli) for testing webhook events locally

---

## 1. Clone and Configure

```bash
git clone https://github.com/kasidit-wansudon/cloudhive.git
cd cloudhive

# Copy the example environment file
cp .env.example .env
set -a && . ./.env && set +a   # the Go programs read the environment, not the file
```

The default values in `.env.example` are configured to work with Docker Compose. Review and update secrets before deploying to any shared environment.

---

## 2. Start Infrastructure Services

Docker Compose starts PostgreSQL, Redis, NATS, and Mailhog:

```bash
docker compose up -d postgres redis nats mailhog
```

Verify all services are healthy:

```bash
docker compose ps
```

You should see all containers running with healthy status. Service ports:

| Service    | Port  | Purpose                    |
|------------|-------|----------------------------|
| PostgreSQL | 5432  | Primary database           |
| Redis      | 6379  | Cache and session store    |
| NATS       | 4222  | Message queue              |
| NATS Mon   | 8222  | NATS monitoring dashboard  |
| Mailhog UI | 8025  | Email testing web UI       |
| Mailhog SMTP | 1025 | SMTP server for testing   |

---

## 3. Run Database Migrations

```bash
make migrate-up     # go run ./cmd/migrate up
```

To create a new migration:

```bash
make migrate-create NAME=add_feature_table
```

---

## 4. Run the API Server

```bash
# Using Make
make run

# Or directly with Go
go run ./cmd/api
```

The server starts on `http://localhost:8080`. Verify with:

```bash
curl http://localhost:8080/health
```

---

## 5. Run the Background Worker

In a separate terminal:

```bash
go run ./cmd/worker
```

The worker connects to NATS and begins processing background jobs (email delivery, webhook dispatch, usage aggregation).

---

## 6. Run the Frontend

```bash
cd frontend
npm install
npm run dev
```

The Vite dev server starts at `http://localhost:3000` with hot module replacement. It proxies API requests to `http://localhost:8080`.

---

## 7. Run the Full Stack with Docker

To run everything (API, worker, and infrastructure) in containers:

```bash
docker compose up -d --build
```

The API is available at `http://localhost:8080`.

---

## 8. Running Tests

```bash
# Run all tests
make test

# Run tests with coverage
make test-coverage

# Run the linter
make lint

# Format source code
make fmt
```

The API tests need PostgreSQL and the lock test needs Redis; without the variables below they are skipped. The CI pipeline sets them for its service containers.

```bash
DB_HOST=localhost DB_USER=cloudhive DB_PASSWORD=cloudhive_secret DB_NAME=cloudhive \
  REDIS_URL=redis://localhost:6379/0 make test
```

The API tests create a database of their own and drop it at the end.

---

## Troubleshooting

### Database connection refused

Ensure PostgreSQL is running and healthy:

```bash
docker compose ps postgres
docker compose logs postgres
```

Verify that `DATABASE_URL` in `.env` matches your Docker Compose configuration. The default DSN is:

```
postgres://cloudhive:cloudhive_secret@localhost:5432/cloudhive?sslmode=disable
```

### Migration errors

Each file runs in a transaction, so a failed migration leaves nothing behind: fix the file and run `make migrate-up` again. `go run ./cmd/migrate status` shows what is applied.

If the error is `column "applied_at" does not exist`, the database was made with the `golang-migrate` tool this project used before. Start with a new local database.

### NATS connection errors

Ensure NATS is running:

```bash
docker compose ps nats
curl http://localhost:8222/varz
```

### Port conflicts

If ports are already in use, either stop the conflicting service or update the port mappings in `docker-compose.yml`.

### Frontend build errors

Clear the node_modules cache and reinstall:

```bash
cd frontend
rm -rf node_modules
npm install
```

### Stripe webhook testing

Use the Stripe CLI to forward webhook events to your local server:

```bash
stripe listen --forward-to localhost:8080/billing/webhooks/stripe
```

Copy the webhook signing secret from the CLI output into your `.env` file as `STRIPE_WEBHOOK_SECRET`.
