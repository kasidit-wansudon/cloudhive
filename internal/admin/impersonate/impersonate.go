// Package impersonate provides user impersonation functionality for CloudHive
// admin support. It allows super_admin users to temporarily assume the identity
// of another user for debugging and support purposes. Every impersonation action
// is fully audited.
package impersonate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// MaxImpersonationDuration is the hard ceiling for any impersonation session.
	MaxImpersonationDuration = 1 * time.Hour
	// DefaultDuration is the default session length when none is specified.
	DefaultDuration = 30 * time.Minute
	// RequiredRole is the only role allowed to initiate impersonation.
	RequiredRole = "super_admin"
)

// TokenPair contains the impersonation access and refresh tokens issued to the
// admin for the duration of the session.
type TokenPair struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	SessionID    string    `json:"session_id"`
}

// ImpersonationSession tracks an active impersonation session.
type ImpersonationSession struct {
	ID           string    `json:"id"`
	AdminID      string    `json:"admin_id"`
	TargetUserID string    `json:"target_user_id"`
	TenantID     string    `json:"tenant_id"`
	Reason       string    `json:"reason"`
	StartedAt    time.Time `json:"started_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Active       bool      `json:"active"`
}

// AuditEntry records an impersonation audit event.
type AuditEntry struct {
	SessionID    string    `json:"session_id"`
	AdminID      string    `json:"admin_id"`
	TargetUserID string    `json:"target_user_id"`
	Action       string    `json:"action"`
	Reason       string    `json:"reason"`
	IPAddress    string    `json:"ip_address"`
	Timestamp    time.Time `json:"timestamp"`
}

// ImpersonationService manages impersonation sessions and their lifecycle.
type ImpersonationService struct {
	db       *pgxpool.Pool
	mu       sync.RWMutex
	sessions map[string]*ImpersonationSession
	auditLog []AuditEntry
}

// NewImpersonationService creates a new ImpersonationService backed by the
// given database pool.
func NewImpersonationService(db *pgxpool.Pool) *ImpersonationService {
	return &ImpersonationService{
		db:       db,
		sessions: make(map[string]*ImpersonationSession),
		auditLog: make([]AuditEntry, 0, 256),
	}
}

// generateSessionID produces a cryptographically random session identifier.
func generateSessionID() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("impersonate: generate session id: %w", err)
	}
	return "imp_" + hex.EncodeToString(b), nil
}

// generateToken produces a cryptographically random token string.
func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("impersonate: generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// StartImpersonation begins a new impersonation session. The admin must hold
// the super_admin role. The target user's tenant is resolved from the database.
// Returns a TokenPair the admin can use to act as the target user.
func (s *ImpersonationService) StartImpersonation(ctx context.Context, adminID, adminRole, targetUserID, reason, ipAddress string) (*TokenPair, error) {
	if adminRole != RequiredRole {
		return nil, fmt.Errorf("impersonate: only %s role can impersonate users", RequiredRole)
	}
	if reason == "" {
		return nil, fmt.Errorf("impersonate: a reason is required for impersonation")
	}
	if targetUserID == "" {
		return nil, fmt.Errorf("impersonate: target user ID is required")
	}

	// Prevent impersonating yourself.
	if adminID == targetUserID {
		return nil, fmt.Errorf("impersonate: cannot impersonate yourself")
	}

	// Resolve the target user's tenant from the database.
	var tenantID string
	err := s.db.QueryRow(ctx,
		"SELECT tenant_id FROM users WHERE id = $1", targetUserID,
	).Scan(&tenantID)
	if err != nil {
		return nil, fmt.Errorf("impersonate: target user not found: %w", err)
	}

	// Check the admin does not already have an active session.
	s.mu.RLock()
	for _, sess := range s.sessions {
		if sess.AdminID == adminID && sess.Active {
			s.mu.RUnlock()
			return nil, fmt.Errorf("impersonate: admin already has an active impersonation session %s", sess.ID)
		}
	}
	s.mu.RUnlock()

	sessionID, err := generateSessionID()
	if err != nil {
		return nil, err
	}

	accessToken, err := generateToken()
	if err != nil {
		return nil, err
	}
	refreshToken, err := generateToken()
	if err != nil {
		return nil, err
	}

	now := time.Now()
	expiresAt := now.Add(DefaultDuration)

	session := &ImpersonationSession{
		ID:           sessionID,
		AdminID:      adminID,
		TargetUserID: targetUserID,
		TenantID:     tenantID,
		Reason:       reason,
		StartedAt:    now,
		ExpiresAt:    expiresAt,
		Active:       true,
	}

	// Persist session to database.
	_, err = s.db.Exec(ctx,
		`INSERT INTO impersonation_sessions (id, admin_id, target_user_id, tenant_id, reason, started_at, expires_at, active)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		session.ID, session.AdminID, session.TargetUserID, session.TenantID,
		session.Reason, session.StartedAt, session.ExpiresAt, session.Active,
	)
	if err != nil {
		return nil, fmt.Errorf("impersonate: persist session: %w", err)
	}

	// Store in memory for quick validation.
	s.mu.Lock()
	s.sessions[sessionID] = session
	s.auditLog = append(s.auditLog, AuditEntry{
		SessionID:    sessionID,
		AdminID:      adminID,
		TargetUserID: targetUserID,
		Action:       "start_impersonation",
		Reason:       reason,
		IPAddress:    ipAddress,
		Timestamp:    now,
	})
	s.mu.Unlock()

	return &TokenPair{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    expiresAt,
		SessionID:    sessionID,
	}, nil
}

// EndImpersonation terminates an active impersonation session.
func (s *ImpersonationService) EndImpersonation(ctx context.Context, sessionID, ipAddress string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[sessionID]
	if !ok {
		return fmt.Errorf("impersonate: session %s not found", sessionID)
	}
	if !session.Active {
		return fmt.Errorf("impersonate: session %s is already ended", sessionID)
	}

	now := time.Now()
	session.Active = false
	session.EndedAt = &now

	// Persist to database.
	_, err := s.db.Exec(ctx,
		"UPDATE impersonation_sessions SET active = false, ended_at = $1 WHERE id = $2",
		now, sessionID,
	)
	if err != nil {
		return fmt.Errorf("impersonate: end session in db: %w", err)
	}

	s.auditLog = append(s.auditLog, AuditEntry{
		SessionID:    sessionID,
		AdminID:      session.AdminID,
		TargetUserID: session.TargetUserID,
		Action:       "end_impersonation",
		IPAddress:    ipAddress,
		Timestamp:    now,
	})

	return nil
}

// ListActiveSessions returns all currently active impersonation sessions.
func (s *ImpersonationService) ListActiveSessions() []*ImpersonationSession {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	var active []*ImpersonationSession
	for _, sess := range s.sessions {
		if sess.Active && now.Before(sess.ExpiresAt) {
			active = append(active, sess)
		}
	}
	return active
}

// ValidateImpersonation checks whether a session ID corresponds to a valid,
// non-expired impersonation session and returns it.
func (s *ImpersonationService) ValidateImpersonation(sessionID string) (*ImpersonationSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	session, ok := s.sessions[sessionID]
	if !ok {
		return nil, fmt.Errorf("impersonate: session %s not found", sessionID)
	}
	if !session.Active {
		return nil, fmt.Errorf("impersonate: session %s has ended", sessionID)
	}
	if time.Now().After(session.ExpiresAt) {
		return nil, fmt.Errorf("impersonate: session %s has expired", sessionID)
	}
	return session, nil
}

// GetAuditLog returns the full impersonation audit trail.
func (s *ImpersonationService) GetAuditLog() []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AuditEntry, len(s.auditLog))
	copy(out, s.auditLog)
	return out
}

// CleanupExpired terminates sessions that have passed their expiry time.
// Intended to be called periodically by a background goroutine.
func (s *ImpersonationService) CleanupExpired(ctx context.Context) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	cleaned := 0
	for id, sess := range s.sessions {
		if sess.Active && now.After(sess.ExpiresAt) {
			sess.Active = false
			sess.EndedAt = &now
			s.auditLog = append(s.auditLog, AuditEntry{
				SessionID:    id,
				AdminID:      sess.AdminID,
				TargetUserID: sess.TargetUserID,
				Action:       "session_expired",
				Timestamp:    now,
			})
			// Best-effort database update.
			_, _ = s.db.Exec(ctx,
				"UPDATE impersonation_sessions SET active = false, ended_at = $1 WHERE id = $2",
				now, id,
			)
			cleaned++
		}
	}
	return cleaned
}
