// Package logger provides structured logging for CloudHive using zerolog.
// It supports console and JSON output formats, contextual field injection,
// and HTTP request logging middleware.
package logger

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// contextKey is a private type for context keys to avoid collisions.
type contextKey string

const (
	// Context keys for propagating logger and request metadata.
	loggerKey    contextKey = "logger"
	requestIDKey contextKey = "request_id"
	tenantIDKey  contextKey = "tenant_id"
	userIDKey    contextKey = "user_id"
)

// Logger wraps zerolog.Logger and provides a high-level structured logging API
// suitable for multi-tenant cloud services.
type Logger struct {
	zl zerolog.Logger
}

// NewLogger creates a configured Logger instance.
// level must be one of: trace, debug, info, warn, error, fatal, panic.
// format must be "console" for human-readable output or "json" (default) for
// structured JSON lines.
func NewLogger(level, format string) *Logger {
	lvl := parseLevel(level)
	zerolog.SetGlobalLevel(lvl)

	var writer io.Writer
	switch strings.ToLower(format) {
	case "console", "text":
		writer = zerolog.ConsoleWriter{
			Out:        os.Stdout,
			TimeFormat: time.RFC3339,
			NoColor:    false,
			FormatLevel: func(i interface{}) string {
				return strings.ToUpper(fmt.Sprintf("| %-6s|", i))
			},
			FormatMessage: func(i interface{}) string {
				return fmt.Sprintf(" %s ", i)
			},
			FormatFieldName: func(i interface{}) string {
				return fmt.Sprintf("%s=", i)
			},
		}
	default:
		writer = os.Stdout
	}

	zl := zerolog.New(writer).
		With().
		Timestamp().
		Caller().
		Str("service", "cloudhive").
		Logger()

	return &Logger{zl: zl}
}

// parseLevel converts a string level name to a zerolog.Level.
func parseLevel(level string) zerolog.Level {
	switch strings.ToLower(level) {
	case "trace":
		return zerolog.TraceLevel
	case "debug":
		return zerolog.DebugLevel
	case "info":
		return zerolog.InfoLevel
	case "warn", "warning":
		return zerolog.WarnLevel
	case "error":
		return zerolog.ErrorLevel
	case "fatal":
		return zerolog.FatalLevel
	case "panic":
		return zerolog.PanicLevel
	default:
		return zerolog.InfoLevel
	}
}

// Info logs a message at Info level.
func (l *Logger) Info(msg string) {
	l.zl.Info().Msg(msg)
}

// Error logs a message at Error level.
func (l *Logger) Error(msg string) {
	l.zl.Error().Msg(msg)
}

// Debug logs a message at Debug level.
func (l *Logger) Debug(msg string) {
	l.zl.Debug().Msg(msg)
}

// Warn logs a message at Warn level.
func (l *Logger) Warn(msg string) {
	l.zl.Warn().Msg(msg)
}

// Fatal logs a message at Fatal level and terminates the process.
func (l *Logger) Fatal(msg string) {
	l.zl.Fatal().Msg(msg)
}

// WithField returns a new Logger with the given key-value pair attached
// to every subsequent log entry.
func (l *Logger) WithField(key string, value interface{}) *Logger {
	return &Logger{
		zl: l.zl.With().Interface(key, value).Logger(),
	}
}

// WithFields returns a new Logger with multiple key-value pairs attached.
func (l *Logger) WithFields(fields map[string]interface{}) *Logger {
	ctx := l.zl.With()
	for k, v := range fields {
		ctx = ctx.Interface(k, v)
	}
	return &Logger{zl: ctx.Logger()}
}

// WithError returns a new Logger with the error attached to every subsequent
// log entry under the "error" key.
func (l *Logger) WithError(err error) *Logger {
	return &Logger{
		zl: l.zl.With().Err(err).Logger(),
	}
}

// WithTenantID returns a new Logger that includes the tenant ID in every log entry.
func (l *Logger) WithTenantID(tenantID string) *Logger {
	return &Logger{
		zl: l.zl.With().Str("tenant_id", tenantID).Logger(),
	}
}

// WithUserID returns a new Logger that includes the user ID in every log entry.
func (l *Logger) WithUserID(userID string) *Logger {
	return &Logger{
		zl: l.zl.With().Str("user_id", userID).Logger(),
	}
}

// WithRequestID returns a new Logger that includes the request ID in every log entry.
func (l *Logger) WithRequestID(requestID string) *Logger {
	return &Logger{
		zl: l.zl.With().Str("request_id", requestID).Logger(),
	}
}

// Zerolog returns the underlying zerolog.Logger for advanced use cases.
func (l *Logger) Zerolog() zerolog.Logger {
	return l.zl
}

// NewContext stores the Logger in the given context.
func (l *Logger) NewContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, loggerKey, l)
}

// FromContext extracts the Logger from the context. If no Logger is present
// it returns a default JSON info-level Logger so callers never get nil.
func FromContext(ctx context.Context) *Logger {
	if l, ok := ctx.Value(loggerKey).(*Logger); ok {
		return l
	}
	return NewLogger("info", "json")
}

// responseWriter is a minimal wrapper that captures the HTTP status code
// written by downstream handlers so the middleware can log it.
type responseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
	bytesWritten int
}

func newResponseWriter(w http.ResponseWriter) *responseWriter {
	return &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
}

func (rw *responseWriter) WriteHeader(code int) {
	if !rw.wroteHeader {
		rw.statusCode = code
		rw.wroteHeader = true
		rw.ResponseWriter.WriteHeader(code)
	}
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	n, err := rw.ResponseWriter.Write(b)
	rw.bytesWritten += n
	return n, err
}

// HTTPRequestLogging returns an http.Handler middleware that logs every request
// with method, path, status, duration, and sizes. It also propagates request
// metadata (request ID, tenant ID, user ID) from headers into the logger
// stored in the request context.
func (l *Logger) HTTPRequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Extract trace headers.
		requestID := r.Header.Get("X-Request-ID")
		tenantID := r.Header.Get("X-Tenant-ID")
		userID := r.Header.Get("X-User-ID")

		// Build a per-request logger with all available context.
		reqLogger := l
		if requestID != "" {
			reqLogger = reqLogger.WithRequestID(requestID)
		}
		if tenantID != "" {
			reqLogger = reqLogger.WithTenantID(tenantID)
		}
		if userID != "" {
			reqLogger = reqLogger.WithUserID(userID)
		}

		// Store contextual values and logger in the request context.
		ctx := reqLogger.NewContext(r.Context())
		if requestID != "" {
			ctx = context.WithValue(ctx, requestIDKey, requestID)
		}
		if tenantID != "" {
			ctx = context.WithValue(ctx, tenantIDKey, tenantID)
		}
		if userID != "" {
			ctx = context.WithValue(ctx, userIDKey, userID)
		}

		// Wrap the response writer to capture status code and bytes.
		wrapped := newResponseWriter(w)

		// Serve the request.
		next.ServeHTTP(wrapped, r.WithContext(ctx))

		duration := time.Since(start)

		// Choose log level based on status code.
		var event *zerolog.Event
		switch {
		case wrapped.statusCode >= 500:
			event = reqLogger.zl.Error()
		case wrapped.statusCode >= 400:
			event = reqLogger.zl.Warn()
		default:
			event = reqLogger.zl.Info()
		}

		event.
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Str("query", r.URL.RawQuery).
			Int("status", wrapped.statusCode).
			Dur("duration", duration).
			Int("response_bytes", wrapped.bytesWritten).
			Str("remote_addr", r.RemoteAddr).
			Str("user_agent", r.UserAgent()).
			Msg("http request")
	})
}

// RequestIDFromContext extracts the request ID stored by the middleware.
func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

// TenantIDFromContext extracts the tenant ID stored by the middleware.
func TenantIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(tenantIDKey).(string); ok {
		return v
	}
	return ""
}

// UserIDFromContext extracts the user ID stored by the middleware.
func UserIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(userIDKey).(string); ok {
		return v
	}
	return ""
}
