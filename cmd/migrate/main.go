// Command migrate provides a CLI for running database migrations in CloudHive.
// It supports global schema migrations and per-tenant schema migrations.
//
// Usage:
//
//	migrate up                 Run all pending global migrations
//	migrate down [N]           Roll back the last N global migrations (default 1)
//	migrate status             Show applied and pending migrations
//	migrate create <name>      Create a new timestamped migration file
//	migrate tenant up <slug>   Run tenant-specific migrations for the given tenant
//	migrate tenant status      Show per-tenant migration status
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	globalMigrationsDir = "migrations"
	tenantMigrationsDir = "migrations/tenant"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	// Only writes files, so it needs no database.
	if os.Args[1] == "create" {
		if len(os.Args) < 3 {
			fatalf("usage: migrate create <name>")
		}
		runCreate(os.Args[2])
		return
	}

	dbURL := envStr("DATABASE_URL", "postgres://cloudhive:cloudhive@localhost:5432/cloudhive?sslmode=disable")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		fatalf("connect to database: %v", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		fatalf("database ping: %v", err)
	}

	cmd := os.Args[1]
	switch cmd {
	case "up":
		runUp(ctx, pool)
	case "down":
		n := 1
		if len(os.Args) > 2 {
			if v, err := strconv.Atoi(os.Args[2]); err == nil && v > 0 {
				n = v
			}
		}
		runDown(ctx, pool, n)
	case "status":
		runStatus(ctx, pool)
	case "tenant":
		if len(os.Args) < 3 {
			fatalf("usage: migrate tenant <up|status> [slug]")
		}
		runTenant(ctx, pool, os.Args[2:])
	default:
		fatalf("unknown command: %s", cmd)
	}
}

// ensureMigrationsTable creates the schema_migrations tracking table.
func ensureMigrationsTable(ctx context.Context, pool *pgxpool.Pool) {
	_, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`)
	if err != nil {
		fatalf("create migrations table: %v", err)
	}
}

// appliedVersions returns the set of already-applied migration versions.
func appliedVersions(ctx context.Context, pool *pgxpool.Pool) map[string]time.Time {
	ensureMigrationsTable(ctx, pool)
	rows, err := pool.Query(ctx, "SELECT version, applied_at FROM schema_migrations ORDER BY version")
	if err != nil {
		fatalf("query applied versions: %v", err)
	}
	defer rows.Close()

	applied := make(map[string]time.Time)
	for rows.Next() {
		var v string
		var at time.Time
		if err := rows.Scan(&v, &at); err != nil {
			fatalf("scan migration row: %v", err)
		}
		applied[v] = at
	}
	return applied
}

// migrationFiles returns sorted forward-migration filenames (*.sql, excluding *.down.sql).
func migrationFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		fatalf("read migrations dir: %v", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") && !strings.HasSuffix(e.Name(), ".down.sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	return files
}

func runUp(ctx context.Context, pool *pgxpool.Pool) {
	applied := appliedVersions(ctx, pool)
	files := migrationFiles(globalMigrationsDir)

	if len(files) == 0 {
		fmt.Println("no migration files found")
		return
	}

	pending := 0
	for _, f := range files {
		if _, ok := applied[f]; ok {
			continue
		}
		content, err := fs.ReadFile(os.DirFS(globalMigrationsDir), f)
		if err != nil {
			fatalf("read migration %s: %v", f, err)
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			fatalf("begin tx for %s: %v", f, err)
		}

		if _, err := tx.Exec(ctx, string(content)); err != nil {
			_ = tx.Rollback(ctx)
			fatalf("execute migration %s: %v", f, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", f); err != nil {
			_ = tx.Rollback(ctx)
			fatalf("record migration %s: %v", f, err)
		}
		if err := tx.Commit(ctx); err != nil {
			fatalf("commit migration %s: %v", f, err)
		}

		fmt.Printf("  applied: %s\n", f)
		pending++
	}

	if pending == 0 {
		fmt.Println("database is up to date")
	} else {
		fmt.Printf("applied %d migration(s)\n", pending)
	}
}

func runDown(ctx context.Context, pool *pgxpool.Pool, n int) {
	applied := appliedVersions(ctx, pool)

	// Sort applied versions in reverse order.
	var versions []string
	for v := range applied {
		versions = append(versions, v)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(versions)))

	if n > len(versions) {
		n = len(versions)
	}

	for i := 0; i < n; i++ {
		v := versions[i]
		// Look for a corresponding .down.sql file.
		downFile := strings.TrimSuffix(strings.TrimSuffix(v, ".sql"), ".up") + ".down.sql"

		if content, err := fs.ReadFile(os.DirFS(globalMigrationsDir), downFile); err == nil {
			if _, err := pool.Exec(ctx, string(content)); err != nil {
				fatalf("execute down migration %s: %v", downFile, err)
			}
		}

		if _, err := pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version = $1", v); err != nil {
			fatalf("remove migration record %s: %v", v, err)
		}
		fmt.Printf("  rolled back: %s\n", v)
	}

	fmt.Printf("rolled back %d migration(s)\n", n)
}

func runStatus(ctx context.Context, pool *pgxpool.Pool) {
	applied := appliedVersions(ctx, pool)
	files := migrationFiles(globalMigrationsDir)

	fmt.Printf("%-50s %-10s %s\n", "VERSION", "STATUS", "APPLIED AT")
	fmt.Println(strings.Repeat("-", 80))

	for _, f := range files {
		if at, ok := applied[f]; ok {
			fmt.Printf("%-50s %-10s %s\n", f, "applied", at.Format(time.RFC3339))
		} else {
			fmt.Printf("%-50s %-10s %s\n", f, "pending", "-")
		}
	}
}

func runCreate(name string) {
	// Sanitize the name.
	safe := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + 32 // lowercase
		}
		return '_'
	}, name)

	ts := time.Now().UTC().Format("20060102150405")
	filename := fmt.Sprintf("%s_%s.sql", ts, safe)

	if err := os.MkdirAll(globalMigrationsDir, 0o750); err != nil {
		fatalf("create migrations dir: %v", err)
	}
	dir, err := os.OpenRoot(globalMigrationsDir)
	if err != nil {
		fatalf("open migrations dir: %v", err)
	}
	defer dir.Close()

	content := fmt.Sprintf("-- Migration: %s\n-- Created: %s\n\n", name, time.Now().UTC().Format(time.RFC3339))
	if err := dir.WriteFile(filename, []byte(content), 0o600); err != nil {
		fatalf("create migration file: %v", err)
	}

	// Also create the down file.
	downFilename := fmt.Sprintf("%s_%s.down.sql", ts, safe)
	downContent := fmt.Sprintf("-- Rollback: %s\n-- Created: %s\n\n", name, time.Now().UTC().Format(time.RFC3339))
	if err := dir.WriteFile(downFilename, []byte(downContent), 0o600); err != nil {
		fatalf("create down migration file: %v", err)
	}

	fmt.Printf("created: %s\n", filepath.Join(globalMigrationsDir, filename))
	fmt.Printf("created: %s\n", filepath.Join(globalMigrationsDir, downFilename))
}

func runTenant(ctx context.Context, pool *pgxpool.Pool, args []string) {
	subcmd := args[0]

	switch subcmd {
	case "up":
		if len(args) < 2 {
			fatalf("usage: migrate tenant up <slug>")
		}
		slug := args[1]
		schema := "tenant_" + slug

		// Ensure the tenant schema exists.
		if _, err := pool.Exec(ctx, fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %q", schema)); err != nil {
			fatalf("create tenant schema: %v", err)
		}

		files := migrationFiles(tenantMigrationsDir)
		if len(files) == 0 {
			fmt.Println("no tenant migration files found")
			return
		}

		for _, f := range files {
			content, err := fs.ReadFile(os.DirFS(tenantMigrationsDir), f)
			if err != nil {
				fatalf("read tenant migration %s: %v", f, err)
			}

			// Execute within tenant schema.
			conn, err := pool.Acquire(ctx)
			if err != nil {
				fatalf("acquire conn: %v", err)
			}
			_, err = conn.Exec(ctx, fmt.Sprintf("SET search_path TO %q, public", schema))
			if err != nil {
				conn.Release()
				fatalf("set search_path: %v", err)
			}
			_, err = conn.Exec(ctx, string(content))
			conn.Release()
			if err != nil {
				fatalf("execute tenant migration %s: %v", f, err)
			}
			fmt.Printf("  applied to %s: %s\n", schema, f)
		}

	case "status":
		fmt.Println("tenant migration status:")
		files := migrationFiles(tenantMigrationsDir)
		for _, f := range files {
			fmt.Printf("  %s\n", f)
		}

	default:
		fatalf("unknown tenant subcommand: %s", subcmd)
	}
}

func printUsage() {
	fmt.Println(`CloudHive Migration Tool

Usage:
  migrate up                 Run all pending migrations
  migrate down [N]           Roll back the last N migrations (default 1)
  migrate status             Show migration status
  migrate create <name>      Create a new migration
  migrate tenant up <slug>   Run tenant-specific migrations
  migrate tenant status      Show tenant migration files

Environment:
  DATABASE_URL               PostgreSQL connection string`)
}

func fatalf(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(1)
}

func envStr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
