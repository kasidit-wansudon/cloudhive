// Package email implements an SMTP-based email service for CloudHive with
// connection pooling, retry logic, and built-in HTML/text templates for
// common transactional emails (welcome, invite, password reset, etc.).
package email

import (
	"bytes"
	"fmt"
	"html/template"
	"net"
	"net/smtp"
	"strings"
	"sync"
	"time"
)

// SMTPConfig holds the connection parameters for the SMTP server.
type SMTPConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	UseTLS   bool   `json:"use_tls"`
}

// addr returns the host:port string.
func (c *SMTPConfig) addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// Template describes a named email template with both HTML and plain-text
// bodies. The bodies are Go html/template strings rendered with a
// map[string]interface{} data context.
type Template struct {
	Name     string `json:"name"`
	Subject  string `json:"subject"`
	HTMLBody string `json:"html_body"`
	TextBody string `json:"text_body"`
}

// EmailService sends transactional emails via SMTP with connection pooling
// and automatic retries.
type EmailService struct {
	config    SMTPConfig
	templates map[string]*Template
	pool      chan smtp.Client
	poolSize  int
	mu        sync.Mutex

	maxRetries int
	retryDelay time.Duration
}

// NewEmailService creates an EmailService pre-loaded with the built-in
// templates. poolSize controls the number of persistent SMTP connections.
func NewEmailService(config SMTPConfig, poolSize int) *EmailService {
	if poolSize <= 0 {
		poolSize = 5
	}
	es := &EmailService{
		config:     config,
		templates:  make(map[string]*Template),
		pool:       make(chan smtp.Client, poolSize),
		poolSize:   poolSize,
		maxRetries: 3,
		retryDelay: 500 * time.Millisecond,
	}
	es.registerBuiltinTemplates()
	return es
}

// ---------- connection pool ----------

// getClient returns an SMTP client from the pool or dials a new one.
func (es *EmailService) getClient() (*smtp.Client, error) {
	select {
	case c := <-es.pool:
		// Verify the pooled connection is still alive.
		if err := c.Noop(); err == nil {
			return &c, nil
		}
		// Stale connection; fall through and create a new one.
	default:
	}
	return es.dial()
}

// putClient returns a client to the pool, or closes it if the pool is full.
func (es *EmailService) putClient(c *smtp.Client) {
	select {
	case es.pool <- *c:
	default:
		_ = c.Quit()
	}
}

func (es *EmailService) dial() (*smtp.Client, error) {
	conn, err := net.DialTimeout("tcp", es.config.addr(), 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("email: dial %s: %w", es.config.addr(), err)
	}

	client, err := smtp.NewClient(conn, es.config.Host)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("email: smtp client: %w", err)
	}

	// Authenticate if credentials are provided.
	if es.config.Username != "" {
		auth := smtp.PlainAuth("", es.config.Username, es.config.Password, es.config.Host)
		if err := client.Auth(auth); err != nil {
			client.Quit()
			return nil, fmt.Errorf("email: auth: %w", err)
		}
	}

	return client, nil
}

// ---------- sending ----------

// Send dispatches a plain-text email to a single recipient with retry logic.
func (es *EmailService) Send(to, subject, body string) error {
	return es.sendWithRetry([]string{to}, subject, body, "")
}

// SendTemplate renders the named template with the provided data and sends
// the resulting email to the given recipient.
func (es *EmailService) SendTemplate(to, templateName string, data map[string]interface{}) error {
	tmpl, ok := es.templates[templateName]
	if !ok {
		return fmt.Errorf("email: template %q not found", templateName)
	}

	htmlBody, err := renderTemplate(tmpl.HTMLBody, data)
	if err != nil {
		return fmt.Errorf("email: render html for %q: %w", templateName, err)
	}

	textBody, err := renderTemplate(tmpl.TextBody, data)
	if err != nil {
		return fmt.Errorf("email: render text for %q: %w", templateName, err)
	}

	subject, err := renderTemplate(tmpl.Subject, data)
	if err != nil {
		return fmt.Errorf("email: render subject for %q: %w", templateName, err)
	}

	return es.sendWithRetry([]string{to}, subject, textBody, htmlBody)
}

// SendBulk sends the same message to multiple recipients. Each recipient
// receives an individual email (no CC/BCC leak).
func (es *EmailService) SendBulk(recipients []string, subject, body string) []error {
	var errs []error
	for _, rcpt := range recipients {
		if err := es.sendWithRetry([]string{rcpt}, subject, body, ""); err != nil {
			errs = append(errs, fmt.Errorf("email: send to %s: %w", rcpt, err))
		}
	}
	return errs
}

// sendWithRetry attempts to deliver the message up to maxRetries times.
func (es *EmailService) sendWithRetry(recipients []string, subject, textBody, htmlBody string) error {
	var lastErr error
	for attempt := 0; attempt <= es.maxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(es.retryDelay * time.Duration(attempt))
		}
		lastErr = es.sendMessage(recipients, subject, textBody, htmlBody)
		if lastErr == nil {
			return nil
		}
	}
	return fmt.Errorf("email: send failed after %d attempts: %w", es.maxRetries+1, lastErr)
}

// sendMessage performs one send attempt using a pooled SMTP connection.
func (es *EmailService) sendMessage(recipients []string, subject, textBody, htmlBody string) error {
	client, err := es.getClient()
	if err != nil {
		return err
	}
	defer es.putClient(client)

	if err := client.Mail(es.config.From); err != nil {
		return fmt.Errorf("email: MAIL FROM: %w", err)
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("email: RCPT TO %s: %w", rcpt, err)
		}
	}

	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("email: DATA: %w", err)
	}

	msg := buildMessage(es.config.From, recipients, subject, textBody, htmlBody)
	if _, err := wc.Write([]byte(msg)); err != nil {
		wc.Close()
		return fmt.Errorf("email: write body: %w", err)
	}
	return wc.Close()
}

// buildMessage constructs a MIME message. When htmlBody is non-empty a
// multipart/alternative message is produced.
func buildMessage(from string, to []string, subject, textBody, htmlBody string) string {
	var buf bytes.Buffer
	boundary := "==CloudHiveBoundary=="

	buf.WriteString(fmt.Sprintf("From: %s\r\n", from))
	buf.WriteString(fmt.Sprintf("To: %s\r\n", strings.Join(to, ", ")))
	buf.WriteString(fmt.Sprintf("Subject: %s\r\n", subject))
	buf.WriteString("MIME-Version: 1.0\r\n")

	if htmlBody != "" {
		buf.WriteString(fmt.Sprintf("Content-Type: multipart/alternative; boundary=%q\r\n", boundary))
		buf.WriteString("\r\n")
		// Text part.
		buf.WriteString(fmt.Sprintf("--%s\r\n", boundary))
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
		buf.WriteString(textBody)
		buf.WriteString("\r\n")
		// HTML part.
		buf.WriteString(fmt.Sprintf("--%s\r\n", boundary))
		buf.WriteString("Content-Type: text/html; charset=UTF-8\r\n\r\n")
		buf.WriteString(htmlBody)
		buf.WriteString("\r\n")
		buf.WriteString(fmt.Sprintf("--%s--\r\n", boundary))
	} else {
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
		buf.WriteString(textBody)
	}

	return buf.String()
}

// ---------- template management ----------

// RegisterTemplate adds or replaces a named template.
func (es *EmailService) RegisterTemplate(tmpl *Template) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.templates[tmpl.Name] = tmpl
}

func (es *EmailService) registerBuiltinTemplates() {
	builtins := []*Template{
		{
			Name:    "welcome",
			Subject: "Welcome to CloudHive, {{.Name}}!",
			HTMLBody: `<h1>Welcome, {{.Name}}!</h1>
<p>Thanks for signing up for CloudHive. Your account is ready to go.</p>
<p>Get started by visiting your <a href="{{.DashboardURL}}">dashboard</a>.</p>`,
			TextBody: `Welcome, {{.Name}}!

Thanks for signing up for CloudHive. Your account is ready to go.
Visit your dashboard: {{.DashboardURL}}`,
		},
		{
			Name:    "invite",
			Subject: "You've been invited to {{.TenantName}} on CloudHive",
			HTMLBody: `<h1>You're invited!</h1>
<p>{{.InviterName}} has invited you to join <strong>{{.TenantName}}</strong> on CloudHive.</p>
<p><a href="{{.InviteURL}}">Accept Invitation</a></p>
<p>This link expires in 7 days.</p>`,
			TextBody: `You're invited!

{{.InviterName}} has invited you to join {{.TenantName}} on CloudHive.
Accept your invitation: {{.InviteURL}}

This link expires in 7 days.`,
		},
		{
			Name:    "password_reset",
			Subject: "Reset your CloudHive password",
			HTMLBody: `<h1>Password Reset</h1>
<p>We received a request to reset your password. Click the link below to choose a new one:</p>
<p><a href="{{.ResetURL}}">Reset Password</a></p>
<p>This link expires in 1 hour. If you didn't request this, you can safely ignore this email.</p>`,
			TextBody: `Password Reset

We received a request to reset your password. Use this link to choose a new one:
{{.ResetURL}}

This link expires in 1 hour. If you didn't request this, you can safely ignore this email.`,
		},
		{
			Name:    "billing_alert",
			Subject: "CloudHive Billing Alert: {{.AlertType}}",
			HTMLBody: `<h1>Billing Alert</h1>
<p>This is an automated alert for your account <strong>{{.TenantName}}</strong>.</p>
<p><strong>Alert:</strong> {{.Message}}</p>
<p>Current balance: {{.Amount}}</p>
<p><a href="{{.BillingURL}}">View Billing Details</a></p>`,
			TextBody: `Billing Alert

Account: {{.TenantName}}
Alert: {{.Message}}
Current balance: {{.Amount}}

View billing details: {{.BillingURL}}`,
		},
		{
			Name:    "mfa_code",
			Subject: "Your CloudHive verification code",
			HTMLBody: `<h1>Verification Code</h1>
<p>Your CloudHive verification code is:</p>
<p style="font-size:32px;font-weight:bold;letter-spacing:4px;">{{.Code}}</p>
<p>This code expires in {{.ExpiresIn}} minutes. Do not share this code with anyone.</p>`,
			TextBody: `Your CloudHive verification code is: {{.Code}}

This code expires in {{.ExpiresIn}} minutes. Do not share this code with anyone.`,
		},
	}

	for _, t := range builtins {
		es.templates[t.Name] = t
	}
}

// renderTemplate executes a template string with the provided data map.
func renderTemplate(tmplStr string, data map[string]interface{}) (string, error) {
	t, err := template.New("email").Parse(tmplStr)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
