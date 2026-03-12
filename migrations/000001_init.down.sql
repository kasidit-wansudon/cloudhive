-- =============================================================================
-- CloudHive — Initial Database Migration (DOWN)
-- Drop all tables in reverse dependency order.
-- =============================================================================

-- Drop triggers first
DROP TRIGGER IF EXISTS set_updated_at ON webhooks;
DROP TRIGGER IF EXISTS set_updated_at ON invoices;
DROP TRIGGER IF EXISTS set_updated_at ON subscriptions;
DROP TRIGGER IF EXISTS set_updated_at ON mfa_secrets;
DROP TRIGGER IF EXISTS set_updated_at ON oauth_accounts;
DROP TRIGGER IF EXISTS set_updated_at ON roles;
DROP TRIGGER IF EXISTS set_updated_at ON tenant_members;
DROP TRIGGER IF EXISTS set_updated_at ON users;
DROP TRIGGER IF EXISTS set_updated_at ON tenants;

-- Drop trigger function
DROP FUNCTION IF EXISTS trigger_set_updated_at();

-- Drop tables in reverse dependency order
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS webhook_deliveries;
DROP TABLE IF EXISTS webhooks;
DROP TABLE IF EXISTS usage_records;
DROP TABLE IF EXISTS invoices;
DROP TABLE IF EXISTS subscriptions;
DROP TABLE IF EXISTS refresh_tokens;
DROP TABLE IF EXISTS mfa_secrets;
DROP TABLE IF EXISTS oauth_accounts;
DROP TABLE IF EXISTS permissions;
DROP TABLE IF EXISTS roles;
DROP TABLE IF EXISTS tenant_members;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS tenants;

-- Drop extensions
DROP EXTENSION IF EXISTS "pgcrypto";
DROP EXTENSION IF EXISTS "uuid-ossp";
