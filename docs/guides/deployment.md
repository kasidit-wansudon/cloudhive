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
| Go | 1.26+ | Building binaries locally and running tests |
| Docker | 24+ | Container image builds and local orchestration |
| Kubernetes | 1.26+ | Production container orchestration |
| Helm | 3.12+ | Templated Kubernetes deployments |
| Terraform | 1.5+ | AWS infrastructure provisioning |
| AWS CLI | 2.x | AWS authentication and EKS kubeconfig management |

Verify your toolchain:

```bash
go version          # go1.26 or later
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

This script copies `.env.example` to `.env`, starts PostgreSQL, Redis, NATS, and Mailhog via Docker Compose, and runs all pending database migrations.

---

## 2. Docker Deployment

### Image Architecture

The project uses a multi-stage `Dockerfile` based on `golang:1.26-alpine` (build) and `alpine:3.23` (runtime). A single image produces three binaries:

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
docker run --env-file .env --entrypoint cloudhive-worker cloudhive:latest

# Run migrations
docker run --env-file .env -w / --entrypoint cloudhive-migrate cloudhive:latest up
```

### Local Development with Docker Compose

The `docker-compose.yml` at the project root defines the full local stack. It is intended for development and integration testing, not production use.

**Services:**

| Service | Image | Ports | Purpose |
|---------|-------|-------|---------|
| `api` | Built from Dockerfile | 8080 | API server |
| `migrate` | Built from Dockerfile | -- | Creates the tables, then ends |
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

The `migrate` container waits for PostgreSQL, creates the tables and ends. The API starts after it, once Redis is healthy too.

After the stack is running:

- **API server:** http://localhost:8080
- **Mailhog web UI:** http://localhost:8025
- **NATS monitoring:** http://localhost:8222

---

## 3. Kubernetes Deployment

The Helm chart in `deploy/k8s/helm/` runs the API. It is checked with `helm lint`, `helm template` and the Kubernetes schemas, but it has never run on a cluster. PostgreSQL is not part of it: bring your own, for example the RDS instance from section 4.

1. Build the image and push it to your registry. There is no public one.

   ```bash
   docker build -t <registry>/cloudhive:<tag> . && docker push <registry>/cloudhive:<tag>
   ```

2. Create the Secret. The chart does not accept secrets as values.

   ```bash
   kubectl create namespace cloudhive
   kubectl create secret generic cloudhive-secrets --namespace cloudhive \
     --from-literal=DATABASE_URL='postgres://<user>:<password>@<host>:5432/cloudhive?sslmode=require' \
     --from-literal=JWT_ACCESS_SECRET="$(openssl rand -hex 32)" \
     --from-literal=JWT_REFRESH_SECRET="$(openssl rand -hex 32)"
   ```

   If Redis needs a password, add it as `REDIS_PASSWORD`.

3. Install. The same command with a new tag updates it.

   ```bash
   helm upgrade --install cloudhive deploy/k8s/helm --namespace cloudhive \
     --set image.repository=<registry>/cloudhive --set image.tag=<tag> \
     --set env.CORS_ORIGINS=https://app.example.com \
     --set ingress.enabled=true --set ingress.host=api.example.com
   ```

What it creates:

| Object | Details |
|--------|---------|
| Deployment `cloudhive-api` | Rolling update without downtime, spread over nodes and zones, non-root, read-only file system. Liveness on `/health`, readiness on `/ready`. An init container runs `cloudhive-migrate up` before each new pod (`migrate: false` turns it off) |
| Service `cloudhive-api` | Port 80 to 8080 |
| HorizontalPodAutoscaler | 2 to 10 pods. Needs the metrics server; `autoscaling.enabled=false` gives a fixed `replicaCount` |
| Ingress | Off by default. Expects an NGINX ingress controller and the certificate in the Secret `cloudhive-tls`; cert-manager can make it, see `ingress.annotations` |

Settings are in `values.yaml` under `env`. `values.schema.json` refuses names the API does not read. Redis and NATS are `off`, because the API runs without them.

To see the plain manifests, or to apply them without Helm: `helm template cloudhive deploy/k8s/helm --set image.repository=<registry>/cloudhive`.

After a change, check the chart with [kubeconform](https://github.com/yannh/kubeconform):

```bash
helm lint --strict deploy/k8s/helm --set image.repository=x
helm template cloudhive deploy/k8s/helm --set image.repository=x --set ingress.enabled=true | kubeconform -strict -summary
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

The CI pipeline uses the Go version named in `go.mod`. Test service containers are configured with health checks so tests do not start until PostgreSQL and Redis are fully ready.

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

All configuration is read from environment variables. `.env.example` lists the ones for local work.

### Variable Reference

| Variable | Default | Description |
|----------|---------|-------------|
| `ENV` | `development` | Outside `development`, paid plans are refused unless `BILLING_PROVIDER` says otherwise |
| `HOST`, `PORT` | `0.0.0.0`, `8080` | Address the API listens on |
| `LOG_LEVEL`, `LOG_FORMAT` | `info`, `json` | `debug`, `info`, `warn`, `error`; `json` or `console` |
| `DATABASE_URL` | local PostgreSQL | Connection string for the API and `cmd/migrate` |
| `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD`, `REDIS_DB` | `localhost`, `6379`, --, `0` | `REDIS_HOST=off` runs without Redis |
| `NATS_URL` | `nats://localhost:4222` | API and job runner; `off` runs the API without NATS |
| `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET` | public example values | Signing keys. Outside `development` the API does not start with the example values |
| `CORS_ORIGINS` | `*` | Allowed origins, separated by commas |
| `BILLING_PROVIDER` | `local` in development | `local` activates paid plans without a charge |
| `SHUTDOWN_TIMEOUT_SECONDS` | `15` | Time for open requests at shutdown |
| `STORAGE_PROVIDER`, `STORAGE_ROOT` | `local`, `/tmp/cloudhive-storage` | File storage; nothing uploads files yet |
| `WORKER_CONCURRENCY`, `WORKER_HEALTH_ADDR` | `10`, `:8081` | Job runner (`cmd/worker`) |

The Go API has no settings for social sign-in, Stripe or e-mail: those parts are not connected.

### Kubernetes Configuration

The Helm chart sets the names above: plain ones from `env` in `values.yaml`, secrets from the Secret `cloudhive-secrets` (section 3).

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
docker run --env-file .env -w / --entrypoint cloudhive-migrate cloudhive:latest up
docker run --env-file .env -w / --entrypoint cloudhive-migrate cloudhive:latest status
```

**Using Make targets** (development):

```bash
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

`make migrate-create NAME=add_api_keys` does the same.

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

1. Run migrations before the new application starts. The Helm chart does it in an init container.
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
- **Readiness probe** (`/ready`): Removes the pod from service endpoints during startup or when dependencies are down (5s initial delay, 10s interval, 3s timeout).

The Docker image also includes a built-in `HEALTHCHECK` that polls `GET /health` every 30 seconds.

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
| Database connection pool | PostgreSQL / pgx | > 80% of 20 connections per pod |
| Redis memory usage | Redis `INFO` | > 80% of `maxmemory` (256MB) |
| NATS consumer lag | NATS monitoring | > 1000 pending messages |
| Worker job failure rate | Application logs | > 5% of processed jobs |
| Pod restart count | Kubernetes metrics | Any non-zero value |
| Certificate expiry | cert-manager | < 14 days remaining |

---

## 9. Scaling Considerations

### Horizontal Pod Autoscaler

The HPA of the Helm chart automatically scales the API deployment between 2 and 10 replicas based on resource utilization:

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

The Helm chart does not contain NATS. If you run one with JetStream for durable message delivery:

- For higher throughput, deploy a NATS cluster (3+ nodes) and increase JetStream storage limits.
- Monitor consumer lag through the NATS HTTP monitoring endpoint to detect worker bottlenecks.

### Worker Scaling

The background worker (`cloudhive-worker`) is not part of the Helm chart. Its jobs only write a log line so far.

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

- [ ] `ENV` is set to `production`
- [ ] `JWT_ACCESS_SECRET` and `JWT_REFRESH_SECRET` are two different random strings (min 32 bytes)
- [ ] `DATABASE_URL` ends with `sslmode=require` or `verify-full`
- [ ] `CORS_ORIGINS` is restricted to your frontend domain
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
