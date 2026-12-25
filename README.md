# CloudHive

A multi-tenant SaaS demo: sign-up, organizations, members and roles, invitation links, billing plans (no real payments), usage, audit log and a platform admin area. One Vue 3 frontend with two backends that serve the same API: a TypeScript Cloudflare Worker (live) and a Go server (local).

**Live:** https://cloudhive.kasion.dev (Cloudflare Worker `cloudhive`)

## Architecture

```
Live    Browser -> Cloudflare Worker -> frontend/dist   (static files)
                                     -> /api/v1 -> D1   (SQLite)

Local   Browser -> Vite dev server   -> /api/v1 -> Go API -> PostgreSQL
```

## Quick Start

The Worker, same code as live. Needs Node 22 (`nvm use 22`) and the two JWT secrets in `worker/.dev.vars`.

```bash
(cd frontend && npm install)
cd worker && npm install
npx wrangler d1 migrations apply cloudhive --local   # first time
npm run dev      # builds the frontend, then prints the local address
```

The Go API with the Vite dev server. Needs Go 1.26 (an older Go downloads it by itself) and Docker.

```bash
docker compose up -d postgres redis nats
make migrate-up
export DATABASE_URL=...      # copy the DB_DSN value from the Makefile
make run                     # http://localhost:8080
cd frontend && npm install && npm run dev   # second terminal, http://localhost:3000
```

With `REDIS_HOST=off` and `NATS_URL=off` the Go API runs on PostgreSQL alone. `make docker-up` starts all of it in containers instead, tables included.

## Testing

```bash
(cd worker && npm run typecheck && npm test)   # the live API, on a throwaway local database
(cd worker && npm run test:browser)            # builds the site and uses it in a headless Chromium
(cd frontend && npm run type-check)
make test                                      # Go; the API tests are skipped without a database
make lint
```

`test:browser` needs a Chromium once: `cd worker && npx playwright install chromium`.

With the database and Redis from Quick Start, the Go API tests run too (they create their own database and drop it):

```bash
DB_HOST=localhost DB_USER=cloudhive DB_PASSWORD=cloudhive_secret DB_NAME=cloudhive \
  REDIS_URL=redis://localhost:6379/0 make test
```

`npm test` and the Go API tests check the same rules: sign-in and token rotation, no access to other organizations, what each role may do, the last owner, seat limits, wrong guesses, two-factor codes, the end of a plan, invitation links, suspended organizations, admin only for platform admins. The browser tests hold what the site does when the network fails, in two tabs, with an expired session, on unknown addresses and for screen readers (axe).

## Deployment

By hand. Pushing to `main` does not update the live site.

```bash
cd worker
npx wrangler d1 migrations apply cloudhive --remote   # first, when worker/migrations changed
npm run deploy                                        # builds the frontend, then publishes
```

`.github/workflows/deploy.yml` is a separate AWS path: it needs an EKS cluster named `cloudhive` and the `AWS_ROLE_ARN` secret, which is not set. It is switched off in GitHub (Actions, Deploy). Pushes run only the checks in `ci.yml`. The live site uses neither this workflow nor `deploy/k8s/helm` and `deploy/terraform`. The Helm chart passes `helm lint` and the Kubernetes schemas but has never run on a cluster ([how to](docs/guides/deployment.md#3-kubernetes-deployment)).

## Configuration

| Name | For | Set in |
|---|---|---|
| `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET` | Signing tokens. Without both, the Worker answers 500 on every API call, and the Go API starts only with `ENV=development` | `wrangler secret put`; locally `worker/.dev.vars`; shell for Go |
| `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET`, `MICROSOFT_CLIENT_ID`, `MICROSOFT_CLIENT_SECRET` | GitHub and Microsoft sign-in. The callback address is at the top of `worker/src/oauth.ts` | `wrangler secret put` |
| `FIREBASE_PROJECT_ID` | Checking Google sign-in, which goes through Firebase | `worker/wrangler.jsonc` |
| `VITE_FIREBASE_*` (6 names in `frontend/src/lib/firebase.ts`) | Google sign-in in the browser, read at build time | `frontend/.env.production.local` |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | Optional. Google sign-in when the frontend is built without Firebase | `wrangler secret put` |
| `BILLING_PROVIDER` | `local` activates paid plans without a charge | `worker/wrangler.jsonc` |
| `DATABASE_URL` | PostgreSQL for the Go API | shell |

Other Go settings: `loadConfig` in `cmd/api/main.go`.

## Good to know

- The API exists twice. Change a route in both `worker/src/` and `cmd/api/v1*.go` (with a test in `worker/test/` and `cmd/api/v1_test.go`), and a table in both `worker/migrations/` and `migrations/`.
- Google, GitHub and Microsoft sign-in work only on the Worker. The Go API has e-mail and password, plus TOTP.
- `worker/` is the live site. `cmd/worker` is something else: a Go job runner whose jobs only write a log line.
- Much of `internal/` is not used by the running API (Stripe webhooks, schema-per-tenant isolation, policy engine, impersonation, email). `docs/` describes that older design too.
- `frontend/.env.production.local` is not in git. A deploy from a machine without it breaks Google sign-in.
- The Firebase project is shared with other kasion.dev apps. Do not change it for this app alone.
- Platform admin is set only in the database. The command is in `worker/wrangler.jsonc`.
- The Go programs do not load `.env`. `.env.example` says how to load it into the shell.
- Signing in with Google, GitHub or Microsoft opens an existing account with the same address only when that account has proven its address (made by such a sign-in, or by an old invitation). An account made with a password keeps its password sign-in.
- After ten wrong passwords for one address from one network, or ten wrong two-factor codes for one account, the next try has to wait until 15 minutes after the first (429 `TOO_MANY_ATTEMPTS`). A two-factor code and a recovery code work once each. There is no password reset, because no e-mail is sent.
- A refresh token works once; used again later it ends the session. For 15 seconds it is accepted again, because the answer can get lost in a reload. Changing the password ends all other sessions at once.
- A cancelled plan falls back to Free when its period is over, the others renew. There is no timer for it: it happens the next time somebody reads the plan (`settlePlans`).
- The number of API calls on the billing page is always 0: nothing counts them. Of the plan limits only the number of members is enforced.
- An invitation is a link (`/invite#<token>`) that owners and admins pass on themselves; no e-mail is sent. It is valid for 7 days and for one person: whoever uses it first joins, with any account. The address in it is only a note, because e-mail addresses are not verified. The token is shown once, the database holds its hash. A new link for the same address replaces the old one, and links made by somebody who is removed stop working.
- Invitations from before the links (accounts with the status `invited`) are listed as "create a new link". Only a social sign-in with that address still accepts them directly, because there the provider has proven it.
- Suspending an organization (Admin, Tenants) closes it to its members at once: every API call for it answers 403 `TENANT_SUSPENDED` and the site says so. Nothing is deleted, their accounts and other organizations keep working, and a platform admin can activate it again.
- A local database made with the `golang-migrate` tool (used before) does not work with `make migrate-up`. Start with a new one.
- `ci.yml` still installs Go 1.22 and golangci-lint v1.56, so two of its jobs stay red whatever the code says: Lint cannot read this Go version, and `govulncheck` in Security Scan takes the 1.22 rules for the standard library. The Docker build waits for Lint and is skipped. The fix there: `go-version-file: go.mod` and golangci-lint v2.16. Locally `make lint` and `govulncheck ./...` pass.
- `make docker-down` also deletes the local database volume.

## License

MIT, see [LICENSE](LICENSE).
