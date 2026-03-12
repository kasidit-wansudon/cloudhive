package impersonate

import (
	"testing"
	"time"
)

func newTestService() *ImpersonationService {
	return &ImpersonationService{
		sessions: make(map[string]*ImpersonationSession),
		auditLog: make([]AuditEntry, 0, 256),
	}
}

func TestConstants(t *testing.T) {
	if MaxImpersonationDuration != 1*time.Hour {
		t.Errorf("expected MaxImpersonationDuration 1h, got %v", MaxImpersonationDuration)
	}
	if DefaultDuration != 30*time.Minute {
		t.Errorf("expected DefaultDuration 30m, got %v", DefaultDuration)
	}
	if RequiredRole != "super_admin" {
		t.Errorf("expected RequiredRole %q, got %q", "super_admin", RequiredRole)
	}
}

func TestValidateImpersonationValid(t *testing.T) {
	svc := newTestService()
	sessionID := "imp_test_session"
	svc.sessions[sessionID] = &ImpersonationSession{
		ID:           sessionID,
		AdminID:      "admin_1",
		TargetUserID: "user_1",
		TenantID:     "t1",
		Active:       true,
		ExpiresAt:    time.Now().Add(30 * time.Minute),
	}

	session, err := svc.ValidateImpersonation(sessionID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if session.AdminID != "admin_1" {
		t.Errorf("expected admin_id %q, got %q", "admin_1", session.AdminID)
	}
	if session.TargetUserID != "user_1" {
		t.Errorf("expected target_user_id %q, got %q", "user_1", session.TargetUserID)
	}
}

func TestValidateImpersonationNotFound(t *testing.T) {
	svc := newTestService()
	_, err := svc.ValidateImpersonation("nonexistent")
	if err == nil {
		t.Fatal("expected error for nonexistent session, got nil")
	}
}

func TestValidateImpersonationExpired(t *testing.T) {
	svc := newTestService()
	sessionID := "imp_expired"
	svc.sessions[sessionID] = &ImpersonationSession{
		ID:        sessionID,
		Active:    true,
		ExpiresAt: time.Now().Add(-1 * time.Minute), // already expired
	}

	_, err := svc.ValidateImpersonation(sessionID)
	if err == nil {
		t.Fatal("expected error for expired session, got nil")
	}
}

func TestValidateImpersonationEnded(t *testing.T) {
	svc := newTestService()
	sessionID := "imp_ended"
	svc.sessions[sessionID] = &ImpersonationSession{
		ID:        sessionID,
		Active:    false,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	}

	_, err := svc.ValidateImpersonation(sessionID)
	if err == nil {
		t.Fatal("expected error for ended session, got nil")
	}
}

func TestListActiveSessionsFiltersInactive(t *testing.T) {
	svc := newTestService()
	svc.sessions["s1"] = &ImpersonationSession{
		ID:        "s1",
		Active:    true,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	}
	svc.sessions["s2"] = &ImpersonationSession{
		ID:        "s2",
		Active:    false,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	}
	svc.sessions["s3"] = &ImpersonationSession{
		ID:        "s3",
		Active:    true,
		ExpiresAt: time.Now().Add(-1 * time.Minute), // expired
	}

	active := svc.ListActiveSessions()
	if len(active) != 1 {
		t.Errorf("expected 1 active session, got %d", len(active))
	}
	if len(active) == 1 && active[0].ID != "s1" {
		t.Errorf("expected active session s1, got %s", active[0].ID)
	}
}

func TestGetAuditLog(t *testing.T) {
	svc := newTestService()
	svc.auditLog = append(svc.auditLog,
		AuditEntry{SessionID: "s1", Action: "start_impersonation", Timestamp: time.Now()},
		AuditEntry{SessionID: "s1", Action: "end_impersonation", Timestamp: time.Now()},
	)

	log := svc.GetAuditLog()
	if len(log) != 2 {
		t.Errorf("expected 2 audit entries, got %d", len(log))
	}
	if log[0].Action != "start_impersonation" {
		t.Errorf("expected first action %q, got %q", "start_impersonation", log[0].Action)
	}
}

func TestGetAuditLogReturnsCopy(t *testing.T) {
	svc := newTestService()
	svc.auditLog = append(svc.auditLog,
		AuditEntry{SessionID: "s1", Action: "start"},
	)

	log := svc.GetAuditLog()
	log[0].Action = "modified"

	// Original should be unchanged
	if svc.auditLog[0].Action != "start" {
		t.Error("expected GetAuditLog to return a copy, but original was modified")
	}
}

func TestGenerateSessionID(t *testing.T) {
	id, err := generateSessionID()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(id) < 5 {
		t.Errorf("expected session ID of reasonable length, got %q", id)
	}
	if id[:4] != "imp_" {
		t.Errorf("expected session ID to start with 'imp_', got %q", id[:4])
	}

	// Generate two IDs and verify they're different
	id2, _ := generateSessionID()
	if id == id2 {
		t.Error("expected two generated session IDs to be different")
	}
}

func TestGenerateToken(t *testing.T) {
	token, err := generateToken()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 32 bytes hex-encoded = 64 chars
	if len(token) != 64 {
		t.Errorf("expected 64-char token, got %d chars", len(token))
	}
}

func TestExpiredSessionDetectedByValidate(t *testing.T) {
	// Verify that expired sessions are detected by ValidateImpersonation
	// even though they are still marked Active in memory (CleanupExpired
	// requires a real DB connection, so we test expiry detection here).
	svc := newTestService()
	svc.sessions["s_expired"] = &ImpersonationSession{
		ID:        "s_expired",
		AdminID:   "admin_1",
		Active:    true,
		ExpiresAt: time.Now().Add(-5 * time.Minute),
	}
	svc.sessions["s_active"] = &ImpersonationSession{
		ID:        "s_active",
		AdminID:   "admin_2",
		Active:    true,
		ExpiresAt: time.Now().Add(30 * time.Minute),
	}

	// Validate should reject the expired one
	_, err := svc.ValidateImpersonation("s_expired")
	if err == nil {
		t.Fatal("expected error for expired session, got nil")
	}

	// Validate should accept the active one
	sess, err := svc.ValidateImpersonation("s_active")
	if err != nil {
		t.Fatalf("unexpected error for active session: %v", err)
	}
	if sess.ID != "s_active" {
		t.Errorf("expected session ID %q, got %q", "s_active", sess.ID)
	}

	// ListActiveSessions should only return the non-expired one
	active := svc.ListActiveSessions()
	if len(active) != 1 {
		t.Errorf("expected 1 active session, got %d", len(active))
	}
}

func TestTokenPairStruct(t *testing.T) {
	now := time.Now()
	tp := TokenPair{
		AccessToken:  "access_abc",
		RefreshToken: "refresh_xyz",
		ExpiresAt:    now.Add(DefaultDuration),
		SessionID:    "imp_session_1",
	}
	if tp.AccessToken != "access_abc" {
		t.Errorf("expected access token %q, got %q", "access_abc", tp.AccessToken)
	}
	if tp.RefreshToken != "refresh_xyz" {
		t.Errorf("expected refresh token %q, got %q", "refresh_xyz", tp.RefreshToken)
	}
	if tp.SessionID != "imp_session_1" {
		t.Errorf("expected session ID %q, got %q", "imp_session_1", tp.SessionID)
	}
	if tp.ExpiresAt.Before(now) {
		t.Error("expected ExpiresAt to be in the future")
	}
}

func TestImpersonationSessionStruct(t *testing.T) {
	now := time.Now()
	expires := now.Add(DefaultDuration)
	session := ImpersonationSession{
		ID:           "imp_1",
		AdminID:      "admin_1",
		TargetUserID: "user_1",
		TenantID:     "t1",
		Reason:       "Support ticket #123",
		StartedAt:    now,
		ExpiresAt:    expires,
		Active:       true,
	}

	if session.Reason != "Support ticket #123" {
		t.Errorf("expected reason %q, got %q", "Support ticket #123", session.Reason)
	}
	if session.EndedAt != nil {
		t.Error("expected EndedAt to be nil for active session")
	}
	duration := session.ExpiresAt.Sub(session.StartedAt)
	if duration != DefaultDuration {
		t.Errorf("expected session duration %v, got %v", DefaultDuration, duration)
	}
}
