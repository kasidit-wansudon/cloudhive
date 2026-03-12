package logger

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// newTestLogger creates a Logger that writes JSON output to the provided buffer.
func newTestLogger(buf *bytes.Buffer, level string) *Logger {
	lvl := parseLevel(level)
	zl := zerolog.New(buf).Level(lvl).With().Timestamp().Logger()
	return &Logger{zl: zl}
}

func TestNewLogger_Creates(t *testing.T) {
	l := NewLogger("info", "json")
	if l == nil {
		t.Fatal("NewLogger returned nil")
	}
}

func TestNewLogger_ConsoleFormat(t *testing.T) {
	l := NewLogger("debug", "console")
	if l == nil {
		t.Fatal("NewLogger with console format returned nil")
	}
}

func TestLogLevels_DebugNotShownAtInfoLevel(t *testing.T) {
	var buf bytes.Buffer
	l := newTestLogger(&buf, "info")

	l.Debug("this should not appear")
	if strings.Contains(buf.String(), "this should not appear") {
		t.Error("debug message should not be visible at info level")
	}

	buf.Reset()
	l.Info("this should appear")
	if !strings.Contains(buf.String(), "this should appear") {
		t.Error("info message should be visible at info level")
	}
}

func TestWithField_AddsField(t *testing.T) {
	var buf bytes.Buffer
	l := newTestLogger(&buf, "info")

	l2 := l.WithField("component", "api")
	l2.Info("hello")

	output := buf.String()
	if !strings.Contains(output, "component") {
		t.Errorf("expected output to contain 'component', got: %s", output)
	}
	if !strings.Contains(output, "api") {
		t.Errorf("expected output to contain 'api', got: %s", output)
	}
}

func TestWithTenantID_AddsCorrectField(t *testing.T) {
	var buf bytes.Buffer
	l := newTestLogger(&buf, "info")

	l2 := l.WithTenantID("tenant-123")
	l2.Info("tenant log")

	output := buf.String()
	if !strings.Contains(output, "tenant_id") {
		t.Errorf("expected output to contain 'tenant_id', got: %s", output)
	}
	if !strings.Contains(output, "tenant-123") {
		t.Errorf("expected output to contain 'tenant-123', got: %s", output)
	}
}

func TestWithUserID_AddsCorrectField(t *testing.T) {
	var buf bytes.Buffer
	l := newTestLogger(&buf, "info")

	l2 := l.WithUserID("user-456")
	l2.Info("user log")

	output := buf.String()
	if !strings.Contains(output, "user_id") {
		t.Errorf("expected output to contain 'user_id', got: %s", output)
	}
	if !strings.Contains(output, "user-456") {
		t.Errorf("expected output to contain 'user-456', got: %s", output)
	}
}

func TestWithRequestID_AddsCorrectField(t *testing.T) {
	var buf bytes.Buffer
	l := newTestLogger(&buf, "info")

	l2 := l.WithRequestID("req-789")
	l2.Info("request log")

	output := buf.String()
	if !strings.Contains(output, "request_id") {
		t.Errorf("expected output to contain 'request_id', got: %s", output)
	}
	if !strings.Contains(output, "req-789") {
		t.Errorf("expected output to contain 'req-789', got: %s", output)
	}
}

func TestFromContext_ReturnsDefaultWhenMissing(t *testing.T) {
	ctx := context.Background()
	l := FromContext(ctx)
	if l == nil {
		t.Fatal("FromContext should return a non-nil default logger")
	}
}

func TestFromContext_ReturnsStoredLogger(t *testing.T) {
	var buf bytes.Buffer
	original := newTestLogger(&buf, "debug")

	ctx := original.NewContext(context.Background())
	recovered := FromContext(ctx)

	recovered.Info("context logger")
	if !strings.Contains(buf.String(), "context logger") {
		t.Error("expected recovered logger to write to the same buffer")
	}
}
