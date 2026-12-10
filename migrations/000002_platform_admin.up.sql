-- Platform-level administrators (manage all tenants). Tenant roles stay in tenant_members.
ALTER TABLE users ADD COLUMN IF NOT EXISTS is_platform_admin BOOLEAN NOT NULL DEFAULT FALSE;
