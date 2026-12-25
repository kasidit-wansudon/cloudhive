package isolation

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// slugPattern restricts tenant slugs to safe identifiers.
var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,62}$`)

// Isolator defines the contract for multi-tenant data isolation strategies.
type Isolator interface {
	// EnsureSchema guarantees that a dedicated schema exists for the tenant.
	EnsureSchema(ctx context.Context, tenantSlug string) error
	// MigrateSchema applies the given migration files inside the tenant schema.
	MigrateSchema(ctx context.Context, tenantSlug string, migrationsDir string) error
	// QueryWithTenant executes a query scoped to the specified tenant.
	QueryWithTenant(ctx context.Context, tenantID string, query string, args ...any) (*sql.Rows, error)
}

// ---------- Schema-per-tenant isolation ----------

// SchemaIsolator implements Isolator by giving every tenant its own
// PostgreSQL schema (e.g. "tenant_acme").
type SchemaIsolator struct {
	DB           *sql.DB
	SchemaPrefix string // default "tenant_"
}

// NewSchemaIsolator creates a SchemaIsolator with sensible defaults.
func NewSchemaIsolator(db *sql.DB) *SchemaIsolator {
	return &SchemaIsolator{DB: db, SchemaPrefix: "tenant_"}
}

func (s *SchemaIsolator) schemaName(slug string) string {
	return s.SchemaPrefix + slug
}

func (s *SchemaIsolator) validateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("isolation: invalid tenant slug %q", slug)
	}
	return nil
}

// EnsureSchema creates the tenant schema if it does not already exist.
func (s *SchemaIsolator) EnsureSchema(ctx context.Context, tenantSlug string) error {
	if err := s.validateSlug(tenantSlug); err != nil {
		return err
	}
	schema := s.schemaName(tenantSlug)
	_, err := s.DB.ExecContext(ctx, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", quoteIdent(schema)))
	if err != nil {
		return fmt.Errorf("isolation: create schema %s: %w", schema, err)
	}
	return nil
}

// CreateTenantSchema creates a new schema and returns an error if it exists.
func (s *SchemaIsolator) CreateTenantSchema(ctx context.Context, slug string) error {
	if err := s.validateSlug(slug); err != nil {
		return err
	}
	schema := s.schemaName(slug)
	_, err := s.DB.ExecContext(ctx, fmt.Sprintf("CREATE SCHEMA %s", quoteIdent(schema)))
	if err != nil {
		return fmt.Errorf("isolation: create schema %s: %w", schema, err)
	}
	return nil
}

// DropTenantSchema removes the tenant schema and all objects inside it.
func (s *SchemaIsolator) DropTenantSchema(ctx context.Context, slug string) error {
	if err := s.validateSlug(slug); err != nil {
		return err
	}
	schema := s.schemaName(slug)
	_, err := s.DB.ExecContext(ctx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", quoteIdent(schema)))
	if err != nil {
		return fmt.Errorf("isolation: drop schema %s: %w", schema, err)
	}
	return nil
}

// SetSearchPath sets the PostgreSQL search_path for the connection obtained
// from the context so that subsequent unqualified queries hit the tenant
// schema first.
func (s *SchemaIsolator) SetSearchPath(ctx context.Context, conn *sql.Conn, slug string) error {
	if err := s.validateSlug(slug); err != nil {
		return err
	}
	schema := s.schemaName(slug)
	_, err := conn.ExecContext(ctx, fmt.Sprintf("SET search_path TO %s, public", quoteIdent(schema)))
	if err != nil {
		return fmt.Errorf("isolation: set search_path to %s: %w", schema, err)
	}
	return nil
}

// MigrateSchema reads .sql files from the given directory, sorts them
// lexicographically, and executes them inside the tenant schema.
func (s *SchemaIsolator) MigrateSchema(ctx context.Context, tenantSlug string, migrationsDir string) error {
	if err := s.validateSlug(tenantSlug); err != nil {
		return err
	}
	if err := s.EnsureSchema(ctx, tenantSlug); err != nil {
		return err
	}

	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.sql"))
	if err != nil {
		return fmt.Errorf("isolation: glob migrations: %w", err)
	}
	sort.Strings(files)

	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("isolation: acquire connection: %w", err)
	}
	defer conn.Close()

	if err := s.SetSearchPath(ctx, conn, tenantSlug); err != nil {
		return err
	}

	for _, f := range files {
		body, err := fs.ReadFile(os.DirFS(migrationsDir), filepath.Base(f))
		if err != nil {
			return fmt.Errorf("isolation: read migration %s: %w", f, err)
		}
		if _, err := conn.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("isolation: execute migration %s: %w", filepath.Base(f), err)
		}
	}
	return nil
}

// RunMigrations is an alias kept for interface compatibility.
func (s *SchemaIsolator) RunMigrations(ctx context.Context, slug string, dir string) error {
	return s.MigrateSchema(ctx, slug, dir)
}

// QueryWithTenant executes a query inside the tenant schema by temporarily
// setting the search_path on a dedicated connection.
func (s *SchemaIsolator) QueryWithTenant(ctx context.Context, tenantID string, query string, args ...any) (*sql.Rows, error) {
	if err := s.validateSlug(tenantID); err != nil {
		return nil, err
	}
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("isolation: acquire connection: %w", err)
	}
	// Note: caller must close conn after consuming rows.

	if err := s.SetSearchPath(ctx, conn, tenantID); err != nil {
		_ = conn.Close()
		return nil, err
	}
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("isolation: query: %w", err)
	}
	return rows, nil
}

// ---------- Row-level isolation ----------

// RowIsolator implements tenant isolation by appending a WHERE tenant_id
// clause to every query.  Useful for shared-schema deployments.
type RowIsolator struct {
	DB *sql.DB
}

// NewRowIsolator creates a RowIsolator.
func NewRowIsolator(db *sql.DB) *RowIsolator {
	return &RowIsolator{DB: db}
}

// EnsureSchema is a no-op for row-level isolation.
func (r *RowIsolator) EnsureSchema(_ context.Context, _ string) error { return nil }

// MigrateSchema is a no-op for row-level isolation; the shared schema holds
// all migrations.
func (r *RowIsolator) MigrateSchema(_ context.Context, _ string, _ string) error { return nil }

// QueryWithTenant rewrites the query to include a tenant_id filter.
// It prepends the tenantID as the first positional argument.
func (r *RowIsolator) QueryWithTenant(ctx context.Context, tenantID string, query string, args ...any) (*sql.Rows, error) {
	scoped := injectTenantFilter(query, len(args)+1)
	args = append(args, tenantID)
	rows, err := r.DB.QueryContext(ctx, scoped, args...)
	if err != nil {
		return nil, fmt.Errorf("isolation/row: query: %w", err)
	}
	return rows, nil
}

// injectTenantFilter appends "AND tenant_id = $N" when a WHERE clause exists,
// otherwise appends "WHERE tenant_id = $N".
func injectTenantFilter(query string, paramIndex int) string {
	upper := strings.ToUpper(query)
	clause := fmt.Sprintf(" tenant_id = $%d", paramIndex)

	if strings.Contains(upper, "WHERE") {
		return query + " AND" + clause
	}
	return query + " WHERE" + clause
}

// ---------- TenantConnection wrapper ----------

// TenantConnection wraps a *sql.Conn and automatically sets the search_path
// for a specific tenant so all queries on this connection are scoped.
type TenantConnection struct {
	Conn   *sql.Conn
	Slug   string
	schema string
}

// NewTenantConnection acquires a connection from db and configures the
// search_path for the given tenant slug.
func NewTenantConnection(ctx context.Context, db *sql.DB, slug, schemaPrefix string) (*TenantConnection, error) {
	if !slugPattern.MatchString(slug) {
		return nil, fmt.Errorf("isolation: invalid tenant slug %q", slug)
	}
	if schemaPrefix == "" {
		schemaPrefix = "tenant_"
	}
	schema := schemaPrefix + slug

	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("isolation: acquire connection: %w", err)
	}

	if _, err := conn.ExecContext(ctx, fmt.Sprintf("SET search_path TO %s, public", quoteIdent(schema))); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("isolation: set search_path: %w", err)
	}

	return &TenantConnection{Conn: conn, Slug: slug, schema: schema}, nil
}

// Exec runs a statement on the tenant-scoped connection.
func (tc *TenantConnection) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return tc.Conn.ExecContext(ctx, query, args...)
}

// Query runs a query on the tenant-scoped connection.
func (tc *TenantConnection) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return tc.Conn.QueryContext(ctx, query, args...)
}

// QueryRow runs a single-row query on the tenant-scoped connection.
func (tc *TenantConnection) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return tc.Conn.QueryRowContext(ctx, query, args...)
}

// Close returns the underlying connection to the pool.
func (tc *TenantConnection) Close() error {
	return tc.Conn.Close()
}

// ---------- helpers ----------

// quoteIdent double-quotes a SQL identifier to prevent injection.
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
