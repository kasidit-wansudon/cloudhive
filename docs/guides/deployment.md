# CloudHive Deployment Guide

This guide covers every phase of deploying the CloudHive multi-tenant SaaS platform, from local development through production infrastructure on AWS. It is written for engineers who will own the deployment pipeline and on-call responsibilities for the system.

---

## Table of Contents

1. [Prerequisites](#1-prerequisites)
2. [Docker Deployment](#2-docker-deployment)
3. [Kubernetes Deployment](#3-kubernetes-deployment)
4. [AWS Infrastructure with Terraform](#4-aws-infrastructure-with-terraform)
5. [CI/CD with GitHub Actions](#5-cicd-with-github-actions)
6. [Environment Configuration](#6-environment-configuration)
7. [Database Migrations](#7-database-migrations)
8. [Monitoring and Health Checks](#8-monitoring-and-health-checks)
9. [Scaling Considerations](#9-scaling-considerations)

---

## 1. Prerequisites

Install the following tools before proceeding. The versions listed are the minimum supported.

| Tool | Version | Purpose |
|-----------|---------|-------------------------------------------|
| Go | 1.22+ | Building binaries locally and running tests |
| Docker | 24+ | Container image builds and local orchestration |
| Kubernetes | 1.26+ | Production container orchestration |
| Helm | 3.12+ | Templated Kubernetes deployments |
| Terraform | 1.5+ | AWS infrastructure provisioning |
| AWS CLI | 2.x | AWS authentication and EKS kubeconfig management |
| golang-migrate | latest | Running database migrations outside of Docker |

Verify your toolchain:

```bash
go version          # go1.22 or later
docker --version    # Docker 24+
kubectl version     # client v1.26+
helm version        # v3.12+
terraform -version  # v1.5+
aws --version       # aws-cli/2.x
```

For local development, the quickstart script handles dependency checks and service bootstrap:

```bash
./scripts/setup.sh
```

This script copies `.env.example` to `.env`, starts PostgreSQL, Redis, NATS, and Mailhog via Docker Compose, installs `golang-migrate` if missing, and runs all pending database migrations.

---

## 2. Docker Deployment

### Image Architecture

The project uses a multi-stage `Dockerfile` based on `golang:1.22-alpine` (build) and `alpine:3.19` (runtime). A single image produces three binaries:

| Binary | Entry Point | Purpose |
|---------------------|-------------|-------------------------------|
| `cloudhive` | Default | API server (port 8080) |
| `cloudhive-worker` | Override | Background job processor |
| `cloudhive-migrate` | Override | Database migration runner |

The runtime image runs as a non-root user (`cloudhive`), bundles CA certificates and timezone data, and includes the `migrations/` directory for the migrate binary.

### Building the Image

```bash
# Build with the Makefile (tags with git version and latest)
make docker-build

# Or build directly
docker build -t cloudhive:latest .
```

Version information is embedded at build time via `-ldflags`:

```
-X main.version=$(git describe --tags --always --dirty)
-X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)
```

### Running Individual Containers

```bash
# API server
docker run -p 8080:8080 --env-file .env cloudhive:latest

# Background worker
docker run --env-file .env cloudhive:latest cloudhive-worker

# Run migrations
docker run --env-file .env cloudhive:latest cloudhive-migrate up
```

### Local Development with Docker Compose

The `docker-compose.yml` at the project root defines the full local stack. It is intended for development and integration testing, not production use.

**Services:**

| Service | Image | Ports | Purpose |
|---------|-------|-------|---------|
| `api` | Built from Dockerfile | 8080 | API server |
| `worker` | Built from Dockerfile | -- | Background worker |
| `postgres` | `postgres:15-alpine` | 5432 | Primary database |
| `redis` | `redis:7-alpine` | 6379 | Cache and rate limiting |
| `nats` | `nats:2.10-alpine` | 4222, 8222 | Message broker (JetStream enabled) |
| `mailhog` | `mailhog/mailhog` | 1025, 8025 | Email capture for development |

Start the entire stack:

```bash
# Start all services in the background
make docker-up
# Equivalent to: docker compose up -d

# Verify services are running
docker compose ps

# View API logs
docker compose logs -f api

# Stop everything and remove volumes
make docker-down
# Equivalent to: docker compose down -v --remove-orphans
```

The API and worker containers wait for PostgreSQL and Redis health checks to pass before starting. PostgreSQL is initialized with `scripts/init-db.sql` mounted into the container's init directory.

After the stack is running:

- **API server:** http://localhost:8080
- **Mailhog web UI:** http://localhost:8025
- **NATS monitoring:** http://localhost:8222

---

## 3. Kubernetes Deployment

### Raw Manifests

Kubernetes manifests live in `deploy/k8s/`. Apply them when you need direct control over the cluster state without Helm.

| File | Description |
|-------------------|-----------------------------------------------------------|
| `namespace.yaml` | `cloudhive` namespace with standard Kubernetes labels |
| `configmap.yaml` | Non-secret configuration (database host, Redis URL, etc.) |
| `deployment.yaml` | API deployment with 3 replicas, rolling update strategy |
| `service.yaml` | ClusterIP service mapping port 80 to container port 8080 |
| `ingress.yaml` | NGINX ingress with TLS via cert-manager, rate limiting |
| `hpa.yaml` | Horizontal Pod Autoscaler (2-10 replicas) |

Apply in order:

```bash
kubectl apply -f deploy/k8s/namespace.yaml
kubectl apply -f deploy/k8s/configmap.yaml

# Create the secrets object (not checked into source control)
kubectl create secret generic cloudhive-secrets \
  --namespace cloudhive \
  --from-literal=DB_USER=cloudhive \
  --from-literal=DB_PASSWORD='<password>' \
  --from-literal=JWT_SECRET='<random-32-byte-string>' \
  --from-literal=STRIPE_KEY='<stripe-live-key>' \
  --from-literal=STRIPE_WEBHOOK_SECRET='<webhook-secret>'

kubectl apply -f deploy/k8s/deployment.yaml
kubectl apply -f deploy/k8s/service.yaml
kubectl apply -f deploy/k8s/ingress.yaml
kubectl apply -f deploy/k8s/hpa.yaml
```

The deployment spec includes:

- **Rolling updates** with `maxSurge: 1` and `maxUnavailable: 0` for zero-downtime deploys.
- **Pod anti-affinity** to spread replicas across nodes.
- **Topology spread constraints** to distribute pods across availability zones.
- **Security context** enforcing non-root execution (`runAsUser: 1000`).
- **Resource limits** of 500m CPU / 512Mi memory per pod, with requests at 100m CPU / 128Mi.
- **Readiness probe** on `GET /health` (5s initial delay, 10s interval).
- **Liveness probe** on `GET /health` (15s initial delay, 20s interval).
- **Pre-stop hook** with a 5-second sleep to allow in-flight requests to drain before the pod receives SIGTERM.
- **Prometheus annotations** for metrics scraping on port 8080 at `/metrics`.

The ingress resource is configured for `api.cloudhive.io` with TLS via the `letsencrypt-prod` cluster issuer. It sets security headers (X-Frame-Options, X-Content-Type-Options, X-XSS-Protection, Referrer-Policy) and enforces a rate limit of 100 requests per minute.

### Helm Chart

The Helm chart at `deploy/k8s/helm/` provides a parameterized deployment with bundled dependencies.

**Chart metadata** (`Chart.yaml`):

- Chart version: `0.1.0`, app version: `1.0.0`
- Requires Kubernetes `>=1.26.0`
- Sub-chart dependencies: PostgreSQL (Bitnami `~15.0`), Redis (Bitnami `~18.0`), NATS (`~1.1`)

#### Installation

```bash
# Add required Helm repositories
helm repo add bitnami https://charts.bitnami.com/bitnami
helm repo add nats https://nats-io.github.io/k8s/helm/charts/
helm repo update

# Build chart dependencies
helm dependency build deploy/k8s/helm

# Install with defaults
helm install cloudhive deploy/k8s/helm \
  --namespace cloudhive \
  --create-namespace

# Install with overrides
helm install cloudhive deploy/k8s/helm \
  --namespace cloudhive \
  --create-namespace \
  --set image.tag=v1.2.0 \
  --set ingress.hosts[0].host=api.example.com \
  --set autoscaling.minReplicas=3
```

#### Upgrading

```bash
helm upgrade cloudhive deploy/k8s/helm \
  --namespace cloudhive \
  --values deploy/k8s/helm/values.yaml \
  --set image.tag=v1.3.0
```

The Helm deployment template includes a `checksum/config` pod annotation. When ConfigMap values change, the checksum changes, which triggers a rolling restart of all pods automatically.

#### Key Values

The `values.yaml` file documents every configurable parameter. The most important ones:

```yaml
# Image configuration
image:
  repository: cloudhive/api
  tag: "latest"

# Replica count (ignored when autoscaling is enabled)
replicaCount: 3

# Autoscaling
autoscaling:
  enabled: true
  minReplicas: 2
  maxReplicas: 10
  targetCPUUtilizationPercentage: 70
  targetMemoryUtilizationPercentage: 80

# Secrets (reference a pre-existing Kubernetes Secret)
existingSecret: cloudhive-secrets

# Sub-chart toggles (disable when using external managed services)
postgresql:
  enabled: true       # Set to false when using RDS
redis:
  enabled: true       # Set to false when using ElastiCache
nats:
  enabled: true
```

When deploying to AWS with Terraform-provisioned RDS and ElastiCache, disable the sub-chart databases and point the environment variables at the managed service endpoints:

```bash
helm install cloudhive deploy/k8s/helm \
  --namespace cloudhive \
  --create-namespace \
  --set postgresql.enabled=false \
  --set redis.enabled=false \
  --set env.DB_HOST=cloudhive-postgres.xxxx.us-east-1.rds.amazonaws.com \
  --set env.DB_SSL_MODE=require \
  --set env.REDIS_URL=rediss://cloudhive-redis.xxxx.cache.amazonaws.com:6379/0
```

---

## 4. AWS Infrastructure with Terraform

The Terraform configuration in `deploy/terraform/` provisions a complete production environment on AWS.

### Resources Provisioned

| Resource | Service | Details |
|----------|---------|---------|
| VPC | `terraform-aws-modules/vpc/aws` | 3 AZs, public + private subnets, NAT gateway |
| EKS | `terraform-aws-modules/eks/aws` | Kubernetes 1.29, managed node group (`t3.medium`, 2-6 nodes) |
| RDS | `aws_db_instance` | PostgreSQL 15.4, gp3 storage, 50-200 GB auto-scaling, encrypted |
| ElastiCache | `aws_elasticache_replication_group` | Redis 7.0, encryption at rest and in transit |
| S3 | `aws_s3_bucket` | Versioned, KMS-encrypted, public access blocked |

Production-specific behavior (when `environment = "production"`):

- NAT gateways in all 3 AZs (non-production uses a single NAT gateway).
- RDS Multi-AZ enabled with 30-day backup retention.
- ElastiCache automatic failover with 2 cache clusters.
- RDS final snapshot is preserved on deletion.

### State Management

Terraform state is stored remotely in S3 with DynamoDB locking. Create these resources before running `terraform init`:

```bash
# Create the S3 bucket for state
aws s3 mb s3://cloudhive-terraform-state --region us-east-1

# Enable versioning on the state bucket
aws s3api put-bucket-versioning \
  --bucket cloudhive-terraform-state \
  --versioning-configuration Status=Enabled

# Create the DynamoDB lock table
aws dynamodb create-table \
  --table-name cloudhive-terraform-locks \
  --attribute-definitions AttributeName=LockID,AttributeType=S \
  --key-schema AttributeName=LockID,KeyType=HASH \
  --billing-mode PAY_PER_REQUEST \
  --region us-east-1
```

### Provisioning Infrastructure

```bash
cd deploy/terraform

# Initialize providers and backend
terraform init

# Create a tfvars file for your environment
cat > production.tfvars <<EOF
region            = "us-east-1"
environment       = "production"
cluster_name      = "cloudhive-prod"
vpc_cidr          = "10.0.0.0/16"
db_instance_class = "db.r6g.large"
db_password       = "$(openssl rand -base64 32)"
redis_node_type   = "cache.r6g.large"
EOF

# Preview changes
terraform plan -var-file=production.tfvars

# Apply
terraform apply -var-file=production.tfvars
```

### Variables Reference

| Variable | Type | Default | Description |
|-----------|------|---------|-------------|
| `region` | string | `us-east-1` | AWS region |
| `environment` | string | `production` | Must be `development`, `staging`, or `production` |
| `cluster_name` | string | `cloudhive` | EKS cluster and resource name prefix |
| `vpc_cidr` | string | `10.0.0.0/16` | VPC CIDR block |
| `db_instance_class` | string | `db.t3.medium` | RDS instance class |
| `db_password` | string | -- (required, sensitive) | RDS master password |
| `redis_node_type` | string | `cache.t3.medium` | ElastiCache node type |

### Outputs

After `terraform apply`, the following values are available:

| Output | Description |
|--------|-------------|
| `cluster_endpoint` | EKS API server URL |
| `cluster_name` | EKS cluster name (for `aws eks update-kubeconfig`) |
| `db_endpoint` | RDS PostgreSQL connection endpoint (host:port) |
| `db_name` | Database name (`cloudhive`) |
| `redis_endpoint` | ElastiCache primary endpoint |
| `s3_bucket` | Storage bucket name |
| `vpc_id` | VPC identifier |

### Connecting kubectl to EKS

```bash
aws eks update-kubeconfig \
  --name $(terraform output -raw cluster_name) \
  --region us-east-1

kubectl get nodes
```

---

## 5. CI/CD with GitHub Actions

Two workflows are defined in `.github/workflows/`.

### CI Pipeline (`ci.yml`)

Triggered on every push and pull request to `main`. Four jobs run in parallel where possible:

| Job | Description | Dependencies |
|----------|---------------------------------------------------------------------------|--------------|
| **Lint** | Runs `golangci-lint` (v1.56) with a 5-minute timeout | -- |
| **Test** | Runs `go test -race` with PostgreSQL 15 and Redis 7 service containers. Uploads coverage to Codecov on `main` pushes. | -- |
| **Build** | Builds the Docker image via Buildx with GitHub Actions layer cache. Does not push. | Lint, Test |
| **Security** | Runs `gosec` (static analysis) and `govulncheck` (known CVE detection) | -- |

The CI pipeline uses Go 1.22. Test service containers are configured with health checks so tests do not start until PostgreSQL and Redis are fully ready.

### Deploy Pipeline (`deploy.yml`)

Switched off in GitHub, because the live site runs on Cloudflare and `AWS_ROLE_ARN` is not set. After `gh workflow enable deploy.yml`, start it by hand via `workflow_dispatch` (choose staging or production).

Steps:

1. **Authenticate to AWS** using OIDC (`id-token: write` permission, no long-lived credentials).
2. **Log in to Amazon ECR** using the configured role.
3. **Build and push** the Docker image, tagged with both the commit SHA and `latest`.
4. **Configure kubectl** for the EKS cluster.
5. **Rolling update** the `cloudhive-api` deployment with the new image tag.
6. **Wait for rollout** with a 300-second timeout.
7. **Verify** pod and service status.

Concurrency is configured per environment (`deploy-staging`, `deploy-production`) with `cancel-in-progress: false` to prevent interrupted deployments.

#### Required GitHub Secrets

| Secret | Description |
|--------|-------------|
| `AWS_ROLE_ARN` | IAM role ARN for OIDC authentication |
| `CODECOV_TOKEN` | Codecov upload token (CI only) |

#### Required GitHub Environments

Create `staging` and `production` environments in your repository settings. Add protection rules (required reviewers, deployment branches) to the `production` environment.

---

## 6. Environment Configuration

All configuration is read from environment variables. The `.env.example` file at the project root documents every variable with sensible development defaults.

### Variable Reference

#### Application

| Variable | Default | Description |
|----------|---------|-------------|
| `APP_ENV` | `development` | Runtime environment (`development`, `staging`, `production`) |
| `APP_PORT` | `8080` | HTTP listen port |
| `LOG_LEVEL` | `debug` | Log verbosity (`debug`, `info`, `warn`, `error`) |

#### Database (PostgreSQL)

| Variable | Default | Description |
|----------|---------|-------------|
| `DB_HOST` | `localhost` | PostgreSQL hostname |
| `DB_PORT` | `5432` | PostgreSQL port |
| `DB_USER` | `cloudhive` | Database user |
| `DB_PASSWORD` | `cloudhive_secret` | Database password |
| `DB_NAME` | `cloudhive` | Database name |
| `DB_SSL_MODE` | `disable` | TLS mode (`disable`, `require`, `verify-full`) |
| `DB_MAX_OPEN_CONNS` | `25` | Maximum open connections (Kubernetes ConfigMap) |
| `DB_MAX_IDLE_CONNS` | `10` | Maximum idle connections (Kubernetes ConfigMap) |
| `DB_CONN_MAX_LIFETIME` | `5m` | Connection max lifetime (Kubernetes ConfigMap) |

#### Redis

| Variable | Default | Description |
|----------|---------|-------------|
| `REDIS_URL` | `redis://localhost:6379/0` | Redis connection URL |

#### NATS

| Variable | Default | Description |
|----------|---------|-------------|
| `NATS_URL` | `nats://localhost:4222` | NATS server URL |

#### Authentication

| Variable | Default | Description |
|----------|---------|-------------|
| `JWT_SECRET` | -- | HMAC signing key (min 32 bytes for production) |
| `JWT_ACCESS_TOKEN_TTL` | `15m` | Access token lifetime |
| `JWT_REFRESH_TOKEN_TTL` | `7d` | Refresh token lifetime |

#### OAuth Providers

| Variable | Default | Description |
|----------|---------|-------------|
| `OAUTH_GOOGLE_CLIENT_ID` | -- | Google OAuth client ID |
| `OAUTH_GOOGLE_CLIENT_SECRET` | -- | Google OAuth client secret |
| `OAUTH_GITHUB_CLIENT_ID` | -- | GitHub OAuth client ID |
| `OAUTH_GITHUB_CLIENT_SECRET` | -- | GitHub OAuth client secret |

#### Billing (Stripe)

| Variable | Default | Description |
|----------|---------|-------------|
| `STRIPE_KEY` | -- | Stripe API key (`sk_live_` for production) |
| `STRIPE_WEBHOOK_SECRET` | -- | Stripe webhook signing secret |

#### Email (SMTP)

| Variable | Default | Description |
|----------|---------|-------------|
| `SMTP_HOST` | `localhost` | SMTP server hostname |
| `SMTP_PORT` | `1025` | SMTP server port |
| `SMTP_USERNAME` | -- | SMTP auth username |
| `SMTP_PASSWORD` | -- | SMTP auth password |
| `SMTP_FROM` | `noreply@cloudhive.local` | Sender email address |
| `SMTP_TLS` | `false` | Enable STARTTLS |

#### Object Storage (S3)

| Variable | Default | Description |
|----------|---------|-------------|
| `S3_BUCKET` | `cloudhive-storage-dev` | S3 bucket name |
| `S3_REGION` | `us-east-1` | AWS region |
| `S3_ACCESS_KEY` | -- | AWS access key (or MinIO key for local) |
| `S3_SECRET_KEY` | -- | AWS secret key |
| `S3_ENDPOINT` | -- | Custom S3 endpoint (for MinIO or LocalStack) |
| `S3_FORCE_PATH_STYLE` | `false` | Use path-style addressing (required for MinIO) |

### Kubernetes Configuration

In Kubernetes, non-secret values are stored in a ConfigMap (`deploy/k8s/configmap.yaml`) and secrets in a Kubernetes Secret (`cloudhive-secrets`). The deployment references both via `envFrom`:

```yaml
envFrom:
  - configMapRef:
      name: cloudhive-config
  - secretRef:
      name: cloudhive-secrets
```

The production ConfigMap sets several additional tuning parameters not present in the `.env.example`:

- `CORS_ALLOWED_ORIGINS`: Restrict to `https://app.cloudhive.io`
- `RATE_LIMIT_RPS` / `RATE_LIMIT_BURST`: 100 RPS with burst of 200
- `GRACEFUL_SHUTDOWN_TIMEOUT`: 30 seconds
- `LOG_FORMAT`: `json` (for structured log ingestion)

---

## 7. Database Migrations

CloudHive uses a custom migration tool (`cmd/migrate`) that supports both global schema migrations and per-tenant schema migrations. Migration files are plain SQL stored in the `migrations/` directory.

### Running Migrations

**Using the built-in binary** (recommended for production):

```bash
# Run all pending global migrations
cloudhive-migrate up

# Roll back the last migration
cloudhive-migrate down

# Roll back the last N migrations
cloudhive-migrate down 3

# Check migration status
cloudhive-migrate status

# Run tenant-specific migrations
cloudhive-migrate tenant up <tenant-slug>

# View tenant migration status
cloudhive-migrate tenant status
```

The binary reads `DATABASE_URL` from the environment. It defaults to `postgres://cloudhive:cloudhive@localhost:5432/cloudhive?sslmode=disable`.

**Using the Docker image:**

```bash
docker run --env-file .env cloudhive:latest cloudhive-migrate up
docker run --env-file .env cloudhive:latest cloudhive-migrate status
```

**Using Make targets** (development):

```bash
# Requires golang-migrate CLI (installed automatically if missing)
make migrate-up
make migrate-down

# Create a new migration
make migrate-create NAME=add_api_keys
```

The Make targets use the `DB_DSN` variable, which defaults to `postgres://cloudhive:cloudhive_secret@localhost:5432/cloudhive?sslmode=disable`.

### Creating New Migrations

Using the built-in tool:

```bash
cloudhive-migrate create add_api_keys
```

This creates a timestamped pair of files:

```
migrations/20260312120000_add_api_keys.sql       # Up migration
migrations/20260312120000_add_api_keys.down.sql   # Down (rollback) migration
```

Using golang-migrate (alternative):

```bash
make migrate-create NAME=add_api_keys
# Creates: migrations/000002_add_api_keys.up.sql
# Creates: migrations/000002_add_api_keys.down.sql
```

### Migration Schema

The migration tool tracks applied versions in a `schema_migrations` table that it creates automatically:

```sql
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

Each migration runs inside a transaction. If execution fails, the transaction is rolled back and the migration is not recorded.

### Tenant Migrations

The multi-tenant architecture supports per-tenant PostgreSQL schemas. Tenant migrations run within a schema named `tenant_<slug>`:

```bash
# Run tenant migrations for the "acme" tenant
cloudhive-migrate tenant up acme
```

This creates the schema if it does not exist, sets `search_path` to the tenant schema, and applies all SQL files from `migrations/tenant/`.

### Production Migration Strategy

1. Run migrations as a Kubernetes Job or init container before deploying new application pods.
2. Ensure migrations are backward-compatible: the previous version of the application must work with the new schema. This enables zero-downtime deploys.
3. For destructive changes (dropping columns, renaming tables), use a two-phase approach: deploy the code that stops using the column first, then deploy the migration that removes it.

---

## 8. Monitoring and Health Checks

### Health Endpoints

The API server exposes two health endpoints:

| Endpoint | Purpose | Checks |
|-----------|---------|--------|
| `GET /health` | Liveness probe | Returns `{"status": "ok"}` if the process is running |
| `GET /ready` | Readiness probe | Verifies connectivity to PostgreSQL, Redis, and NATS |

The `/ready` endpoint returns HTTP 503 with an error message if any backing service is unreachable. Kubernetes uses these endpoints to manage pod lifecycle:

- **Liveness probe** (`/health`): Restarts the pod if it becomes unresponsive (15s initial delay, 20s interval, 5s timeout).
- **Readiness probe** (`/health`): Removes the pod from service endpoints during startup or when dependencies are down (5s initial delay, 10s interval, 3s timeout).

The Docker image also includes a built-in `HEALTHCHECK` that polls `GET /health` every 30 seconds.

### Prometheus Metrics

Pod annotations enable Prometheus scraping:

```yaml
prometheus.io/scrape: "true"
prometheus.io/port: "8080"
prometheus.io/path: "/metrics"
```

### Structured Logging

CloudHive uses [zerolog](https://github.com/rs/zerolog) for structured JSON logging. In production (`LOG_FORMAT=json`), every log entry is a JSON object suitable for ingestion by:

- **Datadog** -- Forward container stdout to the Datadog agent.
- **Elastic Stack** -- Ship logs via Filebeat or Fluentd to Elasticsearch.
- **Grafana Loki** -- Scrape container logs with Promtail.

Log levels are controlled by the `LOG_LEVEL` environment variable. Set to `info` in production and `debug` in development.

### NATS Monitoring

NATS exposes an HTTP monitoring interface on port 8222:

```bash
# Server status
curl http://nats-host:8222/varz

# JetStream status
curl http://nats-host:8222/jsz

# Active connections
curl http://nats-host:8222/connz
```

In the Docker Compose stack, NATS monitoring is available at http://localhost:8222.

### Key Metrics to Monitor

| Metric | Source | Alert Threshold |
|--------------------------|---------------------|-------------------------------|
| API response latency | Application logs | p99 > 500ms |
| HTTP 5xx error rate | Application logs | > 1% of total requests |
| Database connection pool | PostgreSQL / pgx | > 80% of `DB_MAX_OPEN_CONNS` |
| Redis memory usage | Redis `INFO` | > 80% of `maxmemory` (256MB) |
| NATS consumer lag | NATS monitoring | > 1000 pending messages |
| Worker job failure rate | Application logs | > 5% of processed jobs |
| Pod restart count | Kubernetes metrics | Any non-zero value |
| Certificate expiry | cert-manager | < 14 days remaining |

---

## 9. Scaling Considerations

### Horizontal Pod Autoscaler

The HPA (`deploy/k8s/hpa.yaml`) automatically scales the API deployment between 2 and 10 replicas based on resource utilization:

- **Scale-up trigger:** CPU utilization > 70% or memory utilization > 80%.
- **Scale-up policy:** Add up to 2 pods per 60-second window, with a 60-second stabilization period.
- **Scale-down policy:** Remove 1 pod per 120-second window, with a 300-second stabilization period to prevent flapping.

The conservative scale-down policy prevents premature pod termination during bursty traffic patterns.

### Database Scaling

**RDS PostgreSQL:**

- Starts at 50 GB gp3 storage with auto-scaling up to 200 GB.
- Vertical scaling: change `db_instance_class` in Terraform variables and apply (`db.t3.medium` for development, `db.r6g.large` or higher for production).
- Read replicas: add an `aws_db_instance` with `replicate_source_db` for read-heavy workloads.
- Connection pooling: the application configures a connection pool with 20 max connections and 2 min connections. For higher concurrency, consider deploying PgBouncer as a sidecar or standalone service.

**Connection pool settings** (from the API server):

```
MaxConns:          20
MinConns:          2
MaxConnLifetime:   30m
MaxConnIdleTime:   5m
```

Tune these values based on the number of API replicas. Total connections across all pods should not exceed the RDS instance's `max_connections` parameter.

### Redis Scaling

**ElastiCache:**

- Production runs 2 cache clusters with automatic failover.
- Vertical scaling: change `redis_node_type` in Terraform variables.
- The Docker Compose Redis instance is configured with `maxmemory 256mb` and `allkeys-lru` eviction. Production ElastiCache instances should be sized so that working set fits in memory without eviction pressure.

### NATS Scaling

NATS is deployed with JetStream enabled for durable message delivery:

- Helm chart defaults: 256 Mi memory storage, 5 Gi file storage.
- For higher throughput, deploy a NATS cluster (3+ nodes) and increase JetStream storage limits.
- Monitor consumer lag through the NATS HTTP monitoring endpoint to detect worker bottlenecks.

### Worker Scaling

The background worker (`cloudhive-worker`) is deployed as a separate workload. Scale it independently from the API:

```bash
# Scale workers in Kubernetes
kubectl scale deployment cloudhive-worker --replicas=5 -n cloudhive

# Or via Helm values
helm upgrade cloudhive deploy/k8s/helm \
  --set worker.replicaCount=5
```

Workers are stateless and safe to scale horizontally. NATS JetStream provides consumer groups with automatic load balancing across worker instances.

### EKS Node Scaling

The Terraform configuration provisions a managed node group with:

- **Instance type:** `t3.medium` (2 vCPU, 4 GiB RAM)
- **Desired size:** 3 nodes
- **Auto-scaling range:** 2-6 nodes

For production workloads, consider:

- Using `m5.large` or `m5.xlarge` instances for better sustained performance.
- Adding a second node group with spot instances for non-critical workloads (workers).
- Enabling [Karpenter](https://karpenter.sh) for more responsive node auto-scaling.

### Multi-Tenancy at Scale

CloudHive's schema-per-tenant isolation model has implications for scaling:

- Each tenant gets its own PostgreSQL schema (`tenant_<slug>`), providing strong data isolation but increasing the total number of database objects.
- Tenant migrations must be run per-tenant. Automate this with a script that iterates over all active tenants.
- Monitor per-tenant query performance. Large tenants may need dedicated connection pool tuning or separate database instances.

---

## Production Checklist

Before going live, verify every item:

- [ ] `APP_ENV` is set to `production`
- [ ] `JWT_SECRET` is a cryptographically random string (min 32 bytes)
- [ ] `DB_SSL_MODE` is set to `require` or `verify-full`
- [ ] `STRIPE_KEY` uses a live key (not `sk_test_`)
- [ ] `STRIPE_WEBHOOK_SECRET` matches the production webhook endpoint
- [ ] `CORS_ALLOWED_ORIGINS` is restricted to your frontend domain
- [ ] Database backups are configured and a restore has been tested
- [ ] TLS is enabled on all public endpoints (ingress, RDS, ElastiCache)
- [ ] All migrations have been applied and verified with `cloudhive-migrate status`
- [ ] Horizontal Pod Autoscaler is active (`kubectl get hpa -n cloudhive`)
- [ ] Log aggregation is ingesting structured JSON logs
- [ ] Alerting is configured for the metrics listed in the monitoring section
- [ ] NATS JetStream data directory is backed by a persistent volume
- [ ] Terraform state bucket has versioning enabled
- [ ] GitHub Actions `production` environment has required-reviewer protection
- [ ] Secrets are not committed to source control (verify with `git log -p -- .env`)
