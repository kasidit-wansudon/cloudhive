-- Wrong passwords and two-factor codes, counted per person and network until expires_at.
CREATE TABLE attempts (
    key        TEXT PRIMARY KEY,
    count      INTEGER NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_attempts_expires ON attempts (expires_at);

-- The time step of the last code that was accepted: a code works once.
ALTER TABLE mfa_secrets ADD COLUMN last_step INTEGER NOT NULL DEFAULT 0;

CREATE INDEX idx_subscriptions_period_end ON subscriptions (current_period_end);
