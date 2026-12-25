package main

// These tests run the /api/v1 handlers against a real PostgreSQL server. They need the
// DB_* variables (set in ci.yml, see README) and are skipped without them. Each run
// creates its own database and drops it afterwards. worker/test/api.test.mjs checks the
// same rules on the Cloudflare Worker.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- TOTP (RFC 6238) uses HMAC-SHA1
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	authjwt "github.com/kasidit-wansudon/cloudhive/internal/auth/jwt"
	authmfa "github.com/kasidit-wansudon/cloudhive/internal/auth/mfa"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/database"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

const testPassword = "correct horse battery"

type testAPI struct {
	t    *testing.T
	h    http.Handler
	pool *pgxpool.Pool
	n    int
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	if os.Getenv("DB_HOST") == "" {
		t.Skip("DB_HOST is not set: no PostgreSQL to test against")
	}
	dsn := func(db string) string {
		u := url.URL{
			Scheme:   "postgres",
			User:     url.UserPassword(os.Getenv("DB_USER"), os.Getenv("DB_PASSWORD")),
			Host:     net.JoinHostPort(os.Getenv("DB_HOST"), envStr("DB_PORT", "5432")),
			Path:     "/" + db,
			RawQuery: "sslmode=" + envStr("DB_SSL_MODE", "disable"),
		}
		return u.String()
	}

	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn(envStr("DB_NAME", "cloudhive_test")))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "cloudhive_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		_ = admin.Close(ctx)
	})

	pool, err := pgxpool.New(ctx, dsn(name))
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := database.RunMigrations(ctx, pool, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	api := newV1API(pool, authjwt.NewService(authjwt.DefaultConfig("test-access", "test-refresh")),
		authmfa.NewService("CloudHive"), logger.NewLogger("error", "json"), true)
	return &testAPI{t: t, h: api.Handler(), pool: pool}
}

type response struct {
	status int
	body   map[string]any
	list   []any
}

func (a *testAPI) call(method, path, token string, body any) response {
	a.t.Helper()
	return a.callIn("", method, path, token, body)
}

// callIn asks for one organization, as the workspace switch of the frontend does.
func (a *testAPI) callIn(tenant, method, path, token string, body any) response {
	a.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			a.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if tenant != "" {
		req.Header.Set("X-Tenant-ID", tenant)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	r := response{status: rec.Code}
	_ = json.Unmarshal(rec.Body.Bytes(), &r.body) // stays nil for lists and empty answers
	_ = json.Unmarshal(rec.Body.Bytes(), &r.list)
	return r
}

// want checks the status and, for errors, the code of the answer.
func (a *testAPI) want(r response, status int, code string) {
	a.t.Helper()
	got, _ := r.body["code"].(string)
	if r.status != status || got != code {
		a.t.Errorf("got %d %q, want %d %q", r.status, got, status, code)
	}
}

type testUser struct{ id, email, slug, tenant, token, refresh string }

func (a *testAPI) register(email string) testUser {
	a.t.Helper()
	a.n++
	u := testUser{email: email, slug: fmt.Sprintf("org-%d", a.n)}
	if email == "" {
		u.email = fmt.Sprintf("user%d@example.com", a.n)
	}
	r := a.call("POST", "/auth/register", "", map[string]string{
		"name": "Test User", "email": u.email, "password": testPassword, "tenantName": u.slug, "tenantSlug": u.slug,
	})
	if r.status != http.StatusCreated {
		a.t.Fatalf("register: %d %v", r.status, r.body)
	}
	user, tokens := r.body["user"].(map[string]any), r.body["tokens"].(map[string]any)
	u.id, u.tenant = user["id"].(string), user["tenantId"].(string)
	u.token, u.refresh = tokens["accessToken"].(string), tokens["refreshToken"].(string)
	return u
}

func (a *testAPI) invite(by testUser, tenant, email, role string) response {
	a.t.Helper()
	return a.call("POST", "/tenants/"+tenant+"/members/invite", by.token, map[string]string{"email": email, "role": role})
}

// link makes an invitation link and returns its secret token.
func (a *testAPI) link(owner testUser, email, role string) string {
	a.t.Helper()
	r := a.invite(owner, owner.tenant, email, role)
	a.want(r, http.StatusCreated, "")
	token, _ := r.body["token"].(string)
	return token
}

func (a *testAPI) accept(u testUser, token string) response {
	a.t.Helper()
	return a.call("POST", "/invitations/accept", u.token, map[string]string{"token": token})
}

func (a *testAPI) lookup(token string) response {
	a.t.Helper()
	return a.call("POST", "/invitations/lookup", "", map[string]string{"token": token})
}

// join brings a registered user into the owner's organization.
func (a *testAPI) join(owner, u testUser, role string) {
	a.t.Helper()
	a.want(a.accept(u, a.link(owner, u.email, role)), http.StatusOK, "")
}

func (a *testAPI) sql(query string, args ...any) {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(), query, args...); err != nil {
		a.t.Fatal(err)
	}
}

// oldInvitation is an invitation as it was before the links: a membership of an account that nobody has registered.
func (a *testAPI) oldInvitation(owner testUser, email, role string) (id string) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), `INSERT INTO users (email, status) VALUES ($1, 'invited') RETURNING id`, email).Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	a.sql(`INSERT INTO tenant_members (tenant_id, user_id, role, invited_by) VALUES ($1, $2, $3, $4)`, owner.tenant, id, role, owner.id)
	return id
}

// invitations lists the open invitations as "address role status".
func (a *testAPI) invitations(owner testUser) (list []string, ids []string) {
	a.t.Helper()
	for _, x := range a.call("GET", "/tenants/"+owner.tenant+"/invitations", owner.token, nil).list {
		i := x.(map[string]any)
		list = append(list, fmt.Sprintf("%v %v %v", i["email"], i["role"], i["status"]))
		ids = append(ids, i["id"].(string))
	}
	slices.Sort(list)
	return list, ids
}

func (a *testAPI) wantInvitations(owner testUser, want ...string) {
	a.t.Helper()
	if got, _ := a.invitations(owner); !slices.Equal(got, want) {
		a.t.Errorf("invitations = %q, want %q", got, want)
	}
}

// appCode is the code an authenticator app shows now.
func appCode(t *testing.T, secret string) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, time.Now().Unix()/30)
	h := mac.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(h[h[19]&15:])&0x7fffffff%1_000_000)
}

func (a *testAPI) wantMembers(owner testUser, want int) {
	a.t.Helper()
	if got := len(a.call("GET", "/tenants/"+owner.tenant+"/members", owner.token, nil).list); got != want {
		a.t.Errorf("%d members, want %d", got, want)
	}
}

func TestV1(t *testing.T) {
	a := newTestAPI(t)
	run := func(name string, f func()) {
		t.Run(name, func(t *testing.T) {
			outer := a.t
			a.t = t
			defer func() { a.t = outer }()
			f()
		})
	}

	run("sign in", func() {
		u := a.register("")
		login := func(email, password string) response {
			return a.call("POST", "/auth/login", "", map[string]string{"email": email, "password": password})
		}
		a.want(login(u.email, testPassword), 200, "")
		a.want(login(u.email, "wrong password"), 401, "INVALID_CREDENTIALS")
		a.want(login("nobody@example.com", testPassword), 401, "INVALID_CREDENTIALS")
		a.want(a.call("POST", "/auth/register", "", map[string]string{
			"name": "X", "email": u.email, "password": testPassword, "tenantName": "X", "tenantSlug": "another-org",
		}), 409, "EMAIL_TAKEN")
		a.want(a.call("GET", "/auth/me", "", nil), 401, "UNAUTHORIZED")
		a.want(a.call("GET", "/auth/me", u.refresh, nil), 401, "UNAUTHORIZED")
		a.want(a.call("GET", "/auth/me", u.token, nil), 200, "")
	})

	run("a refresh token works once", func() {
		u := a.register("")
		refresh := func(token string) response {
			return a.call("POST", "/auth/refresh", "", map[string]string{"refreshToken": token})
		}
		first := refresh(u.refresh)
		a.want(first, 200, "")
		a.sql(`UPDATE refresh_tokens SET revoked_at = NOW() - INTERVAL '20 seconds' WHERE user_id = $1 AND revoked`, u.id)
		a.want(refresh(u.refresh), 401, "UNAUTHORIZED")
		next, _ := first.body["refreshToken"].(string)
		a.want(refresh(next), 401, "UNAUTHORIZED") // reuse ends the whole session
	})

	run("a refresh whose answer got lost can be repeated at once, but not after signing out", func() {
		u := a.register("")
		refresh := func(token string) response {
			return a.call("POST", "/auth/refresh", "", map[string]string{"refreshToken": token})
		}
		answers := make([]response, 3)
		var wg sync.WaitGroup
		for i := range answers {
			wg.Go(func() { answers[i] = refresh(u.refresh) })
		}
		wg.Wait()
		for _, r := range answers {
			a.want(r, 200, "")
			a.want(refresh(r.body["refreshToken"].(string)), 200, "")
		}
		a.want(a.call("POST", "/auth/logout", answers[0].body["accessToken"].(string), nil), 204, "")
		a.want(refresh(u.refresh), 401, "UNAUTHORIZED")
		a.want(refresh(answers[1].body["refreshToken"].(string)), 401, "UNAUTHORIZED")
		a.want(a.call("GET", "/auth/me", u.token, nil), 401, "UNAUTHORIZED")
	})

	login := func(u testUser, password, code string) response {
		return a.call("POST", "/auth/login", "", map[string]string{"email": u.email, "password": password, "mfaCode": code})
	}

	run("after ten wrong passwords the right one has to wait", func() {
		u := a.register("")
		for range 4 {
			a.want(login(u, "wrong password", ""), 401, "INVALID_CREDENTIALS")
		}
		a.want(login(u, testPassword, ""), 200, "") // starts the count again
		for range 10 {
			a.want(login(u, "wrong password", ""), 401, "INVALID_CREDENTIALS")
		}
		a.want(login(u, testPassword, ""), 429, "TOO_MANY_ATTEMPTS")
		a.want(login(a.register(""), testPassword, ""), 200, "")
		a.sql(`UPDATE attempts SET expires_at = NOW()`)
		a.want(login(u, testPassword, ""), 200, "")
	})

	run("a two-factor code works once; recovery codes also switch it off", func() {
		u := a.register("")
		setup := a.call("POST", "/auth/mfa/setup", u.token, nil)
		a.want(setup, 200, "")
		secret := setup.body["secret"].(string)
		recovery := setup.body["recoveryCodes"].([]any)
		code := func() string { return appCode(a.t, secret) }
		a.want(a.call("POST", "/auth/mfa/verify", u.token, map[string]string{"code": code()}), 200, "")
		a.want(login(u, testPassword, ""), 401, "MFA_REQUIRED")
		used := code()
		a.want(login(u, testPassword, used), 200, "")
		a.want(login(u, testPassword, used), 401, "MFA_INVALID")
		a.want(login(u, testPassword, recovery[0].(string)), 200, "")
		a.want(login(u, testPassword, recovery[0].(string)), 401, "MFA_INVALID")
		for range 9 { // the used recovery code was the first wrong one
			a.want(login(u, testPassword, "no code"), 401, "MFA_INVALID")
		}
		a.want(login(u, testPassword, recovery[1].(string)), 429, "TOO_MANY_ATTEMPTS")
		a.sql(`UPDATE attempts SET expires_at = NOW()`)
		disable := func(code any) response {
			return a.call("POST", "/auth/mfa/disable", u.token, map[string]any{"code": code})
		}
		a.want(disable(recovery[0]), 400, "MFA_INVALID")
		a.want(disable(recovery[1]), 204, "")
		a.want(login(u, testPassword, ""), 200, "")
	})

	run("changing the password ends every other session at once and goes on in this one", func() {
		u := a.register("")
		elsewhere := login(u, testPassword, "").body["tokens"].(map[string]any)
		change := func(current string) response {
			return a.call("PUT", "/auth/password", u.token, map[string]string{"currentPassword": current, "newPassword": "another good password"})
		}
		a.want(change("wrong password"), 400, "INVALID_PASSWORD")
		changed := change(testPassword)
		a.want(changed, 200, "")
		a.want(a.call("GET", "/auth/me", u.token, nil), 401, "UNAUTHORIZED")
		a.want(a.call("GET", "/auth/me", elsewhere["accessToken"].(string), nil), 401, "UNAUTHORIZED")
		a.want(a.call("POST", "/auth/refresh", "", map[string]any{"refreshToken": elsewhere["refreshToken"]}), 401, "UNAUTHORIZED")
		a.want(a.call("GET", "/auth/me", changed.body["accessToken"].(string), nil), 200, "")
		a.want(a.call("POST", "/auth/refresh", "", map[string]any{"refreshToken": changed.body["refreshToken"]}), 200, "")
	})

	run("signing out ends the session", func() {
		u := a.register("")
		a.want(a.call("POST", "/auth/logout", u.token, nil), 204, "")
		a.want(a.call("GET", "/auth/me", u.token, nil), 401, "UNAUTHORIZED")
	})

	run("an organization is invisible to outsiders", func() {
		owner, other := a.register(""), a.register("")
		org := "/tenants/" + owner.tenant
		a.want(a.call("GET", org, other.token, nil), 404, "NOT_FOUND")
		a.want(a.call("GET", org+"/members", other.token, nil), 404, "NOT_FOUND")
		a.want(a.call("PUT", org, other.token, map[string]string{"name": "taken over"}), 404, "NOT_FOUND")
		a.want(a.call("DELETE", org, other.token, nil), 404, "NOT_FOUND")
		a.want(a.call("DELETE", org+"/members/"+owner.id, other.token, nil), 404, "NOT_FOUND")
		if total := a.call("GET", "/tenants", other.token, nil).body["total"]; total != 1.0 {
			a.t.Errorf("outsider sees %v organizations, want 1", total)
		}
	})

	run("roles", func() {
		owner, admin, viewer := a.register(""), a.register(""), a.register("")
		a.join(owner, admin, "admin")
		a.join(owner, viewer, "viewer")
		org := "/tenants/" + owner.tenant
		role := func(r string) map[string]string { return map[string]string{"role": r} }

		a.want(a.call("GET", org, viewer.token, nil), 200, "")
		a.want(a.call("PUT", org, viewer.token, map[string]string{"name": "x"}), 403, "FORBIDDEN")
		a.want(a.call("PUT", org+"/members/"+viewer.id, viewer.token, role("admin")), 403, "FORBIDDEN")
		a.want(a.call("PUT", org+"/members/"+admin.id, admin.token, role("owner")), 403, "FORBIDDEN")
		a.want(a.call("DELETE", org+"/members/"+owner.id, admin.token, nil), 403, "FORBIDDEN")
		a.want(a.call("DELETE", org, admin.token, nil), 403, "FORBIDDEN")
		a.want(a.call("PUT", org+"/members/"+owner.id, owner.token, role("member")), 409, "LAST_OWNER")
		a.want(a.call("DELETE", org+"/members/"+owner.id, owner.token, nil), 409, "LAST_OWNER")
		a.want(a.call("DELETE", "/auth/account", owner.token, nil), 409, "OWNER_REQUIRED")
		a.want(a.call("DELETE", org+"/members/"+viewer.id, viewer.token, nil), 204, "")
	})

	run("of two owners who leave at the same moment, one stays", func() {
		steps := []func(u testUser, org string) response{
			func(u testUser, org string) response {
				return a.call("PUT", org+"/members/"+u.id, u.token, map[string]string{"role": "member"})
			},
			func(u testUser, org string) response { return a.call("DELETE", org+"/members/"+u.id, u.token, nil) },
			func(u testUser, _ string) response { return a.call("DELETE", "/auth/account", u.token, nil) },
		}
		for _, step := range steps {
			for range 10 {
				owners, guest := []testUser{a.register(""), a.register("")}, a.register("")
				a.join(owners[0], owners[1], "admin")
				a.join(owners[0], guest, "member")
				org := "/tenants/" + owners[0].tenant
				a.want(a.call("PUT", org+"/members/"+owners[1].id, owners[0].token, map[string]string{"role": "owner"}), 204, "")
				codes := make([]int, 2)
				var wg sync.WaitGroup
				for i, u := range owners {
					wg.Go(func() { codes[i] = step(u, org).status })
				}
				wg.Wait()
				slices.Sort(codes)
				if !slices.Equal(codes, []int{204, 409}) {
					a.t.Errorf("answers %v, want 204 and 409", codes)
				}
			}
		}
	})

	run("a new user counts as active", func() {
		u := a.register("")
		r := a.call("GET", "/dashboard", u.token, nil)
		a.want(r, 200, "")
		if r.body["activeMembers"] != 1.0 {
			a.t.Errorf("activeMembers = %v, want 1", r.body["activeMembers"])
		}
	})

	run("seat limit of the free plan", func() {
		owner := a.register("")
		invite := func(i int) response {
			return a.invite(owner, owner.tenant, fmt.Sprintf("seat%d@example.com", i), "")
		}
		for i := 1; i <= 4; i++ {
			a.want(invite(i), 201, "")
		}
		a.want(invite(5), 402, "SEAT_LIMIT")
		a.want(invite(4), 201, "") // a new link for the same address takes no other seat
		a.want(a.call("POST", "/billing/subscribe", owner.token, map[string]string{"planId": "starter"}), 200, "")
		a.want(invite(5), 201, "")
	})

	run("a canceled plan ends with its period, the others renew", func() {
		owner := a.register("")
		over := func(canceled bool) {
			a.sql(`UPDATE subscriptions SET created_at = '2026-01-31T10:00:00Z', current_period_start = '2026-01-31T10:00:00Z',
				current_period_end = '2026-02-28T10:00:00Z', cancel_at_period_end = $2 WHERE tenant_id = $1`, owner.tenant, canceled)
		}
		get := func(path string) response { return a.call("GET", path, owner.token, nil) }
		a.want(a.call("POST", "/billing/subscribe", owner.token, map[string]string{"planId": "pro"}), 200, "")

		over(false)
		sub := get("/billing/subscription")
		start, _ := time.Parse(time.RFC3339, sub.body["currentPeriodStart"].(string))
		end, _ := time.Parse(time.RFC3339, sub.body["currentPeriodEnd"].(string))
		if now := time.Now(); sub.body["planId"] != "pro" || start.After(now) || !end.After(now) {
			a.t.Errorf("subscription = %v", sub.body)
		}

		for range 5 {
			a.join(owner, a.register(""), "member")
		}
		over(true)
		a.want(a.invite(owner, owner.tenant, "late-guest@example.com", "member"), 402, "SEAT_LIMIT")
		if sub := get("/billing/subscription"); sub.status != 200 || sub.body != nil {
			a.t.Errorf("subscription = %v, want none", sub.body)
		}
		if plan := get("/tenants/" + owner.tenant).body["plan"]; plan != "free" {
			a.t.Errorf("plan = %v, want free", plan)
		}
		a.want(a.call("POST", "/billing/subscription/resume", owner.token, nil), 404, "NO_SUBSCRIPTION")
	})

	run("names, settings and the audit log have a limit", func() {
		u := a.register("")
		long := strings.Repeat("ก", 101)
		put := func(body any) response { return a.call("PUT", "/tenants/"+u.tenant, u.token, body) }
		for _, r := range []response{
			a.call("PUT", "/auth/profile", u.token, map[string]string{"name": long}),
			a.call("POST", "/tenants", u.token, map[string]string{"name": long, "slug": "long-name"}),
			put(map[string]string{"name": long}),
			put(map[string]any{"settings": map[string]string{"text": strings.Repeat("x", 5000)}}),
			put(map[string]string{"logoUrl": "javascript:alert(1)"}),
		} {
			a.want(r, 422, "VALIDATION_ERROR")
		}
		a.want(put(map[string]any{"name": long[len("ก"):], "settings": map[string]string{"text": strings.Repeat("x", 3000)}}), 200, "")
		a.want(put(map[string]any{"settings": map[string]string{"more": strings.Repeat("x", 3000)}}), 422, "VALIDATION_ERROR")
	})

	run("the list of organizations: search, status and plan", func() {
		boss, other := a.register(""), a.register("")
		a.sql(`UPDATE users SET is_platform_admin = TRUE WHERE id = $1`, boss.id)
		a.want(a.call("PUT", "/tenants/"+other.tenant, other.token, map[string]string{"name": "Exactly 100%_ coffee"}), 200, "")
		a.want(a.call("POST", "/billing/subscribe", other.token, map[string]string{"planId": "enterprise"}), 200, "")
		for query, want := range map[string]float64{
			"search=100%25_": 1, "search=100%25x": 0, "plan=enterprise": 1, "plan=enterprise&status=suspended": 0,
		} {
			r := a.call("GET", "/tenants?"+query, boss.token, nil)
			a.want(r, 200, "")
			if r.body["total"] != want {
				a.t.Errorf("%s finds %v, want %v", query, r.body["total"], want)
			}
		}
		a.want(a.call("GET", "/tenants?page=99999999999999999999", boss.token, nil), 200, "")
	})

	run("an invitation is a link that works once", func() {
		owner := a.register("")
		token := a.link(owner, "Invited@Example.com", "viewer")
		if len(token) != 64 {
			a.t.Errorf("token %q, want 64 characters", token)
		}
		a.wantInvitations(owner, "invited@example.com viewer open")
		a.wantMembers(owner, 1)
		seen := a.lookup(token)
		a.want(seen, 200, "")
		if seen.body["tenantName"] != owner.slug || seen.body["role"] != "viewer" {
			a.t.Errorf("lookup = %v", seen.body)
		}
		a.want(a.call("POST", "/invitations/accept", "", map[string]string{"token": token}), 401, "UNAUTHORIZED")
		a.want(a.accept(owner, token), 409, "ALREADY_MEMBER")

		guest := a.register("")
		a.want(a.accept(guest, token), 200, "")
		a.want(a.call("GET", "/tenants/"+owner.tenant, guest.token, nil), 200, "")
		a.want(a.accept(a.register(""), token), 404, "INVITATION_INVALID")
		a.want(a.lookup(token), 404, "INVITATION_INVALID")
		a.wantInvitations(owner)
		a.want(a.invite(owner, owner.tenant, guest.email, "member"), 409, "ALREADY_MEMBER")
	})

	run("two people with the same link: only one gets in", func() {
		owner := a.register("")
		token := a.link(owner, "race@example.com", "member")
		codes := make([]int, 6)
		var wg sync.WaitGroup
		for i := range codes {
			u := a.register("")
			wg.Go(func() { codes[i] = a.accept(u, token).status })
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{200, 404, 404, 404, 404, 404}) {
			a.t.Errorf("answers %v, want one 200", codes)
		}
		a.wantMembers(owner, 2)
	})

	run("the last seat goes to one person only", func() {
		owner := a.register("")
		var tokens []string
		for i := range 4 {
			tokens = append(tokens, a.link(owner, fmt.Sprintf("last%d@example.com", i), "member"))
		}
		for _, token := range tokens[:2] {
			a.want(a.accept(a.register(""), token), 200, "")
		}
		a.sql(`INSERT INTO tenant_members (tenant_id, user_id, role) VALUES ($1, $2, 'member')`, owner.tenant, a.register("").id)
		codes := make([]int, 2)
		var wg sync.WaitGroup
		for i := range codes {
			u := a.register("")
			wg.Go(func() { codes[i] = a.accept(u, tokens[2+i]).status })
		}
		wg.Wait()
		slices.Sort(codes)
		if !slices.Equal(codes, []int{200, 402}) {
			a.t.Errorf("answers %v, want 200 and 402", codes)
		}
		a.wantMembers(owner, 5)
	})

	run("knowing the invited address is not enough", func() {
		owner := a.register("")
		a.link(owner, "boss@example.com", "admin")
		stranger := a.register("boss@example.com")
		a.want(a.call("GET", "/tenants/"+owner.tenant, stranger.token, nil), 404, "NOT_FOUND")
		for _, token := range []string{"", "boss@example.com", strings.Repeat("0", 64)} {
			a.want(a.accept(stranger, token), 404, "INVITATION_INVALID")
			a.want(a.lookup(token), 404, "INVITATION_INVALID")
		}
	})

	run("expired, replaced and withdrawn links do not work", func() {
		owner, guest := a.register(""), a.register("")
		first := a.link(owner, "late@example.com", "member")
		second := a.link(owner, "late@example.com", "admin")
		a.want(a.accept(guest, first), 404, "INVITATION_INVALID")
		a.wantInvitations(owner, "late@example.com admin open")

		a.sql(`UPDATE invitations SET expires_at = NOW() - INTERVAL '1 second' WHERE tenant_id = $1`, owner.tenant)
		a.want(a.accept(guest, second), 410, "INVITATION_EXPIRED")
		a.want(a.lookup(second), 410, "INVITATION_EXPIRED")
		a.wantInvitations(owner, "late@example.com admin expired")

		third := a.link(owner, "late@example.com", "member")
		_, ids := a.invitations(owner)
		path := "/tenants/" + owner.tenant + "/invitations/" + ids[0]
		a.want(a.call("DELETE", path, guest.token, nil), 404, "NOT_FOUND")
		a.want(a.call("DELETE", path, owner.token, nil), 204, "")
		a.want(a.call("DELETE", path, owner.token, nil), 404, "NOT_FOUND")
		a.want(a.accept(guest, third), 404, "INVITATION_INVALID")
	})

	run("only owners and admins invite; their links end with their role", func() {
		owner, admin, viewer := a.register(""), a.register(""), a.register("")
		a.join(owner, admin, "admin")
		a.join(owner, viewer, "viewer")
		a.want(a.call("GET", "/tenants/"+owner.tenant+"/invitations", viewer.token, nil), 403, "FORBIDDEN")
		a.want(a.invite(viewer, owner.tenant, "x@example.com", "member"), 403, "FORBIDDEN")
		made := a.invite(admin, owner.tenant, "friend@example.com", "admin")
		a.want(made, 201, "")
		a.want(a.call("DELETE", "/tenants/"+owner.tenant+"/members/"+admin.id, owner.token, nil), 204, "")
		a.want(a.accept(admin, made.body["token"].(string)), 404, "INVITATION_INVALID")
		a.wantInvitations(owner, "friend@example.com admin no_link")
	})

	run("an invitation from before the links needs a new link", func() {
		owner := a.register("")
		a.oldInvitation(owner, "old1@example.com", "admin")
		old2 := a.oldInvitation(owner, "old2@example.com", "member")
		open := []string{"old1@example.com admin no_link", "old2@example.com member no_link"}
		a.wantInvitations(owner, open...)
		a.wantMembers(owner, 1)

		// Registering with the address works, but gives no role; the team still sees the invitation.
		stranger := a.register("old1@example.com")
		a.want(a.call("GET", "/tenants/"+owner.tenant, stranger.token, nil), 404, "NOT_FOUND")
		a.wantInvitations(owner, open...)

		a.join(owner, stranger, "viewer")
		a.wantInvitations(owner, open[1])
		a.want(a.call("DELETE", "/tenants/"+owner.tenant+"/invitations/"+old2, owner.token, nil), 204, "")
		a.wantInvitations(owner)
	})

	run("a suspended organization is closed to its members until a platform admin lifts it", func() {
		owner, guest, boss := a.register(""), a.register(""), a.register("")
		a.join(owner, guest, "admin")
		token := a.link(owner, "later@example.com", "member")
		a.sql(`UPDATE users SET is_platform_admin = TRUE WHERE id = $1`, boss.id)
		org := "/tenants/" + owner.tenant
		name := map[string]string{"name": "renamed"}
		pro := map[string]string{"planId": "pro"}
		routes := []struct {
			method, path string
			body         any
		}{
			{"GET", org, nil}, {"PUT", org, name}, {"DELETE", org, nil},
			{"GET", org + "/members", nil}, {"POST", org + "/members/invite", map[string]string{"email": "x@example.com"}},
			{"PUT", org + "/members/" + guest.id, map[string]string{"role": "viewer"}}, {"DELETE", org + "/members/" + guest.id, nil},
			{"GET", org + "/invitations", nil}, {"GET", "/dashboard", nil},
			{"GET", "/billing/subscription", nil}, {"POST", "/billing/subscribe", pro}, {"PUT", "/billing/subscription", pro},
			{"POST", "/billing/subscription/cancel", nil}, {"POST", "/billing/subscription/resume", nil},
			{"GET", "/billing/invoices", nil}, {"GET", "/billing/usage", nil},
		}
		a.want(a.call("POST", org+"/suspend", boss.token, nil), 204, "")
		for _, u := range []testUser{owner, guest} {
			for _, x := range routes {
				if r := a.callIn(owner.tenant, x.method, x.path, u.token, x.body); r.status != 403 || r.body["code"] != "TENANT_SUSPENDED" {
					a.t.Errorf("%s %s: %d %v, want 403 TENANT_SUSPENDED", x.method, x.path, r.status, r.body)
				}
			}
			a.want(a.call("POST", org+"/activate", u.token, nil), 403, "FORBIDDEN")
		}
		a.want(a.call("GET", "/dashboard", owner.token, nil), 403, "TENANT_SUSPENDED") // without the header too
		a.want(a.lookup(token), 403, "TENANT_SUSPENDED")
		a.want(a.accept(a.register(""), token), 403, "TENANT_SUSPENDED")

		// The account and the other organizations keep working; the list names the suspended one, no more.
		a.want(a.call("GET", "/auth/me", guest.token, nil), 200, "")
		a.want(a.call("GET", "/dashboard", guest.token, nil), 200, "")
		for _, x := range a.call("GET", "/tenants", owner.token, nil).body["data"].([]any) {
			if t := x.(map[string]any); t["status"] != "suspended" || t["name"] != owner.slug || t["userCount"] != 0.0 || t["ownerId"] != "" {
				a.t.Errorf("list shows %v", t)
			}
		}

		// The platform admin still sees everything and lifts it.
		if n := len(a.call("GET", org+"/members", boss.token, nil).list); n != 2 {
			a.t.Errorf("the platform admin sees %d members, want 2", n)
		}
		a.want(a.call("POST", org+"/activate", boss.token, nil), 204, "")
		a.want(a.call("GET", org, owner.token, nil), 200, "")
		a.want(a.callIn(owner.tenant, "GET", "/dashboard", guest.token, nil), 200, "")
		a.want(a.accept(a.register(""), token), 200, "")
	})

	run("the admin area is for platform admins only", func() {
		u := a.register("")
		a.want(a.call("GET", "/admin/stats", u.token, nil), 403, "FORBIDDEN")
		a.want(a.call("GET", "/admin/users", u.token, nil), 403, "FORBIDDEN")
		a.want(a.call("GET", "/admin/audit", u.token, nil), 403, "FORBIDDEN")
		a.want(a.call("POST", "/tenants/"+u.tenant+"/suspend", u.token, nil), 403, "FORBIDDEN")
		a.sql(`UPDATE users SET is_platform_admin = TRUE WHERE id = $1`, u.id)
		a.want(a.call("POST", "/tenants/"+u.tenant+"/suspend", u.token, nil), 204, "")
	})

	run("broken addresses", func() {
		u := a.register("")
		a.want(a.call("GET", "/tenants/%E0%A4", u.token, nil), 404, "NOT_FOUND")
		a.want(a.call("GET", "/nothing-here", "", nil), 404, "NOT_FOUND")
	})
}
