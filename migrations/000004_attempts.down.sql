DROP INDEX IF EXISTS idx_subscriptions_period_end;
ALTER TABLE users DROP COLUMN IF EXISTS token_version;
ALTER TABLE mfa_secrets DROP COLUMN IF EXISTS last_step;
DROP TABLE IF EXISTS attempts;
