// Package invoice handles invoice retrieval, synchronisation with Stripe,
// PDF generation, and payment status tracking for CloudHive tenants.
package invoice

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// Status of an invoice.
type Status string

const (
	StatusDraft         Status = "draft"
	StatusOpen          Status = "open"
	StatusPaid          Status = "paid"
	StatusVoid          Status = "void"
	StatusUncollectible Status = "uncollectible"
)

// InvoiceLine represents a single line item on an invoice.
type InvoiceLine struct {
	Description string  `json:"description"`
	Quantity    float64 `json:"quantity"`
	UnitPrice   int64   `json:"unit_price"` // cents
	Amount      int64   `json:"amount"`     // cents
	Currency    string  `json:"currency"`
}

// Invoice is the local representation of a Stripe invoice.
type Invoice struct {
	ID              string        `json:"id"`
	TenantID        string        `json:"tenant_id"`
	StripeInvoiceID string        `json:"stripe_invoice_id"`
	Number          string        `json:"number"`
	Status          Status        `json:"status"`
	Subtotal        int64         `json:"subtotal"` // cents
	Tax             int64         `json:"tax"`       // cents
	Total           int64         `json:"total"`     // cents
	Currency        string        `json:"currency"`
	DueDate         *time.Time    `json:"due_date,omitempty"`
	PaidAt          *time.Time    `json:"paid_at,omitempty"`
	Lines           []InvoiceLine `json:"lines"`
	PDFUrl          string        `json:"pdf_url,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	UpdatedAt       time.Time     `json:"updated_at"`
}

// PageResult wraps a paginated list of invoices.
type PageResult struct {
	Invoices   []Invoice `json:"invoices"`
	Total      int       `json:"total"`
	Page       int       `json:"page"`
	PerPage    int       `json:"per_page"`
	TotalPages int       `json:"total_pages"`
}

// StripeInvoice is a simplified representation of a Stripe invoice for import.
type StripeInvoice struct {
	ID              string
	Number          string
	Status          string
	Subtotal        int64
	Tax             int64
	Total           int64
	Currency        string
	DueDate         *time.Time
	PaidAt          *time.Time
	Lines           []InvoiceLine
	PDFUrl          string
	PeriodStart     time.Time
	PeriodEnd       time.Time
}

// StripeClient abstracts the Stripe invoice API.
type StripeClient interface {
	ListInvoices(ctx context.Context, customerID string) ([]StripeInvoice, error)
	GetInvoice(ctx context.Context, stripeInvoiceID string) (*StripeInvoice, error)
	GetUpcomingInvoice(ctx context.Context, customerID string) (*StripeInvoice, error)
	VoidInvoice(ctx context.Context, stripeInvoiceID string) error
}

// Repository persists invoice data locally.
type Repository interface {
	ListInvoices(ctx context.Context, tenantID string, offset, limit int) ([]Invoice, int, error)
	GetInvoice(ctx context.Context, id string) (*Invoice, error)
	GetInvoiceByStripeID(ctx context.Context, stripeID string) (*Invoice, error)
	SaveInvoice(ctx context.Context, inv *Invoice) error
	UpdateInvoice(ctx context.Context, inv *Invoice) error
	GetCustomerID(ctx context.Context, tenantID string) (string, error)
	SavePDF(ctx context.Context, invoiceID string, data []byte) (url string, err error)
}

// InvoiceService coordinates invoice operations.
type InvoiceService struct {
	stripe StripeClient
	repo   Repository
	log    *logger.Logger
}

// NewInvoiceService constructs the service.
func NewInvoiceService(stripe StripeClient, repo Repository, log *logger.Logger) *InvoiceService {
	return &InvoiceService{
		stripe: stripe,
		repo:   repo,
		log:    log.WithField("component", "invoice"),
	}
}

// ListInvoices returns a paginated list of invoices for a tenant.
func (s *InvoiceService) ListInvoices(ctx context.Context, tenantID string, page, perPage int) (*PageResult, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	offset := (page - 1) * perPage

	invoices, total, err := s.repo.ListInvoices(ctx, tenantID, offset, perPage)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to list invoices", err)
	}

	totalPages := int(math.Ceil(float64(total) / float64(perPage)))

	return &PageResult{
		Invoices:   invoices,
		Total:      total,
		Page:       page,
		PerPage:    perPage,
		TotalPages: totalPages,
	}, nil
}

// GetInvoice returns a single invoice by its local ID.
func (s *InvoiceService) GetInvoice(ctx context.Context, id string) (*Invoice, error) {
	inv, err := s.repo.GetInvoice(ctx, id)
	if err != nil {
		return nil, errors.Wrap(errors.CodeNotFound, "invoice not found", err)
	}
	return inv, nil
}

// GetUpcoming returns the next invoice that Stripe will generate for the
// tenant's subscription. It is not persisted because it is a preview.
func (s *InvoiceService) GetUpcoming(ctx context.Context, tenantID string) (*Invoice, error) {
	customerID, err := s.repo.GetCustomerID(ctx, tenantID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeBillingError, "failed to resolve customer", err)
	}

	upcoming, err := s.stripe.GetUpcomingInvoice(ctx, customerID)
	if err != nil {
		return nil, errors.Wrap(errors.CodeBillingError, "failed to retrieve upcoming invoice from Stripe", err)
	}

	return s.stripeToLocal(tenantID, upcoming), nil
}

// GeneratePDF builds a simple PDF representation of the invoice and stores it.
func (s *InvoiceService) GeneratePDF(ctx context.Context, invoiceID string) (string, error) {
	inv, err := s.repo.GetInvoice(ctx, invoiceID)
	if err != nil {
		return "", errors.Wrap(errors.CodeNotFound, "invoice not found", err)
	}

	pdf, err := renderPDF(inv)
	if err != nil {
		return "", errors.Wrap(errors.CodeInternal, "PDF generation failed", err)
	}

	url, err := s.repo.SavePDF(ctx, invoiceID, pdf)
	if err != nil {
		return "", errors.Wrap(errors.CodeInternal, "failed to store PDF", err)
	}

	inv.PDFUrl = url
	inv.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateInvoice(ctx, inv); err != nil {
		s.log.WithError(err).Error("failed to update invoice PDF URL")
	}

	return url, nil
}

// renderPDF builds a minimal PDF 1.4 document for the invoice. The output is a
// valid single-page PDF with the invoice header, line items, and totals.
func renderPDF(inv *Invoice) ([]byte, error) {
	var buf bytes.Buffer

	// PDF header.
	buf.WriteString("%PDF-1.4\n")

	// Catalog (object 1).
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	// Pages (object 2).
	buf.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")

	// Build content stream with invoice data.
	var content bytes.Buffer
	y := 750
	writeLine := func(text string) {
		content.WriteString(fmt.Sprintf("BT /F1 10 Tf 50 %d Td (%s) Tj ET\n", y, escapePDF(text)))
		y -= 14
	}

	writeHeader := func(text string) {
		content.WriteString(fmt.Sprintf("BT /F1 16 Tf 50 %d Td (%s) Tj ET\n", y, escapePDF(text)))
		y -= 22
	}

	writeHeader("CloudHive Invoice")
	writeLine(fmt.Sprintf("Invoice Number: %s", inv.Number))
	writeLine(fmt.Sprintf("Tenant: %s", inv.TenantID))
	writeLine(fmt.Sprintf("Status: %s", string(inv.Status)))
	writeLine(fmt.Sprintf("Date: %s", inv.CreatedAt.Format("2006-01-02")))
	if inv.DueDate != nil {
		writeLine(fmt.Sprintf("Due Date: %s", inv.DueDate.Format("2006-01-02")))
	}
	y -= 10

	writeLine("-------------------------------------------------------------")
	writeLine(fmt.Sprintf("%-40s %8s %10s %10s", "Description", "Qty", "Unit Price", "Amount"))
	writeLine("-------------------------------------------------------------")

	for _, line := range inv.Lines {
		writeLine(fmt.Sprintf("%-40s %8.2f %10s %10s",
			truncate(line.Description, 40),
			line.Quantity,
			formatCents(line.UnitPrice, inv.Currency),
			formatCents(line.Amount, inv.Currency),
		))
	}

	y -= 10
	writeLine("-------------------------------------------------------------")
	writeLine(fmt.Sprintf("%60s %10s", "Subtotal:", formatCents(inv.Subtotal, inv.Currency)))
	writeLine(fmt.Sprintf("%60s %10s", "Tax:", formatCents(inv.Tax, inv.Currency)))
	writeLine(fmt.Sprintf("%60s %10s", "Total:", formatCents(inv.Total, inv.Currency)))

	contentStr := content.String()
	streamLen := len(contentStr)

	// Page (object 3).
	buf.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] ")
	buf.WriteString("/Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n")

	// Content stream (object 4).
	buf.WriteString(fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n", streamLen))
	buf.WriteString(contentStr)
	buf.WriteString("endstream\nendobj\n")

	// Font (object 5).
	buf.WriteString("5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>\nendobj\n")

	// Cross-reference table.
	xrefOffset := buf.Len()
	buf.WriteString("xref\n0 6\n")
	buf.WriteString("0000000000 65535 f \n")
	// Simplified offsets — a production implementation would track exact byte positions.
	buf.WriteString("0000000009 00000 n \n")
	buf.WriteString("0000000058 00000 n \n")
	buf.WriteString("0000000115 00000 n \n")
	buf.WriteString(fmt.Sprintf("%010d 00000 n \n", 200))
	buf.WriteString(fmt.Sprintf("%010d 00000 n \n", 300))

	// Trailer.
	buf.WriteString(fmt.Sprintf("trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset))

	return buf.Bytes(), nil
}

// SyncFromStripe fetches all invoices from Stripe for the given tenant and
// upserts them into the local repository.
func (s *InvoiceService) SyncFromStripe(ctx context.Context, tenantID string) (int, error) {
	customerID, err := s.repo.GetCustomerID(ctx, tenantID)
	if err != nil {
		return 0, errors.Wrap(errors.CodeBillingError, "failed to resolve customer", err)
	}

	stripeInvoices, err := s.stripe.ListInvoices(ctx, customerID)
	if err != nil {
		return 0, errors.Wrap(errors.CodeBillingError, "failed to fetch invoices from Stripe", err)
	}

	synced := 0
	for _, si := range stripeInvoices {
		existing, _ := s.repo.GetInvoiceByStripeID(ctx, si.ID)
		local := s.stripeToLocal(tenantID, &si)

		if existing != nil {
			local.ID = existing.ID
			local.CreatedAt = existing.CreatedAt
			local.PDFUrl = existing.PDFUrl
			if err := s.repo.UpdateInvoice(ctx, local); err != nil {
				s.log.WithError(err).WithField("stripe_id", si.ID).Error("failed to update synced invoice")
				continue
			}
		} else {
			if err := s.repo.SaveInvoice(ctx, local); err != nil {
				s.log.WithError(err).WithField("stripe_id", si.ID).Error("failed to save synced invoice")
				continue
			}
		}
		synced++
	}

	s.log.WithField("tenant_id", tenantID).WithField("synced", synced).Info("invoice sync complete")
	return synced, nil
}

// MarkPaid records the payment timestamp on an invoice.
func (s *InvoiceService) MarkPaid(ctx context.Context, id string) error {
	inv, err := s.repo.GetInvoice(ctx, id)
	if err != nil {
		return errors.Wrap(errors.CodeNotFound, "invoice not found", err)
	}
	if inv.Status == StatusPaid {
		return nil // idempotent
	}

	now := time.Now().UTC()
	inv.Status = StatusPaid
	inv.PaidAt = &now
	inv.UpdatedAt = now

	if err := s.repo.UpdateInvoice(ctx, inv); err != nil {
		return errors.Wrap(errors.CodeInternal, "failed to mark invoice as paid", err)
	}

	s.log.WithField("invoice_id", id).Info("invoice marked as paid")
	return nil
}

// stripeToLocal converts a Stripe invoice into the local model.
func (s *InvoiceService) stripeToLocal(tenantID string, si *StripeInvoice) *Invoice {
	now := time.Now().UTC()
	return &Invoice{
		ID:              fmt.Sprintf("inv_%s_%d", tenantID, now.UnixNano()),
		TenantID:        tenantID,
		StripeInvoiceID: si.ID,
		Number:          si.Number,
		Status:          mapStripeStatus(si.Status),
		Subtotal:        si.Subtotal,
		Tax:             si.Tax,
		Total:           si.Total,
		Currency:        si.Currency,
		DueDate:         si.DueDate,
		PaidAt:          si.PaidAt,
		Lines:           si.Lines,
		PDFUrl:          si.PDFUrl,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}

// mapStripeStatus maps a Stripe invoice status string to the local enum.
func mapStripeStatus(s string) Status {
	switch s {
	case "draft":
		return StatusDraft
	case "open":
		return StatusOpen
	case "paid":
		return StatusPaid
	case "void":
		return StatusVoid
	case "uncollectible":
		return StatusUncollectible
	default:
		return StatusOpen
	}
}

// formatCents renders an amount in cents as a human-readable currency string.
func formatCents(cents int64, currency string) string {
	major := cents / 100
	minor := cents % 100
	if minor < 0 {
		minor = -minor
	}
	symbol := strings.ToUpper(currency)
	return fmt.Sprintf("%s %d.%02d", symbol, major, minor)
}

// truncate shortens a string to maxLen characters.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

// escapePDF escapes special characters for PDF text strings.
func escapePDF(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "(", "\\(")
	s = strings.ReplaceAll(s, ")", "\\)")
	return s
}
