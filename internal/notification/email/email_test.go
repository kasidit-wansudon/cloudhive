package email

import (
	"strings"
	"testing"
)

func TestRenderTemplateSimple(t *testing.T) {
	tmpl := "Hello, {{.Name}}!"
	data := map[string]interface{}{"Name": "Alice"}
	result, err := renderTemplate(tmpl, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "Hello, Alice!" {
		t.Errorf("expected %q, got %q", "Hello, Alice!", result)
	}
}

func TestRenderTemplateMultipleVars(t *testing.T) {
	tmpl := "Hi {{.Name}}, welcome to {{.App}}."
	data := map[string]interface{}{"Name": "Bob", "App": "CloudHive"}
	result, err := renderTemplate(tmpl, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "Hi Bob, welcome to CloudHive."
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

func TestRenderTemplateHTMLEscaping(t *testing.T) {
	tmpl := "Value: {{.Input}}"
	data := map[string]interface{}{"Input": "<script>alert('xss')</script>"}
	result, err := renderTemplate(tmpl, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(result, "<script>") {
		t.Error("expected HTML to be escaped, but found raw <script> tag")
	}
}

func TestRenderTemplateInvalidSyntax(t *testing.T) {
	tmpl := "Hello, {{.Name"
	data := map[string]interface{}{"Name": "Alice"}
	_, err := renderTemplate(tmpl, data)
	if err == nil {
		t.Fatal("expected error for invalid template syntax, got nil")
	}
}

func TestBuiltinTemplatesRegistered(t *testing.T) {
	cfg := SMTPConfig{Host: "localhost", Port: 25, From: "test@example.com"}
	svc := NewEmailService(cfg, 1)

	expected := []string{"welcome", "invite", "password_reset", "billing_alert", "mfa_code"}
	for _, name := range expected {
		if _, ok := svc.templates[name]; !ok {
			t.Errorf("expected builtin template %q to be registered", name)
		}
	}
}

func TestRegisterCustomTemplate(t *testing.T) {
	cfg := SMTPConfig{Host: "localhost", Port: 25, From: "test@example.com"}
	svc := NewEmailService(cfg, 1)

	custom := &Template{
		Name:     "custom_alert",
		Subject:  "Alert: {{.Title}}",
		HTMLBody: "<p>{{.Message}}</p>",
		TextBody: "{{.Message}}",
	}
	svc.RegisterTemplate(custom)

	tmpl, ok := svc.templates["custom_alert"]
	if !ok {
		t.Fatal("expected custom template to be registered")
	}
	if tmpl.Subject != "Alert: {{.Title}}" {
		t.Errorf("expected subject %q, got %q", "Alert: {{.Title}}", tmpl.Subject)
	}
}

func TestBuildMessagePlainText(t *testing.T) {
	msg := buildMessage("sender@test.com", []string{"rcpt@test.com"}, "Test Subject", "Hello body", "")
	if !strings.Contains(msg, "From: sender@test.com") {
		t.Error("expected From header in message")
	}
	if !strings.Contains(msg, "To: rcpt@test.com") {
		t.Error("expected To header in message")
	}
	if !strings.Contains(msg, "Subject: Test Subject") {
		t.Error("expected Subject header in message")
	}
	if !strings.Contains(msg, "text/plain") {
		t.Error("expected text/plain content type for plain text message")
	}
	if strings.Contains(msg, "multipart/alternative") {
		t.Error("expected no multipart for plain text only message")
	}
}

func TestBuildMessageMultipart(t *testing.T) {
	msg := buildMessage("sender@test.com", []string{"rcpt@test.com"}, "Subject", "text body", "<p>html body</p>")
	if !strings.Contains(msg, "multipart/alternative") {
		t.Error("expected multipart/alternative content type for HTML message")
	}
	if !strings.Contains(msg, "text/plain") {
		t.Error("expected text/plain part in multipart message")
	}
	if !strings.Contains(msg, "text/html") {
		t.Error("expected text/html part in multipart message")
	}
	if !strings.Contains(msg, "text body") {
		t.Error("expected text body content in message")
	}
	if !strings.Contains(msg, "<p>html body</p>") {
		t.Error("expected html body content in message")
	}
}

func TestBuildMessageMultipleRecipients(t *testing.T) {
	msg := buildMessage("from@test.com", []string{"a@test.com", "b@test.com"}, "Hi", "body", "")
	if !strings.Contains(msg, "a@test.com, b@test.com") {
		t.Error("expected both recipients in To header")
	}
}

func TestNewEmailServiceDefaultPoolSize(t *testing.T) {
	cfg := SMTPConfig{Host: "localhost", Port: 25, From: "test@example.com"}
	svc := NewEmailService(cfg, 0)
	if svc.poolSize != 5 {
		t.Errorf("expected default pool size 5, got %d", svc.poolSize)
	}
}

func TestNewEmailServiceCustomPoolSize(t *testing.T) {
	cfg := SMTPConfig{Host: "localhost", Port: 25, From: "test@example.com"}
	svc := NewEmailService(cfg, 10)
	if svc.poolSize != 10 {
		t.Errorf("expected pool size 10, got %d", svc.poolSize)
	}
}

func TestSMTPConfigAddr(t *testing.T) {
	cfg := &SMTPConfig{Host: "smtp.example.com", Port: 587}
	addr := cfg.addr()
	if addr != "smtp.example.com:587" {
		t.Errorf("expected %q, got %q", "smtp.example.com:587", addr)
	}
}
