// Package audit provides structured audit logging for CloudHive. It captures
// every significant action performed by users, admins, system processes, and API
// keys. Entries are buffered in memory and periodically flushed to the database
// in batch inserts for performance.
package audit

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ActorType enumerates the kinds of actors that can generate audit entries.
type ActorType string

const (
	ActorUser   ActorType = "user"
	ActorAdmin  ActorType = "admin"
	ActorSystem ActorType = "system"
	ActorAPIKey ActorType = "api_key"
)

// AuditEntry represents a single auditable event.
type AuditEntry struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	ActorID      string          `json:"actor_id"`
	ActorType    ActorType       `json:"actor_type"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	Changes      json.RawMessage `json:"changes,omitempty"`
	IPAddress    string          `json:"ip_address"`
	UserAgent    string          `json:"user_agent"`
	Timestamp    time.Time       `json:"timestamp"`
}

// AuditFilter holds query parameters for filtering audit entries.
type AuditFilter struct {
	TenantID     string    `json:"tenant_id"`
	ActorID      string    `json:"actor_id"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	From         time.Time `json:"from"`
	To           time.Time `json:"to"`
	Page         int       `json:"page"`
	PerPage      int       `json:"per_page"`
}

// AuditService manages audit logging with background flushing.
type AuditService struct {
	db          *pgxpool.Pool
	mu          sync.Mutex
	buffer      []AuditEntry
	bufferSize  int
	flushTicker *time.Ticker
	done        chan struct{}
}

// NewAuditService creates an AuditService that flushes buffered entries to the
// database at the given interval or when the buffer reaches bufferSize.
func NewAuditService(db *pgxpool.Pool, flushInterval time.Duration, bufferSize int) *AuditService {
	if bufferSize <= 0 {
		bufferSize = 100
	}
	if flushInterval <= 0 {
		flushInterval = 5 * time.Second
	}

	s := &AuditService{
		db:          db,
		buffer:      make([]AuditEntry, 0, bufferSize),
		bufferSize:  bufferSize,
		flushTicker: time.NewTicker(flushInterval),
		done:        make(chan struct{}),
	}

	go s.backgroundFlush()
	return s
}

// backgroundFlush runs in a goroutine and periodically flushes the buffer.
func (s *AuditService) backgroundFlush() {
	for {
		select {
		case <-s.flushTicker.C:
			if err := s.Flush(context.Background()); err != nil {
				// Log error but keep running; entries remain in buffer.
				_ = err
			}
		case <-s.done:
			// Final flush on shutdown.
			_ = s.Flush(context.Background())
			return
		}
	}
}

// Log adds an audit entry to the buffer. If the buffer is full, a flush is
// triggered synchronously.
func (s *AuditService) Log(entry AuditEntry) {
	if entry.Timestamp.IsZero() {
		entry.Timestamp = time.Now()
	}

	s.mu.Lock()
	s.buffer = append(s.buffer, entry)
	shouldFlush := len(s.buffer) >= s.bufferSize
	s.mu.Unlock()

	if shouldFlush {
		_ = s.Flush(context.Background())
	}
}

// Flush writes all buffered entries to the database in a single batch insert.
func (s *AuditService) Flush(ctx context.Context) error {
	s.mu.Lock()
	if len(s.buffer) == 0 {
		s.mu.Unlock()
		return nil
	}
	entries := make([]AuditEntry, len(s.buffer))
	copy(entries, s.buffer)
	s.buffer = s.buffer[:0]
	s.mu.Unlock()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		// Put entries back in buffer.
		s.mu.Lock()
		s.buffer = append(entries, s.buffer...)
		s.mu.Unlock()
		return fmt.Errorf("audit: begin flush tx: %w", err)
	}

	for _, e := range entries {
		_, err := tx.Exec(ctx,
			`INSERT INTO audit_log (id, tenant_id, actor_id, actor_type, action, resource_type, resource_id, changes, ip_address, user_agent, timestamp)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			e.ID, e.TenantID, e.ActorID, e.ActorType, e.Action,
			e.ResourceType, e.ResourceID, e.Changes,
			e.IPAddress, e.UserAgent, e.Timestamp,
		)
		if err != nil {
			_ = tx.Rollback(ctx)
			// Re-queue failed entries.
			s.mu.Lock()
			s.buffer = append(entries, s.buffer...)
			s.mu.Unlock()
			return fmt.Errorf("audit: insert entry %s: %w", e.ID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		s.mu.Lock()
		s.buffer = append(entries, s.buffer...)
		s.mu.Unlock()
		return fmt.Errorf("audit: commit flush: %w", err)
	}

	return nil
}

// Query retrieves audit entries matching the given filter. Returns the matching
// entries and the total count for pagination.
func (s *AuditService) Query(ctx context.Context, filter AuditFilter) ([]AuditEntry, int, error) {
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.PerPage <= 0 {
		filter.PerPage = 50
	}
	if filter.PerPage > 500 {
		filter.PerPage = 500
	}

	where, args := buildWhereClause(filter)
	offset := (filter.Page - 1) * filter.PerPage

	// Count total.
	var total int
	countSQL := "SELECT COUNT(*) FROM audit_log" + where
	if err := s.db.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("audit: count query: %w", err)
	}

	// Fetch page.
	args = append(args, filter.PerPage, offset)
	querySQL := fmt.Sprintf(
		"SELECT id, tenant_id, actor_id, actor_type, action, resource_type, resource_id, changes, ip_address, user_agent, timestamp FROM audit_log%s ORDER BY timestamp DESC LIMIT $%d OFFSET $%d",
		where, len(args)-1, len(args),
	)

	rows, err := s.db.Query(ctx, querySQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("audit: query: %w", err)
	}
	defer rows.Close()

	var entries []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TenantID, &e.ActorID, &e.ActorType, &e.Action, &e.ResourceType, &e.ResourceID, &e.Changes, &e.IPAddress, &e.UserAgent, &e.Timestamp); err != nil {
			return nil, 0, fmt.Errorf("audit: scan row: %w", err)
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("audit: rows iteration: %w", err)
	}

	return entries, total, nil
}

// buildWhereClause dynamically constructs a SQL WHERE clause from the filter.
func buildWhereClause(f AuditFilter) (string, []interface{}) {
	var conditions []string
	var args []interface{}
	idx := 1

	addCond := func(col, val string) {
		conditions = append(conditions, fmt.Sprintf("%s = $%d", col, idx))
		args = append(args, val)
		idx++
	}

	if f.TenantID != "" {
		addCond("tenant_id", f.TenantID)
	}
	if f.ActorID != "" {
		addCond("actor_id", f.ActorID)
	}
	if f.Action != "" {
		addCond("action", f.Action)
	}
	if f.ResourceType != "" {
		addCond("resource_type", f.ResourceType)
	}
	if f.ResourceID != "" {
		addCond("resource_id", f.ResourceID)
	}
	if !f.From.IsZero() {
		conditions = append(conditions, fmt.Sprintf("timestamp >= $%d", idx))
		args = append(args, f.From)
		idx++
	}
	if !f.To.IsZero() {
		conditions = append(conditions, fmt.Sprintf("timestamp <= $%d", idx))
		args = append(args, f.To)
		idx++
	}

	if len(conditions) == 0 {
		return "", nil
	}

	where := " WHERE "
	for i, c := range conditions {
		if i > 0 {
			where += " AND "
		}
		where += c
	}
	return where, args
}

// GetByResource returns all audit entries for a specific resource.
func (s *AuditService) GetByResource(ctx context.Context, resourceType, resourceID string) ([]AuditEntry, error) {
	entries, _, err := s.Query(ctx, AuditFilter{
		ResourceType: resourceType,
		ResourceID:   resourceID,
		PerPage:      500,
	})
	return entries, err
}

// GetByActor returns all audit entries for a specific actor.
func (s *AuditService) GetByActor(ctx context.Context, actorID string) ([]AuditEntry, error) {
	entries, _, err := s.Query(ctx, AuditFilter{
		ActorID: actorID,
		PerPage: 500,
	})
	return entries, err
}

// Export generates a CSV export of audit entries for a tenant within the given
// time range. The format parameter is reserved for future use (e.g., "json");
// currently only CSV is supported.
func (s *AuditService) Export(ctx context.Context, tenantID string, from, to time.Time, format string) ([]byte, error) {
	entries, _, err := s.Query(ctx, AuditFilter{
		TenantID: tenantID,
		From:     from,
		To:       to,
		PerPage:  500,
	})
	if err != nil {
		return nil, fmt.Errorf("audit: export query: %w", err)
	}

	switch format {
	case "json":
		return json.Marshal(entries)
	default:
		return s.exportCSV(entries)
	}
}

// exportCSV serializes audit entries as CSV bytes.
func (s *AuditService) exportCSV(entries []AuditEntry) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{"id", "tenant_id", "actor_id", "actor_type", "action", "resource_type", "resource_id", "changes", "ip_address", "user_agent", "timestamp"}
	if err := w.Write(header); err != nil {
		return nil, fmt.Errorf("audit: csv header: %w", err)
	}

	for _, e := range entries {
		record := []string{
			e.ID,
			e.TenantID,
			e.ActorID,
			string(e.ActorType),
			e.Action,
			e.ResourceType,
			e.ResourceID,
			string(e.Changes),
			e.IPAddress,
			e.UserAgent,
			e.Timestamp.Format(time.RFC3339),
		}
		if err := w.Write(record); err != nil {
			return nil, fmt.Errorf("audit: csv row: %w", err)
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("audit: csv flush: %w", err)
	}

	return buf.Bytes(), nil
}

// Close stops the background flush goroutine and performs a final flush.
func (s *AuditService) Close() {
	s.flushTicker.Stop()
	close(s.done)
}

// BufferLen returns the current number of entries waiting to be flushed.
// Useful for monitoring and health checks.
func (s *AuditService) BufferLen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.buffer)
}

// PendingCount is an alias for BufferLen, exposed for the admin dashboard.
func (s *AuditService) PendingCount() int {
	return s.BufferLen()
}

// helper to avoid unused import of strconv
var _ = strconv.Itoa
