# CloudHive

A multi-tenant SaaS demo: sign-up, organizations, members and roles, billing plans (no real payments), usage, audit log and a platform admin area. One Vue 3 frontend with two backends that serve the same API: a TypeScript Cloudflare Worker (live) and a Go server (local).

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

The Go API with the Vite dev server. Needs Go 1.25 and Docker.

```bash
docker compose up -d postgres redis nats
make migrate-up
export DATABASE_URL=...      # copy the DB_DSN value from the Makefile
make run                     # http://localhost:8080
cd frontend && npm install && npm run dev   # second terminal, http://localhost:3000
```

With `REDIS_HOST=off` and `NATS_URL=off` the Go API runs on PostgreSQL alone.

## Testing

```bash
make test                            # Go unit tests
(cd worker && npm run typecheck)
(cd frontend && npm run type-check)
```

## Deployment

By hand. Pushing to `main` does not update the live site.

```bash
cd worker
npx wrangler d1 migrations apply cloudhive --remote   # only when worker/migrations changed
npm run deploy                                        # builds the frontend, then publishes
```

`.github/workflows/deploy.yml` is a separate AWS path: it needs an EKS cluster named `cloudhive` and the `AWS_ROLE_ARN` secret, which is not set. It is switched off in GitHub (Actions, Deploy). Pushes run only the checks in `ci.yml`. The live site uses neither this workflow nor `deploy/k8s` and `deploy/terraform`.

## Configuration

| Name | For | Set in |
|---|---|---|
| `JWT_ACCESS_SECRET`, `JWT_REFRESH_SECRET` | Signing tokens. Without both, the Worker answers 500 on every API call | `wrangler secret put`; locally `worker/.dev.vars`; shell for Go |
| `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET`, `MICROSOFT_CLIENT_ID`, `MICROSOFT_CLIENT_SECRET` | GitHub and Microsoft sign-in. The callback address is at the top of `worker/src/oauth.ts` | `wrangler secret put` |
| `FIREBASE_PROJECT_ID` | Checking Google sign-in, which goes through Firebase | `worker/wrangler.jsonc` |
| `VITE_FIREBASE_*` (6 names in `frontend/src/lib/firebase.ts`) | Google sign-in in the browser, read at build time | `frontend/.env.production.local` |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | Optional. Google sign-in when the frontend is built without Firebase | `wrangler secret put` |
| `BILLING_PROVIDER` | `local` activates paid plans without a charge | `worker/wrangler.jsonc` |
| `DATABASE_URL` | PostgreSQL for the Go API | shell |

Other Go settings: `loadConfig` in `cmd/api/main.go`.

## Good to know

- The API exists twice. Change a route in both `worker/src/` and `cmd/api/v1*.go`, and a table in both `worker/migrations/` and `migrations/`.
- Google, GitHub and Microsoft sign-in work only on the Worker. The Go API has e-mail and password, plus TOTP.
- `worker/` is the live site. `cmd/worker` is something else: a Go job runner whose jobs only write a log line.
- Much of `internal/` is not used by the running API (Stripe webhooks, schema-per-tenant isolation, policy engine, impersonation, email). `docs/` describes that older design too.
- `frontend/.env.production.local` is not in git. A deploy from a machine without it breaks Google sign-in.
- The Firebase project is shared with other kasion.dev apps. Do not change it for this app alone.
- Platform admin is set only in the database. The command is in `worker/wrangler.jsonc`.
- The Go programs do not load `.env`. Most names in `.env.example` and `docker-compose.yml` are not the ones they read, so do not expect `make docker-up` to give a working API.
- The `Dockerfile` uses Go 1.22 but `go.mod` needs 1.25. Raise it before any Docker build. `ci.yml` has the same old version.
- `docker-compose.yml` mounts `scripts/init-db.sql`, which does not exist. Remove that line if PostgreSQL does not start.
- `make docker-down` also deletes the local database volume.

## License

MIT, see [LICENSE](LICENSE).
