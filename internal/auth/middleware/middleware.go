package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	authjwt "github.com/kasidit-wansudon/cloudhive/internal/auth/jwt"
	apperrors "github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
)

// contextKey is an unexported type used for context keys to prevent collisions.
type contextKey string

const (
	// ContextKeyUser stores the authenticated user claims in the request context.
	ContextKeyUser contextKey = "auth_user"
	// ContextKeyTenant stores the resolved tenant ID in the request context.
	ContextKeyTenant contextKey = "auth_tenant"
	// ContextKeyMFAVerified indicates whether MFA has been completed.
	ContextKeyMFAVerified contextKey = "mfa_verified"
)

// UserContext represents the authenticated user information stored in the request context.
type UserContext struct {
	UserID      string
	TenantID    string
	Role        string
	Permissions []string
	MFAVerified bool
}

// GetUserFromContext extracts the authenticated user information from the request context.
func GetUserFromContext(ctx context.Context) (*UserContext, bool) {
	user, ok := ctx.Value(ContextKeyUser).(*UserContext)
	return user, ok
}

// GetTenantFromContext extracts the tenant ID from the request context.
func GetTenantFromContext(ctx context.Context) (string, bool) {
	tenant, ok := ctx.Value(ContextKeyTenant).(string)
	return tenant, ok
}

// Middleware represents an HTTP middleware function.
type Middleware func(http.Handler) http.Handler

// Chain applies a series of middlewares to a handler from right to left,
// so that the first middleware in the list is the outermost wrapper.
func Chain(h http.Handler, middlewares ...Middleware) http.Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		h = middlewares[i](h)
	}
	return h
}

// RequireAuth returns a middleware that validates the JWT access token from the
// Authorization header and populates the request context with user claims.
func RequireAuth(jwtService *authjwt.Service) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenStr := extractBearerToken(r)
			if tokenStr == "" {
				writeError(w, apperrors.Unauthorized("missing or malformed authorization header"))
				return
			}

			claims, err := jwtService.ValidateAccessToken(tokenStr)
			if err != nil {
				writeError(w, apperrors.Unauthorized("invalid or expired token"))
				return
			}

			userCtx := &UserContext{
				UserID:      claims.UserID,
				TenantID:    claims.TenantID,
				Role:        claims.Role,
				Permissions: claims.Permissions,
			}

			ctx := context.WithValue(r.Context(), ContextKeyUser, userCtx)
			ctx = context.WithValue(ctx, ContextKeyTenant, claims.TenantID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireMFA returns a middleware that checks whether the authenticated user
// has completed multi-factor authentication for the current session.
func RequireMFA() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := GetUserFromContext(r.Context())
			if !ok {
				writeError(w, apperrors.Unauthorized("authentication required"))
				return
			}

			if !user.MFAVerified {
				mfaVerified, _ := r.Context().Value(ContextKeyMFAVerified).(bool)
				if !mfaVerified {
					writeError(w, apperrors.MFARequired())
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireRole returns a middleware that checks whether the authenticated user
// has one of the allowed roles.
func RequireRole(allowedRoles ...string) Middleware {
	roleSet := make(map[string]struct{}, len(allowedRoles))
	for _, role := range allowedRoles {
		roleSet[strings.ToLower(role)] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := GetUserFromContext(r.Context())
			if !ok {
				writeError(w, apperrors.Unauthorized("authentication required"))
				return
			}

			if _, allowed := roleSet[strings.ToLower(user.Role)]; !allowed {
				writeError(w, apperrors.Forbidden("insufficient role privileges"))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireTenant returns a middleware that validates the tenant from the URL
// path or header matches the tenant in the user's JWT claims.
func RequireTenant() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := GetUserFromContext(r.Context())
			if !ok {
				writeError(w, apperrors.Unauthorized("authentication required"))
				return
			}

			// Check X-Tenant-ID header first, then fall back to query param.
			requestedTenant := r.Header.Get("X-Tenant-ID")
			if requestedTenant == "" {
				requestedTenant = r.URL.Query().Get("tenant_id")
			}

			if requestedTenant == "" {
				writeError(w, apperrors.BadRequest("tenant identifier required"))
				return
			}

			// Super-admins may access any tenant.
			if strings.ToLower(user.Role) != "super_admin" && user.TenantID != requestedTenant {
				writeError(w, apperrors.Forbidden("access denied to this tenant"))
				return
			}

			ctx := context.WithValue(r.Context(), ContextKeyTenant, requestedTenant)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequirePermission returns a middleware that checks whether the authenticated
// user holds the specified resource:action permission.
func RequirePermission(resource, action string) Middleware {
	required := resource + ":" + action

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := GetUserFromContext(r.Context())
			if !ok {
				writeError(w, apperrors.Unauthorized("authentication required"))
				return
			}

			// Super-admins bypass permission checks.
			if strings.ToLower(user.Role) == "super_admin" {
				next.ServeHTTP(w, r)
				return
			}

			if !hasPermission(user.Permissions, required) {
				writeError(w, apperrors.Forbidden("missing required permission: "+required))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// rateLimitEntry tracks request counts for a single client.
type rateLimitEntry struct {
	count    int
	windowAt time.Time
}

// RateLimitMiddleware returns a middleware that enforces per-IP rate limiting.
// It allows at most `requests` requests within each rolling `window` duration.
func RateLimitMiddleware(requests int, window time.Duration) Middleware {
	var mu sync.Mutex
	clients := make(map[string]*rateLimitEntry)

	// Background cleanup of stale entries.
	go func() {
		ticker := time.NewTicker(window)
		defer ticker.Stop()
		for range ticker.C {
			mu.Lock()
			now := time.Now()
			for ip, entry := range clients {
				if now.After(entry.windowAt) {
					delete(clients, ip)
				}
			}
			mu.Unlock()
		}
	}()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := extractClientIP(r)

			mu.Lock()
			entry, exists := clients[ip]
			now := time.Now()

			if !exists || now.After(entry.windowAt) {
				clients[ip] = &rateLimitEntry{count: 1, windowAt: now.Add(window)}
				mu.Unlock()
				next.ServeHTTP(w, r)
				return
			}

			entry.count++
			if entry.count > requests {
				mu.Unlock()
				writeError(w, apperrors.RateLimited())
				return
			}
			mu.Unlock()

			next.ServeHTTP(w, r)
		})
	}
}

// ---------- helpers ----------

// extractBearerToken pulls the token from the "Authorization: Bearer <token>" header.
func extractBearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if auth == "" {
		return ""
	}
	parts := strings.SplitN(auth, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

// extractClientIP returns the client's IP address, respecting common proxy headers.
func extractClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.SplitN(xff, ",", 2)
		return strings.TrimSpace(parts[0])
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}
	// Strip port from RemoteAddr.
	addr := r.RemoteAddr
	if idx := strings.LastIndex(addr, ":"); idx != -1 {
		return addr[:idx]
	}
	return addr
}

// hasPermission checks whether a permission slice contains the required permission.
// It also supports wildcard permissions such as "resource:*" or "*:*".
func hasPermission(permissions []string, required string) bool {
	for _, p := range permissions {
		if p == required || p == "*:*" {
			return true
		}
		// Check resource wildcard, e.g. "users:*" matches "users:read".
		parts := strings.SplitN(required, ":", 2)
		if len(parts) == 2 && p == parts[0]+":*" {
			return true
		}
	}
	return false
}

// writeError writes a structured JSON error response.
func writeError(w http.ResponseWriter, appErr *apperrors.AppError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(appErr.HTTPStatusCode())
	_ = json.NewEncoder(w).Encode(appErr.ToResponse())
}
