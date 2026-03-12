package audit

import (
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAuditEntryCreation(t *testing.T) {
	now := time.Now()
	entry := AuditEntry{
		ID:           "ae_1",
		TenantID:     "t1",
		ActorID:      "user_1",
		ActorType:    ActorUser,
		Action:       "create",
		ResourceType: "project",
		ResourceID:   "proj_1",
		IPAddress:    "192.168.1.1",
		UserAgent:    "TestAgent/1.0",
		Timestamp:    now,
	}

	if entry.ID != "ae_1" {
		t.Errorf("expected ID %q, got %q", "ae_1", entry.ID)
	}
	if entry.ActorType != ActorUser {
		t.Errorf("expected actor type %q, got %q", ActorUser, entry.ActorType)
	}
	if entry.Action != "create" {
		t.Errorf("expected action %q, got %q", "create", entry.Action)
	}
}

func TestActorTypeConstants(t *testing.T) {
	tests := []struct {
		actorType ActorType
		expected  string
	}{
		{ActorUser, "user"},
		{ActorAdmin, "admin"},
		{ActorSystem, "system"},
		{ActorAPIKey, "api_key"},
	}
	for _, tt := range tests {
		if string(tt.actorType) != tt.expected {
			t.Errorf("expected %q, got %q", tt.expected, tt.actorType)
		}
	}
}

func TestBuildWhereClauseEmpty(t *testing.T) {
	where, args := buildWhereClause(AuditFilter{})
	if where != "" {
		t.Errorf("expected empty where clause, got %q", where)
	}
	if len(args) != 0 {
		t.Errorf("expected 0 args, got %d", len(args))
	}
}

func TestBuildWhereClauseSingleField(t *testing.T) {
	where, args := buildWhereClause(AuditFilter{TenantID: "t1"})
	if !strings.Contains(where, "tenant_id = $1") {
		t.Errorf("expected tenant_id condition, got %q", where)
	}
	if len(args) != 1 || args[0] != "t1" {
		t.Errorf("expected args [t1], got %v", args)
	}
}

func TestBuildWhereClauseMultipleFields(t *testing.T) {
	where, args := buildWhereClause(AuditFilter{
		TenantID: "t1",
		ActorID:  "user_1",
		Action:   "delete",
	})
	if !strings.Contains(where, "tenant_id = $1") {
		t.Error("expected tenant_id condition")
	}
	if !strings.Contains(where, "actor_id = $2") {
		t.Error("expected actor_id condition")
	}
	if !strings.Contains(where, "action = $3") {
		t.Error("expected action condition")
	}
	if len(args) != 3 {
		t.Errorf("expected 3 args, got %d", len(args))
	}
}

func TestBuildWhereClauseTimeRange(t *testing.T) {
	now := time.Now()
	from := now.Add(-24 * time.Hour)
	where, args := buildWhereClause(AuditFilter{
		TenantID: "t1",
		From:     from,
		To:       now,
	})
	if !strings.Contains(where, "timestamp >= $2") {
		t.Error("expected timestamp >= condition")
	}
	if !strings.Contains(where, "timestamp <= $3") {
		t.Error("expected timestamp <= condition")
	}
	if len(args) != 3 {
		t.Errorf("expected 3 args, got %d", len(args))
	}
}

func TestExportCSVFormat(t *testing.T) {
	svc := &AuditService{}
	now := time.Now().UTC()
	entries := []AuditEntry{
		{
			ID:           "ae_1",
			TenantID:     "t1",
			ActorID:      "user_1",
			ActorType:    ActorUser,
			Action:       "create",
			ResourceType: "project",
			ResourceID:   "proj_1",
			Changes:      json.RawMessage(`{"name":"new"}`),
			IPAddress:    "10.0.0.1",
			UserAgent:    "TestAgent",
			Timestamp:    now,
		},
	}

	data, err := svc.exportCSV(entries)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	reader := csv.NewReader(strings.NewReader(string(data)))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("failed to parse CSV: %v", err)
	}

	// Header + 1 data row
	if len(records) != 2 {
		t.Fatalf("expected 2 rows (header + 1 data), got %d", len(records))
	}

	header := records[0]
	expectedHeader := []string{"id", "tenant_id", "actor_id", "actor_type", "action", "resource_type", "resource_id", "changes", "ip_address", "user_agent", "timestamp"}
	if len(header) != len(expectedHeader) {
		t.Fatalf("expected %d columns, got %d", len(expectedHeader), len(header))
	}
	for i, col := range expectedHeader {
		if header[i] != col {
			t.Errorf("expected column %d to be %q, got %q", i, col, header[i])
		}
	}

	row := records[1]
	if row[0] != "ae_1" {
		t.Errorf("expected ID %q, got %q", "ae_1", row[0])
	}
	if row[3] != "user" {
		t.Errorf("expected actor type %q, got %q", "user", row[3])
	}
}

func TestExportCSVMultipleEntries(t *testing.T) {
	svc := &AuditService{}
	now := time.Now().UTC()
	entries := []AuditEntry{
		{ID: "ae_1", TenantID: "t1", ActorType: ActorUser, Action: "create", Timestamp: now},
		{ID: "ae_2", TenantID: "t1", ActorType: ActorAdmin, Action: "update", Timestamp: now},
		{ID: "ae_3", TenantID: "t1", ActorType: ActorSystem, Action: "delete", Timestamp: now},
	}

	data, err := svc.exportCSV(entries)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	reader := csv.NewReader(strings.NewReader(string(data)))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("failed to parse CSV: %v", err)
	}
	// Header + 3 data rows
	if len(records) != 4 {
		t.Errorf("expected 4 rows, got %d", len(records))
	}
}

func TestAuditEntryJSONSerialization(t *testing.T) {
	entry := AuditEntry{
		ID:        "ae_1",
		TenantID:  "t1",
		ActorID:   "user_1",
		ActorType: ActorAPIKey,
		Action:    "api_call",
		Changes:   json.RawMessage(`{"endpoint":"/api/v1/users"}`),
		Timestamp: time.Now().UTC(),
	}

	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var decoded AuditEntry
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if decoded.ActorType != ActorAPIKey {
		t.Errorf("expected actor type %q, got %q", ActorAPIKey, decoded.ActorType)
	}
	if decoded.Action != "api_call" {
		t.Errorf("expected action %q, got %q", "api_call", decoded.Action)
	}
}

func TestBuildWhereClauseResourceFilter(t *testing.T) {
	where, args := buildWhereClause(AuditFilter{
		ResourceType: "user",
		ResourceID:   "user_123",
	})
	if !strings.Contains(where, "resource_type = $1") {
		t.Error("expected resource_type condition")
	}
	if !strings.Contains(where, "resource_id = $2") {
		t.Error("expected resource_id condition")
	}
	if len(args) != 2 {
		t.Errorf("expected 2 args, got %d", len(args))
	}
}
