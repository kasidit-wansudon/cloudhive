package main

// Limits wrong guesses of passwords and two-factor codes, and checks the second factor.
// worker/src/attempts.ts and worker/src/mfa.ts are the same for the Cloudflare Worker.

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const maxAttempts = 10 // in 15 minutes

// loginKey counts per address and network, so that a stranger cannot lock somebody else out.
// An IPv6 customer has a whole /64, so that counts as one address.
func loginKey(r *http.Request, email string) string {
	network, _ := clientIP(r).(string)
	if ip, err := netip.ParseAddr(network); err == nil && ip.Unmap().Is6() {
		if prefix, err := ip.Prefix(64); err == nil {
			network = prefix.String()
		}
	}
	return "login:" + hashToken(network+"|"+email)
}

// takeAttempt counts an attempt before it is checked, so that many at once do not slip through.
// After too many it answers 429 and returns false.
func (a *v1API) takeAttempt(w http.ResponseWriter, r *http.Request, key string) bool {
	ctx := r.Context()
	_, err := a.db.Exec(ctx, `DELETE FROM attempts WHERE expires_at <= NOW()`)
	if err == nil {
		var n int
		err = a.db.QueryRow(ctx, `
			INSERT INTO attempts (key, count, expires_at) VALUES ($1, 1, NOW() + INTERVAL '15 minutes')
			ON CONFLICT (key) DO UPDATE SET count = attempts.count + 1 WHERE attempts.count < $2
			RETURNING count`, key, maxAttempts).Scan(&n)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "Too many wrong attempts. Please try again in 15 minutes.")
		return false
	}
	if err != nil {
		a.internal(w, r, err)
		return false
	}
	return true
}

// clearAttempts starts the count again after a right answer.
func (a *v1API) clearAttempts(ctx context.Context, key string) {
	if _, err := a.db.Exec(ctx, `DELETE FROM attempts WHERE key = $1`, key); err != nil {
		a.log.WithError(err).Warn("attempts not cleared")
	}
}

// enabledMFA returns pgx.ErrNoRows when the user has no second factor.
func (a *v1API) enabledMFA(ctx context.Context, userID string) (secret string, err error) {
	err = a.db.QueryRow(ctx, `SELECT secret FROM mfa_secrets WHERE user_id = $1 AND verified`, userID).Scan(&secret)
	return secret, err
}

// useSecondFactor accepts a code of the authenticator app or a recovery code. Each works once.
// It writes the error response itself and returns false when the code is refused.
func (a *v1API) useSecondFactor(w http.ResponseWriter, r *http.Request, userID, secret, code string, status int) bool {
	key := "mfa:" + userID
	if !a.takeAttempt(w, r, key) {
		return false
	}
	ctx := r.Context()
	var query string
	var arg any
	if step, ok := a.mfa.CodeStep(secret, code, time.Now()); ok {
		query, arg = `UPDATE mfa_secrets SET last_step = $2 WHERE user_id = $1 AND last_step < $2`, step
	} else {
		query = `UPDATE mfa_secrets SET backup_codes = array_remove(backup_codes, $2) WHERE user_id = $1 AND $2 = ANY(backup_codes)`
		arg = hashToken(strings.ToUpper(code))
	}
	tag, err := a.db.Exec(ctx, query, userID, arg)
	if err != nil {
		a.internal(w, r, err)
		return false
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, status, "MFA_INVALID", "this code is wrong or was already used")
		return false
	}
	a.clearAttempts(ctx, key)
	return true
}
