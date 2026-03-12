# ADR-002: Authentication & Authorization Strategy

**Status:** Accepted
**Date:** 2024-01-18
**Decision Makers:** Kasidit Wansudon, CloudHive Engineering Team

## Context

CloudHive requires a secure authentication system that supports multiple identity providers, resists common attack vectors, and scales without server-side session storage. The system must also support multi-factor authentication for enterprise tenants that require additional security.

The key requirements are:

- **Stateless authentication**: The API is horizontally scaled behind a load balancer; session affinity should not be required.
- **Token security**: Compromised tokens must have limited blast radius and short windows of exposure.
- **Multiple identity sources**: Users should be able to sign in with email/password, Google, or GitHub.
- **MFA support**: Enterprise tenants must be able to enforce TOTP-based two-factor authentication.
- **Password reset**: Self-service password recovery via email.

### Options Considered

1. **Server-side sessions stored in Redis** -- Simple but requires session lookups on every request and introduces a hard dependency on Redis availability for authentication.
2. **JWT with long-lived tokens** -- Stateless but dangerous; a stolen token grants access for its entire lifetime with no revocation mechanism.
3. **JWT with refresh token rotation** -- Short-lived access tokens (15 minutes) paired with single-use refresh tokens that rotate on each use. Provides statelessness for most requests while allowing revocation through the refresh token family.

## Decision

We adopt **JWT access tokens with refresh token rotation**, combined with **OAuth2 provider integration** and **TOTP-based multi-factor authentication**.

### Token Architecture

- **Access tokens** are short-lived JWTs (default 15 minutes) signed with HMAC-SHA256. They contain the user ID, tenant ID, role, and expiration. They are validated locally without a database lookup.
- **Refresh tokens** are opaque tokens stored as SHA-256 hashes in the `refresh_tokens` table. Each refresh token belongs to a **token family** (identified by `family_id`). When a refresh token is used, it is invalidated and a new pair (access + refresh) is issued.
- **Token family revocation**: If a previously used refresh token is presented again (indicating a potential token theft), the entire token family is revoked, forcing the user to re-authenticate on all devices.

### OAuth2 Integration

- OAuth2 providers (Google, GitHub) are registered in an `oauth.Registry`.
- The flow follows the standard authorization code grant: redirect to provider, receive callback with code, exchange for provider tokens, upsert user and `oauth_accounts` record, issue CloudHive token pair.
- OAuth users who have no password set can only authenticate through their linked provider.

### Multi-Factor Authentication

- MFA uses the TOTP standard (RFC 6238) with 30-second time steps.
- Setup generates a secret key, QR code URL, and one-time backup codes.
- After MFA is enabled, login returns an intermediate response requiring TOTP verification before issuing the full token pair.
- Backup codes are hashed and stored in the `mfa_secrets` table for account recovery.

### Password Reset

- Password reset requests always return a success response to prevent email enumeration.
- Reset tokens are time-limited (1 hour) and single-use.
- Emails are delivered asynchronously through the notification service via NATS.

## Consequences

### Positive

- **Stateless request authentication**: Access token validation requires no database or cache lookup, reducing latency and removing a single point of failure.
- **Replay attack prevention**: Refresh token rotation ensures that a stolen refresh token can only be used once. Reuse detection revokes the entire family.
- **Flexible identity**: Users can link multiple OAuth providers to their account and add MFA regardless of their primary authentication method.
- **Standards-based MFA**: TOTP is supported by all major authenticator apps (Google Authenticator, Authy, 1Password).

### Negative

- **Access token window**: A compromised access token is valid for up to 15 minutes with no way to revoke it before expiration. This is mitigated by the short TTL.
- **Refresh token storage**: Refresh tokens require database writes on every rotation, adding write load proportional to active user sessions.
- **MFA complexity**: The two-step login flow (credentials then TOTP) requires careful state management on the frontend and adds latency to the login process.
- **JWT secret rotation**: Rotating the `JWT_SECRET` invalidates all outstanding access tokens. A grace period or dual-key verification is needed for zero-downtime rotation.

## References

- [RFC 7519 -- JSON Web Token](https://datatracker.ietf.org/doc/html/rfc7519)
- [RFC 6238 -- TOTP](https://datatracker.ietf.org/doc/html/rfc6238)
- [OAuth 2.0 Authorization Code Grant](https://datatracker.ietf.org/doc/html/rfc6749#section-4.1)
- [Auth0 -- Refresh Token Rotation](https://auth0.com/docs/secure/tokens/refresh-tokens/refresh-token-rotation)
