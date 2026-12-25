-- An invitation is a link with a secret token. Only the SHA-256 of the token is stored.
-- token_hash is NULL when the invitation has no working link and needs a new one.
CREATE TABLE invitations (
    id         TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    email      TEXT NOT NULL,
    role       TEXT NOT NULL,
    invited_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    token_hash TEXT UNIQUE,
    expires_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (tenant_id, email)
);
CREATE INDEX idx_invitations_inviter ON invitations (invited_by);

-- Before the links, an invitation was a membership of an account with the status 'invited'.
-- Those rows stay where they are, but they are not members.
CREATE VIEW current_members AS
    SELECT m.tenant_id, m.user_id, m.role, m.invited_by, m.joined_at
    FROM tenant_members m JOIN users u ON u.id = m.user_id
    WHERE u.status <> 'invited';
