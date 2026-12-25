package main

// Invitations: a link with a secret token that the inviting person passes on.
// The token is answered once, when the link is made; the database holds only its SHA-256.
// Whoever opens the link first joins with the account of their choice. The address is only a note
// for the team: nothing proves that an account's address belongs to the person who registered it.
// worker/src/invitations.ts is the same for the Cloudflare Worker.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/database"
)

const invitationTTL = 7 * 24 * time.Hour

// invitationSelect lists links and, with the status 'invited', the invitations made before there were links.
const invitationSelect = `
	SELECT id, tenant_id, email, role, expires_at, created_at FROM invitations
	UNION ALL
	SELECT u.id, m.tenant_id, u.email, m.role, NULL, m.joined_at
	FROM tenant_members m JOIN users u ON u.id = m.user_id WHERE u.status = 'invited'`

func newInvitationToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

func maxUsers(planID string) int {
	if plan, ok := findPlan(planID); ok {
		return plan.Limits.MaxUsers
	}
	return -1
}

func (a *v1API) inviteMember(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p, "owner", "admin")
	if !ok {
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if in.Role == "" {
		in.Role = "member"
	}
	errs := map[string][]string{}
	if !validEmail(in.Email) {
		errs["email"] = []string{"a valid email is required"}
	}
	if !tenantRoles[in.Role] || in.Role == "owner" {
		errs["role"] = []string{"role must be admin, member or viewer"}
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	ctx := r.Context()
	if err := a.settlePlans(ctx, id); err != nil {
		a.internal(w, r, err)
		return
	}
	var planID string
	var member bool
	var seats int // open links hold a seat
	err := a.db.QueryRow(ctx, `
		SELECT plan,
		  EXISTS (SELECT 1 FROM current_members m JOIN users u ON u.id = m.user_id WHERE m.tenant_id = $1 AND u.email = $2),
		  (SELECT COUNT(*) FROM current_members WHERE tenant_id = $1)
		    + (SELECT COUNT(*) FROM invitations WHERE tenant_id = $1 AND email <> $2 AND expires_at > NOW())
		FROM tenants WHERE id = $1`, id, in.Email).Scan(&planID, &member, &seats)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "tenant not found")
		return
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	if member {
		writeErr(w, http.StatusConflict, "ALREADY_MEMBER", "this user is already a member")
		return
	}
	if limit := maxUsers(planID); limit > 0 && seats >= limit {
		writeErr(w, http.StatusPaymentRequired, "SEAT_LIMIT", "your plan's member limit is reached; upgrade to add more")
		return
	}

	// One invitation per address: a new link replaces the one before.
	token := newInvitationToken()
	expires := time.Now().Add(invitationTTL)
	var invitationID string
	err = database.WithTx(ctx, a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			DELETE FROM tenant_members WHERE tenant_id = $1
			  AND user_id IN (SELECT id FROM users WHERE email = $2 AND status = 'invited')`, id, in.Email); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO invitations (tenant_id, email, role, invited_by, token_hash, expires_at) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (tenant_id, email) DO UPDATE SET id = EXCLUDED.id, role = EXCLUDED.role, invited_by = EXCLUDED.invited_by,
			  token_hash = EXCLUDED.token_hash, expires_at = EXCLUDED.expires_at, created_at = EXCLUDED.created_at
			RETURNING id`, id, in.Email, in.Role, p.UserID, hashToken(token), expires).Scan(&invitationID)
	})
	if err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "member.invited", "invitation", invitationID, in)
	writeJSONv1(w, http.StatusCreated, map[string]any{
		"id": invitationID, "email": in.Email, "role": in.Role, "token": token, "expiresAt": expires,
	})
}

type invitationJSON struct {
	ID        string     `json:"id"`
	Email     string     `json:"email"`
	Role      string     `json:"role"`
	Status    string     `json:"status"` // open | expired | no_link
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (a *v1API) listInvitations(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p, "owner", "admin")
	if !ok {
		return
	}
	rows, err := a.db.Query(r.Context(), `
		SELECT id, email, role, expires_at, created_at FROM (`+invitationSelect+`) i WHERE tenant_id = $1 ORDER BY created_at`, id)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer rows.Close()
	list := []invitationJSON{}
	for rows.Next() {
		var i invitationJSON
		if err := rows.Scan(&i.ID, &i.Email, &i.Role, &i.ExpiresAt, &i.CreatedAt); err != nil {
			a.internal(w, r, err)
			return
		}
		switch {
		case i.ExpiresAt == nil:
			i.Status = "no_link"
		case i.ExpiresAt.After(time.Now()):
			i.Status = "open"
		default:
			i.Status = "expired"
		}
		list = append(list, i)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, r, err)
		return
	}
	writeJSONv1(w, http.StatusOK, list)
}

func (a *v1API) withdrawInvitation(w http.ResponseWriter, r *http.Request, p *principal) {
	id, _, ok := a.tenantAccess(w, r, p, "owner", "admin")
	if !ok {
		return
	}
	ctx := r.Context()
	invitationID := r.PathValue("invitationID")
	var email string
	err := pgx.ErrNoRows
	if isUUID(invitationID) {
		err = a.db.QueryRow(ctx, `SELECT email FROM (`+invitationSelect+`) i WHERE tenant_id = $1 AND id = $2`, id, invitationID).Scan(&email)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "invitation not found")
		return
	}
	if err == nil {
		err = database.WithTx(ctx, a.db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `DELETE FROM invitations WHERE tenant_id = $1 AND id = $2`, id, invitationID); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `
				DELETE FROM tenant_members WHERE tenant_id = $1
				  AND user_id IN (SELECT id FROM users WHERE id = $2 AND status = 'invited')`, id, invitationID)
			return err
		})
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, id, p.UserID, "invitation.withdrawn", "invitation", invitationID, map[string]string{"email": email})
	w.WriteHeader(http.StatusNoContent)
}

type openInvitation struct {
	TokenHash, TenantID, TenantName, PlanID, Email, Role string
	ExpiresAt                                            time.Time
}

// findInvitation loads the invitation of the token in the request body. When the link does not work
// it writes the reason and returns nil. With lock, the invitation and its tenant stay locked until
// the transaction ends.
func (a *v1API) findInvitation(w http.ResponseWriter, r *http.Request, q database.Querier, lock bool) *openInvitation {
	var in struct {
		Token string `json:"token"`
	}
	if !decodeBody(w, r, &in) {
		return nil
	}
	i := &openInvitation{TokenHash: hashToken(in.Token)}
	query := `SELECT i.tenant_id, t.name, t.plan, t.status, i.email, i.role, i.expires_at
		FROM invitations i JOIN tenants t ON t.id = i.tenant_id WHERE i.token_hash = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	var tenantStatus string
	err := q.QueryRow(r.Context(), query, i.TokenHash).
		Scan(&i.TenantID, &i.TenantName, &i.PlanID, &tenantStatus, &i.Email, &i.Role, &i.ExpiresAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeErr(w, http.StatusNotFound, "INVITATION_INVALID", "this invitation was used, withdrawn or replaced by a newer link")
	case err != nil:
		a.internal(w, r, err)
	case !i.ExpiresAt.After(time.Now()):
		writeErr(w, http.StatusGone, "INVITATION_EXPIRED", "this invitation has expired")
	case tenantStatus == statusSuspended:
		writeSuspended(w)
	default:
		return i
	}
	return nil
}

// lookupInvitation tells what the link is for. It needs no sign-in.
func (a *v1API) lookupInvitation(w http.ResponseWriter, r *http.Request) {
	if i := a.findInvitation(w, r, a.db, false); i != nil {
		writeJSONv1(w, http.StatusOK, map[string]any{
			"tenantName": i.TenantName, "email": i.Email, "role": i.Role, "expiresAt": i.ExpiresAt,
		})
	}
}

// acceptInvitation lets the signed-in user join; the link stops working.
func (a *v1API) acceptInvitation(w http.ResponseWriter, r *http.Request, p *principal) {
	ctx := r.Context()
	if err := a.settlePlans(ctx, ""); err != nil {
		a.internal(w, r, err)
		return
	}
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The lock lets only one of two people with the same link in, and only as many as there are seats.
	i := a.findInvitation(w, r, tx, true)
	if i == nil {
		return
	}
	var member bool
	var members int
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM current_members WHERE tenant_id = $1 AND user_id = $2),
		       (SELECT COUNT(*) FROM current_members WHERE tenant_id = $1)`, i.TenantID, p.UserID).Scan(&member, &members); err != nil {
		a.internal(w, r, err)
		return
	}
	if member {
		writeErr(w, http.StatusConflict, "ALREADY_MEMBER", "you are already a member of this organization")
		return
	}
	if limit := maxUsers(i.PlanID); limit > 0 && members >= limit {
		writeErr(w, http.StatusPaymentRequired, "SEAT_LIMIT", "this organization has no free seat; ask its owner to upgrade the plan")
		return
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO tenant_members (tenant_id, user_id, role, invited_by)
		SELECT tenant_id, $2, role, invited_by FROM invitations WHERE token_hash = $1`, i.TokenHash, p.UserID)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM invitations WHERE token_hash = $1`, i.TokenHash)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	a.audit(ctx, r, i.TenantID, p.UserID, "member.joined", "tenant_member", p.UserID, map[string]string{"email": i.Email, "role": i.Role})
	writeJSONv1(w, http.StatusOK, map[string]string{"tenantId": i.TenantID, "role": i.Role})
}

// disableLinks stops the links made by somebody who is no owner or admin any more; the team sees that
// they need a new one. An empty tenantID means every organization, whatever the role.
func disableLinks(ctx context.Context, q database.Querier, userID, tenantID string) error {
	_, err := q.Exec(ctx, `
		UPDATE invitations SET token_hash = NULL, expires_at = NULL
		WHERE invited_by = $1 AND ($2 = '' OR tenant_id::text = $2 AND NOT EXISTS (
		  SELECT 1 FROM tenant_members m WHERE m.tenant_id = invitations.tenant_id AND m.user_id = $1 AND m.role IN ('owner', 'admin')))`,
		userID, tenantID)
	return err
}

// replaceInvitedAccount removes an account made by an old invitation, so that the address can be
// registered. Its memberships become invitations without a link: registering with a password proves
// nothing about the address, so it must not give the role.
func replaceInvitedAccount(ctx context.Context, tx pgx.Tx, email string) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO invitations (tenant_id, email, role, invited_by, created_at)
		SELECT m.tenant_id, u.email, m.role, m.invited_by, m.joined_at
		FROM tenant_members m JOIN users u ON u.id = m.user_id
		WHERE u.email = $1 AND u.status = 'invited' AND u.password_hash IS NULL
		ON CONFLICT DO NOTHING`, email); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM users WHERE email = $1 AND status = 'invited' AND password_hash IS NULL`, email)
	return err
}
