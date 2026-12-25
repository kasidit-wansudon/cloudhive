package main

// These tests run the /api/v1 handlers against a real PostgreSQL server. They need the
// DB_* variables (set in ci.yml, see README) and are skipped without them. Each run
// creates its own database and drops it afterwards. worker/test/api.test.mjs checks the
// same rules on the Cloudflare Worker.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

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
}

func (a *testAPI) call(method, path, token string, body any) response {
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
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	r := response{status: rec.Code}
	_ = json.Unmarshal(rec.Body.Bytes(), &r.body) // stays nil for lists and empty answers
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

func (a *testAPI) join(owner testUser, email, role string) {
	a.t.Helper()
	a.want(a.call("POST", "/tenants/"+owner.tenant+"/members/invite", owner.token,
		map[string]string{"email": email, "role": role}), http.StatusCreated, "")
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
		a.want(refresh(u.refresh), 401, "UNAUTHORIZED")
		next, _ := first.body["refreshToken"].(string)
		a.want(refresh(next), 401, "UNAUTHORIZED") // reuse ends the whole session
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
		a.join(owner, admin.email, "admin")
		a.join(owner, viewer.email, "viewer")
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
			return a.call("POST", "/tenants/"+owner.tenant+"/members/invite", owner.token,
				map[string]string{"email": fmt.Sprintf("seat%d@example.com", i)})
		}
		for i := 1; i <= 4; i++ {
			a.want(invite(i), 201, "")
		}
		a.want(invite(5), 402, "SEAT_LIMIT")
		a.want(a.call("POST", "/billing/subscribe", owner.token, map[string]string{"planId": "starter"}), 200, "")
		a.want(invite(5), 201, "")
	})

	run("an invited address becomes a member after registering", func() {
		owner := a.register("")
		a.join(owner, "invited@example.com", "member")
		u := a.register("invited@example.com")
		a.want(a.call("GET", "/tenants/"+owner.tenant, u.token, nil), 200, "")
	})

	run("the admin area is for platform admins only", func() {
		u := a.register("")
		a.want(a.call("GET", "/admin/stats", u.token, nil), 403, "FORBIDDEN")
		a.want(a.call("GET", "/admin/users", u.token, nil), 403, "FORBIDDEN")
		a.want(a.call("GET", "/admin/audit", u.token, nil), 403, "FORBIDDEN")
		a.want(a.call("POST", "/tenants/"+u.tenant+"/suspend", u.token, nil), 403, "FORBIDDEN")
		if _, err := a.pool.Exec(context.Background(), `UPDATE users SET is_platform_admin = TRUE WHERE id = $1`, u.id); err != nil {
			a.t.Fatal(err)
		}
		a.want(a.call("POST", "/tenants/"+u.tenant+"/suspend", u.token, nil), 204, "")
	})

	run("broken addresses", func() {
		u := a.register("")
		a.want(a.call("GET", "/tenants/%E0%A4", u.token, nil), 404, "NOT_FOUND")
		a.want(a.call("GET", "/nothing-here", "", nil), 404, "NOT_FOUND")
	})
}
