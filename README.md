<p align="center">
  <h1 align="center">CloudHive</h1>
  <p align="center">A production-ready, multi-tenant SaaS platform built with Go and Vue 3</p>
</p>

<p align="center">
  <a href="#features">Features</a> |
  <a href="#architecture">Architecture</a> |
  <a href="#quick-start">Quick Start</a> |
  <a href="#api-overview">API</a> |
  <a href="#deployment">Deployment</a> |
  <a href="#contributing">Contributing</a>
</p>

---

## Overview

CloudHive is a multi-tenant SaaS platform that provides tenant isolation, authentication, billing, role-based access control, real-time notifications, and an admin panel out of the box. It is designed to serve as a foundation for building B2B SaaS products where strong tenant boundaries, flexible billing, and operational observability are critical requirements.

The backend is written in Go with the standard library HTTP server, the frontend is a Vue 3 single-page application styled with Tailwind CSS, and infrastructure is managed through Docker Compose for development and Kubernetes with Terraform for production.

---

## Architecture

```
                                 +-------------------+
                                 |     Clients       |
                                 | (Browser / CLI)   |
                                 +--------+----------+
                                          |
                                          v
                                 +-------------------+
                                 |   API Gateway     |
                                 |  (Go HTTP Server) |
                                 +--------+----------+
                                          |
                 +------------------------+------------------------+
                 |            |           |           |            |
                 v            v           v           v            v
          +----------+  +----------+  +--------+  +------+  +-----------+
          |   Auth   |  |  Tenant  |  |Billing |  | RBAC |  |   Admin   |
          | Service  |  | Service  |  |Service |  |Engine|  |  Service  |
          +----+-----+  +----+-----+  +---+----+  +--+---+  +-----+-----+
               |              |            |          |            |
          +----+--------------+------------+----------+------------+----+
          |                                                             |
          |                   Notification Service                      |
          |             (Email / WebSocket / Webhooks)                  |
          +-----+-------------------+-------------------+--------------+
                |                   |                   |
                v                   v                   v
          +----------+       +----------+        +----------+
          |PostgreSQL |       |  Redis   |        |   NATS   |
          | (Data)    |       | (Cache)  |        |  (Queue) |
          +----------+       +----------+        +----------+
                                                       |
                                                       v
                                                 +----------+
                                                 |    S3    |
                                                 | (Files)  |
                                                 +----------+
```

---

## Tech Stack

| Layer          | Technology                  | Purpose                              |
|----------------|-----------------------------|--------------------------------------|
| Language       | Go 1.22+                    | Backend API and worker services      |
| Frontend       | Vue 3, Pinia, Tailwind CSS  | Single-page application              |
| Database       | PostgreSQL 15               | Primary data store                   |
| Cache          | Redis 7                     | Session cache, rate limiting          |
| Message Queue  | NATS (JetStream)            | Async jobs, inter-service messaging  |
| Payments       | Stripe                      | Subscriptions, invoices, usage billing |
| Object Storage | S3 / MinIO                  | File uploads, exports                |
| Containers     | Docker, Docker Compose      | Development and packaging            |
| Orchestration  | Kubernetes, Helm            | Production deployment                |
| Infrastructure | Terraform (AWS)             | Cloud resource provisioning          |
| CI/CD          | GitHub Actions              | Lint, test, build, deploy pipelines  |

---

## Features

- **Multi-Tenancy** -- Schema-per-tenant data isolation with subdomain-based tenant resolution. Per-tenant configuration, backup, and restore capabilities.
- **Authentication** -- JWT access tokens with refresh token rotation, OAuth2 (Google, GitHub), TOTP-based multi-factor authentication, and password reset flows.
- **Billing & Subscriptions** -- Stripe integration supporting subscription, per-seat, and usage-based billing models. Webhook-driven state synchronization with invoice management.
- **Role-Based Access Control** -- Flexible RBAC engine with per-tenant custom roles, resource-level permissions, and policy rules with conditions.
- **Real-Time Notifications** -- WebSocket push for live updates, email delivery via SMTP, and outbound webhook delivery with retry logic.
- **Admin Panel** -- Super-admin dashboard with platform analytics, tenant management, user impersonation, and audit log querying and export.
- **Background Jobs** -- NATS JetStream-powered worker for asynchronous task processing including email delivery, webhook dispatch, and usage aggregation.
- **Observability** -- Structured JSON logging with zerolog, health check endpoints, and system metrics for monitoring integration.

---

## Quick Start

### Prerequisites

- [Go 1.22+](https://go.dev/dl/)
- [Docker](https://docs.docker.com/get-docker/) and [Docker Compose](https://docs.docker.com/compose/install/)
- [Node.js 20+](https://nodejs.org/) (for frontend development)
- [golang-migrate](https://github.com/golang-migrate/migrate) (for database migrations)

### 1. Clone the repository

```bash
git clone https://github.com/kasidit-wansudon/cloudhive.git
cd cloudhive
```

### 2. Configure environment

```bash
cp .env.example .env
# Edit .env with your local configuration (defaults work for Docker Compose)
```

### 3. Start infrastructure with Docker Compose

```bash
docker compose up -d
```

This starts PostgreSQL, Redis, NATS, and Mailhog for local development.

### 4. Run database migrations

```bash
make migrate-up
```

### 5. Start the API server

```bash
make run
```

The API is now available at `http://localhost:8080`. Mailhog UI is at `http://localhost:8025`.

### 6. Start the frontend (optional)

```bash
cd frontend
npm install
npm run dev
```

The frontend dev server starts at `http://localhost:5173`.

---

## Project Structure

```
cloudhive/
├── cmd/
│   ├── api/                    # API server entrypoint
│   ├── worker/                 # Background worker entrypoint
│   └── migrate/                # Migration runner entrypoint
├── internal/
│   ├── auth/                   # Authentication service
│   │   ├── jwt/                # JWT token generation and validation
│   │   ├── oauth/              # OAuth2 provider registry
│   │   ├── mfa/                # TOTP multi-factor authentication
│   │   └── middleware/         # Auth middleware
│   ├── tenant/                 # Tenant management service
│   │   ├── resolver/           # Subdomain-based tenant resolution
│   │   ├── isolation/          # Schema-per-tenant isolation
│   │   └── config/             # Per-tenant configuration
│   ├── billing/                # Billing and subscription service
│   │   ├── subscription/       # Subscription lifecycle management
│   │   ├── usage/              # Usage-based metering
│   │   ├── invoice/            # Invoice generation and queries
│   │   └── webhook/            # Stripe webhook processing
│   ├── rbac/                   # Role-based access control
│   │   ├── policy/             # Policy engine and evaluation
│   │   └── resource/           # Resource-level permissions
│   ├── notification/           # Notification service
│   │   ├── email/              # SMTP email delivery
│   │   ├── realtime/           # WebSocket connections
│   │   └── webhook/            # Outbound webhook delivery
│   ├── admin/                  # Admin panel service
│   │   ├── analytics/          # Platform analytics and metrics
│   │   ├── impersonate/        # User impersonation
│   │   └── audit/              # Audit log service
│   ├── storage/                # S3/MinIO object storage
│   └── pkg/                    # Shared internal packages
│       ├── database/           # PostgreSQL connection pool
│       ├── cache/              # Redis client
│       ├── queue/              # NATS JetStream client
│       ├── logger/             # Structured logging (zerolog)
│       ├── validator/          # Request validation
│       └── errors/             # Structured error types
├── frontend/                   # Vue 3 SPA
│   ├── src/
│   │   ├── api/                # API client modules
│   │   ├── views/              # Page components
│   │   ├── components/         # Reusable UI components
│   │   ├── composables/        # Vue composition functions
│   │   ├── stores/             # Pinia state stores
│   │   ├── router/             # Vue Router configuration
│   │   └── types/              # TypeScript type definitions
│   ├── tailwind.config.js
│   └── vite.config.ts
├── migrations/                 # SQL migration files
├── deploy/
│   ├── k8s/                    # Kubernetes manifests and Helm chart
│   └── terraform/              # AWS infrastructure as code
├── scripts/                    # Development and setup scripts
├── tests/                      # Integration and end-to-end tests
├── .github/workflows/          # CI/CD pipeline definitions
├── docker-compose.yml          # Local development stack
├── Dockerfile                  # Multi-stage container build
├── Makefile                    # Build, test, and development tasks
└── go.mod                      # Go module definition
```

---

## API Overview

All endpoints return JSON. Authentication is via `Authorization: Bearer <token>` unless noted otherwise.

### Authentication

| Method | Endpoint                             | Description                    | Auth |
|--------|--------------------------------------|--------------------------------|------|
| POST   | `/auth/register`                     | Create a new account           | No   |
| POST   | `/auth/login`                        | Authenticate with credentials  | No   |
| POST   | `/auth/refresh`                      | Rotate token pair              | No   |
| POST   | `/auth/logout`                       | Revoke current token           | Yes  |
| GET    | `/auth/oauth/{provider}`             | Start OAuth2 flow              | No   |
| GET    | `/auth/oauth/{provider}/callback`    | Complete OAuth2 flow           | No   |
| POST   | `/auth/mfa/setup`                    | Enroll in MFA                  | Yes  |
| POST   | `/auth/mfa/verify`                   | Verify TOTP code               | Yes  |
| POST   | `/auth/password/reset`               | Request password reset         | No   |
| POST   | `/auth/password/reset/confirm`       | Confirm password reset         | No   |

### Tenants

| Method | Endpoint                                       | Description                  | Auth |
|--------|------------------------------------------------|------------------------------|------|
| POST   | `/tenants`                                     | Create a tenant              | Yes  |
| GET    | `/tenants/{id}`                                | Get tenant details           | Yes  |
| PUT    | `/tenants/{id}`                                | Update tenant                | Yes  |
| DELETE | `/tenants/{id}`                                | Delete tenant                | Yes  |
| GET    | `/tenants/{id}/config`                         | Get tenant configuration     | Yes  |
| PUT    | `/tenants/{id}/config`                         | Update tenant configuration  | Yes  |
| POST   | `/tenants/{id}/invite`                         | Invite a member              | Yes  |
| GET    | `/tenants/{id}/members`                        | List tenant members          | Yes  |
| PUT    | `/tenants/{id}/members/{userID}/role`          | Update member role           | Yes  |
| DELETE | `/tenants/{id}/members/{userID}`               | Remove a member              | Yes  |

### Billing

| Method | Endpoint                        | Description                     | Auth |
|--------|---------------------------------|---------------------------------|------|
| GET    | `/billing/plans`                | List available plans            | Yes  |
| GET    | `/billing/subscription`         | Get current subscription        | Yes  |
| POST   | `/billing/subscribe`            | Create subscription             | Yes  |
| PUT    | `/billing/subscription`         | Change plan or resume           | Yes  |
| DELETE | `/billing/subscription`         | Cancel subscription             | Yes  |
| POST   | `/billing/subscription/seats`   | Add or remove seats             | Yes  |
| GET    | `/billing/usage`                | Query usage metrics             | Yes  |
| GET    | `/billing/invoices`             | List invoices                   | Yes  |
| GET    | `/billing/invoices/{id}`        | Get invoice details             | Yes  |
| POST   | `/billing/payment-method`       | Attach payment method           | Yes  |
| POST   | `/billing/webhooks/stripe`      | Stripe webhook receiver         | No   |

### RBAC

| Method | Endpoint                                          | Description                  | Auth |
|--------|---------------------------------------------------|------------------------------|------|
| GET    | `/roles`                                          | List roles                   | Yes  |
| POST   | `/roles`                                          | Create a role                | Yes  |
| PUT    | `/roles/{id}`                                     | Update a role                | Yes  |
| DELETE | `/roles/{id}`                                     | Delete a role                | Yes  |
| GET    | `/roles/{id}/permissions`                         | Get role permissions         | Yes  |
| PUT    | `/roles/{id}/permissions`                         | Set role permissions         | Yes  |
| GET    | `/resources/{type}/{id}/permissions`              | List resource permissions    | Yes  |
| POST   | `/resources/{type}/{id}/permissions`              | Grant resource permission    | Yes  |
| DELETE | `/resources/{type}/{id}/permissions/{permID}`     | Revoke resource permission   | Yes  |

### Admin (requires `super_admin` role)

| Method | Endpoint                               | Description                    | Auth   |
|--------|----------------------------------------|--------------------------------|--------|
| GET    | `/admin/stats`                         | Platform analytics dashboard   | Admin  |
| GET    | `/admin/tenants`                       | List all tenants               | Admin  |
| GET    | `/admin/tenants/{id}`                  | Get tenant details             | Admin  |
| PUT    | `/admin/tenants/{id}/suspend`          | Suspend a tenant               | Admin  |
| PUT    | `/admin/tenants/{id}/activate`         | Activate a tenant              | Admin  |
| GET    | `/admin/users`                         | List all users                 | Admin  |
| GET    | `/admin/users/{id}`                    | Get user details               | Admin  |
| POST   | `/admin/impersonate/{userID}`          | Start impersonation session    | Admin  |
| DELETE | `/admin/impersonate`                   | End impersonation session      | Admin  |
| GET    | `/admin/audit`                         | Query audit logs               | Admin  |
| GET    | `/admin/audit/export`                  | Export audit logs (CSV/JSON)   | Admin  |
| GET    | `/admin/health`                        | System health metrics          | Admin  |

---

## Configuration

CloudHive is configured through environment variables. Copy `.env.example` to `.env` for local development.

### Application

| Variable       | Default       | Description               |
|----------------|---------------|---------------------------|
| `APP_ENV`      | `development` | Environment (development, staging, production) |
| `APP_PORT`     | `8080`        | HTTP server port          |
| `LOG_LEVEL`    | `debug`       | Log level (debug, info, warn, error) |

### Database

| Variable       | Default            | Description               |
|----------------|--------------------|---------------------------|
| `DB_HOST`      | `localhost`        | PostgreSQL host           |
| `DB_PORT`      | `5432`             | PostgreSQL port           |
| `DB_USER`      | `cloudhive`        | Database user             |
| `DB_PASSWORD`  | `cloudhive_secret` | Database password         |
| `DB_NAME`      | `cloudhive`        | Database name             |
| `DB_SSL_MODE`  | `disable`          | SSL mode                  |

### Services

| Variable                    | Description                          |
|-----------------------------|--------------------------------------|
| `REDIS_URL`                 | Redis connection URL                 |
| `NATS_URL`                  | NATS server URL                      |
| `JWT_SECRET`                | Secret key for signing JWTs          |
| `JWT_ACCESS_TOKEN_TTL`      | Access token lifetime (e.g., `15m`)  |
| `JWT_REFRESH_TOKEN_TTL`     | Refresh token lifetime (e.g., `7d`)  |
| `STRIPE_KEY`                | Stripe secret API key                |
| `STRIPE_WEBHOOK_SECRET`     | Stripe webhook signing secret        |
| `OAUTH_GOOGLE_CLIENT_ID`    | Google OAuth client ID               |
| `OAUTH_GOOGLE_CLIENT_SECRET`| Google OAuth client secret           |
| `OAUTH_GITHUB_CLIENT_ID`   | GitHub OAuth client ID               |
| `OAUTH_GITHUB_CLIENT_SECRET`| GitHub OAuth client secret           |
| `SMTP_HOST`                 | SMTP server host                     |
| `SMTP_PORT`                 | SMTP server port                     |
| `SMTP_FROM`                 | Sender email address                 |
| `S3_BUCKET`                 | S3 bucket name                       |
| `S3_REGION`                 | S3 region                            |
| `S3_ENDPOINT`               | S3-compatible endpoint (for MinIO)   |

---

## Testing

```bash
# Run all tests
make test

# Run tests with coverage report
make test-coverage

# Run linter
make lint

# Format code
make fmt

# Run go vet
make vet
```

The CI pipeline runs lint, test (with PostgreSQL and Redis services), security scanning (gosec, govulncheck), and Docker image build on every push and pull request.

---

## Deployment

### Docker

```bash
# Build the Docker image
make docker-build

# Or build with a specific tag
docker build -t cloudhive:latest .
```

The multi-stage Dockerfile produces a minimal Alpine-based image containing the API server, background worker, and migration binaries.

### Kubernetes

CloudHive ships with both raw Kubernetes manifests and a Helm chart.

```bash
# Deploy with Helm
helm install cloudhive deploy/k8s/helm \
  --namespace cloudhive \
  --create-namespace \
  --values deploy/k8s/helm/values.yaml
```

See `deploy/k8s/` for namespace, deployment, service, ingress, configmap, and HPA manifests.

### Terraform

Infrastructure provisioning for AWS (VPC, EKS, RDS, ElastiCache, S3):

```bash
cd deploy/terraform
terraform init
terraform plan -var-file=production.tfvars
terraform apply -var-file=production.tfvars
```

See [docs/guides/deployment.md](docs/guides/deployment.md) for the full deployment guide.

---

## Contributing

Contributions are welcome. Please follow these steps:

1. Fork the repository.
2. Create a feature branch from `main` (`git checkout -b feature/my-feature`).
3. Write tests for new functionality.
4. Ensure all tests pass (`make test`).
5. Ensure the linter passes (`make lint`).
6. Commit your changes with clear, descriptive messages.
7. Open a pull request against `main`.

### Code Style

- Go code follows standard `gofmt` formatting and passes `golangci-lint`.
- Frontend code follows the project ESLint configuration.
- Database migrations are sequential and include both up and down files.

---

## License

This project is licensed under the MIT License. See the [LICENSE](LICENSE) file for details.

---

## Author

**Kasidit Wansudon (Oak)**

- GitHub: [@kasidit-wansudon](https://github.com/kasidit-wansudon)
