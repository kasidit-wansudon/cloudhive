-- An invitation is a link with a secret token. Only the SHA-256 of the token is stored.
-- token_hash is NULL when the invitation has no working link and needs a new one.
CREATE TABLE invitations (
    id         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    tenant_id  UUID         NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    email      VARCHAR(255) NOT NULL,
    role       VARCHAR(50)  NOT NULL,
    invited_by UUID         REFERENCES users(id) ON DELETE SET NULL,
    token_hash VARCHAR(64)  UNIQUE,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    UNIQUE (tenant_id, email)
);

CREATE INDEX idx_invitations_inviter ON invitations (invited_by);

-- Before the links, an invitation was a membership of an account with the status 'invited'.
-- Those rows stay where they are, but they are not members.
CREATE VIEW current_members AS
    SELECT m.tenant_id, m.user_id, m.role, m.invited_by, m.joined_at
    FROM tenant_members m JOIN users u ON u.id = m.user_id
    WHERE u.status <> 'invited';
