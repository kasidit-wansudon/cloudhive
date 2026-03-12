# ADR-001: Multi-Tenancy Strategy

**Status:** Accepted
**Date:** 2024-01-15
**Decision Makers:** Kasidit Wansudon, CloudHive Engineering Team

## Context

CloudHive is a B2B SaaS platform that hosts multiple customer organizations (tenants) on shared infrastructure. We need a multi-tenancy strategy that provides strong data isolation between tenants while remaining operationally manageable as the platform scales.

The key requirements are:

- **Data isolation**: One tenant must never be able to access another tenant's data, even in the event of application-level bugs.
- **Compliance**: Some customers require their data to be logically separated for audit and regulatory purposes.
- **Backup and restore**: It must be possible to back up and restore a single tenant's data without affecting others.
- **Performance**: Tenant operations should not cause noisy-neighbor problems for other tenants.
- **Cost efficiency**: The solution must work for both small tenants (free tier) and large enterprise tenants.

### Options Considered

1. **Shared schema with tenant_id column** -- All tenants share the same tables with a `tenant_id` foreign key. Simple to implement but offers weak isolation; a missing WHERE clause leaks data.
2. **Schema-per-tenant** -- Each tenant gets a dedicated PostgreSQL schema within the same database. Provides logical isolation with moderate operational overhead.
3. **Database-per-tenant** -- Each tenant gets a separate database instance. Strongest isolation but highest cost and operational complexity.

## Decision

We adopt **schema-per-tenant** as the multi-tenancy isolation strategy, combined with **subdomain-based tenant resolution**.

### Tenant Resolution

Tenants are identified by their subdomain. A request to `acme.cloudhive.io` resolves to the `acme` tenant. The tenant resolver middleware extracts the subdomain, looks up the tenant record in the shared `public` schema, and sets the PostgreSQL `search_path` to the tenant's schema for the duration of the request.

### Schema Management

- A shared `public` schema holds cross-tenant tables: `tenants`, `users`, `oauth_accounts`, `mfa_secrets`, and `refresh_tokens`.
- Each tenant schema (e.g., `tenant_acme`) contains tenant-specific tables: `roles`, `permissions`, `subscriptions`, `invoices`, `usage_records`, `webhooks`, `webhook_deliveries`, and `audit_logs`.
- Schema creation is triggered automatically when a new tenant is provisioned.
- Migrations run against all tenant schemas using the migration runner.

### Connection Pool

A single `pgxpool.Pool` is shared across tenants. The `search_path` is set per connection checkout using `SET search_path TO tenant_<slug>, public` before handing the connection to the request handler. Connections are returned to the pool with `RESET ALL` to prevent schema leakage between requests.

### Tenant Lifecycle

- **Provisioning**: When a tenant is created via `POST /tenants`, the service inserts a row into the `public.tenants` table and runs `CREATE SCHEMA tenant_<slug>` followed by tenant-scoped migrations.
- **Suspension**: Suspended tenants have their requests rejected at the resolver middleware layer. Their schemas remain intact for potential reactivation.
- **Deletion**: Tenant deletion drops the schema (`DROP SCHEMA tenant_<slug> CASCADE`) and removes the tenant record. This operation is irreversible and is gated behind the admin panel.
- **Backup**: Per-tenant backups use `pg_dump --schema=tenant_<slug>` to export a single tenant's data without locking other schemas.

## Consequences

### Positive

- **Strong logical isolation**: Queries are scoped to the tenant's schema by default. A missing WHERE clause does not leak cross-tenant data.
- **Per-tenant backup and restore**: `pg_dump` can target a single schema, making it straightforward to export or restore one tenant's data.
- **Compliance friendly**: Data separation at the schema level satisfies most regulatory requirements for logical isolation.
- **Moderate cost**: All tenants share a single database instance and connection pool, keeping infrastructure costs low.
- **Familiar tooling**: Standard PostgreSQL schemas require no additional dependencies.

### Negative

- **Schema management overhead**: Adding a new table or column requires running migrations across all tenant schemas. The migration runner must iterate over every tenant.
- **Connection pool complexity**: Setting `search_path` per request adds a small overhead to connection checkout and requires careful handling to prevent schema leakage between requests.
- **Tenant count limits**: PostgreSQL handles hundreds to low thousands of schemas well, but very high tenant counts (tens of thousands) may require sharding to a database-per-tenant model.
- **Monitoring complexity**: Query performance must be monitored per tenant to detect noisy neighbors early.

## References

- [PostgreSQL Schema Documentation](https://www.postgresql.org/docs/current/ddl-schemas.html)
- [Multi-Tenant Data Architecture (Microsoft)](https://learn.microsoft.com/en-us/azure/architecture/guide/multitenant/considerations/storage-data)
