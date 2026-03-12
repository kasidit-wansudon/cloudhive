// Package usage implements usage-based billing and metering for CloudHive.
// It accumulates usage records per tenant and metric, applies aggregation
// rules, and periodically reports aggregated quantities to Stripe for
// metered billing line items.
package usage

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/errors"
	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// AggregationType controls how raw records are collapsed before reporting.
type AggregationType string

const (
	AggregationSum AggregationType = "sum"
	AggregationMax AggregationType = "max"
	AggregationLast AggregationType = "last"
)

// Well-known metric names used across the platform.
const (
	MetricAPICalls    = "api_calls"
	MetricStorageGB   = "storage_gb"
	MetricActiveSeats = "active_seats"
	MetricBandwidthGB = "bandwidth_gb"
)

// Meter defines a billable metric and how it is aggregated.
type Meter struct {
	Name            string          `json:"name"`
	DisplayName     string          `json:"display_name"`
	Unit            string          `json:"unit"`
	AggregationType AggregationType `json:"aggregation_type"`
	StripePriceID   string          `json:"stripe_price_id,omitempty"`
}

// UsageRecord is a single metered event.
type UsageRecord struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Metric    string    `json:"metric"`
	Quantity  float64   `json:"quantity"`
	Timestamp time.Time `json:"timestamp"`
	Reported  bool      `json:"reported"`
}

// UsageSummary is the aggregated view of a metric within a time window.
type UsageSummary struct {
	Metric    string    `json:"metric"`
	Quantity  float64   `json:"quantity"`
	Unit      string    `json:"unit"`
	PeriodStart time.Time `json:"period_start"`
	PeriodEnd   time.Time `json:"period_end"`
}

// StripeUsageReporter abstracts the Stripe metered-billing API.
type StripeUsageReporter interface {
	ReportUsage(ctx context.Context, subscriptionItemID string, quantity int64, timestamp time.Time, idempotencyKey string) error
	GetSubscriptionItemID(ctx context.Context, subscriptionID, priceID string) (string, error)
}

// Repository persists usage records and meter definitions.
type Repository interface {
	SaveRecord(ctx context.Context, rec *UsageRecord) error
	ListRecords(ctx context.Context, tenantID, metric string, from, to time.Time) ([]UsageRecord, error)
	MarkReported(ctx context.Context, ids []string) error
	UnreportedRecords(ctx context.Context, tenantID string) ([]UsageRecord, error)
	GetMeter(ctx context.Context, name string) (*Meter, error)
	ListMeters(ctx context.Context) ([]Meter, error)
	GetStripeSubscriptionID(ctx context.Context, tenantID string) (string, error)
}

// UsageService manages metering and Stripe reporting.
type UsageService struct {
	repo     Repository
	stripe   StripeUsageReporter
	log      *logger.Logger
	meters   map[string]Meter
	mu       sync.RWMutex
	batchMu  sync.Mutex
	batch    []UsageRecord
	batchMax int
	flushInterval time.Duration
	stopCh   chan struct{}
}

// NewUsageService constructs the service and starts the background flush loop.
func NewUsageService(repo Repository, stripe StripeUsageReporter, log *logger.Logger) *UsageService {
	svc := &UsageService{
		repo:          repo,
		stripe:        stripe,
		log:           log.WithField("component", "usage"),
		meters:        make(map[string]Meter),
		batch:         make([]UsageRecord, 0, 256),
		batchMax:      100,
		flushInterval: 60 * time.Second,
		stopCh:        make(chan struct{}),
	}
	go svc.flushLoop()
	return svc
}

// RegisterMeter adds a meter definition to the in-memory cache.
func (s *UsageService) RegisterMeter(m Meter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meters[m.Name] = m
}

// RecordUsage appends a raw usage event. Records are batched in memory and
// flushed to the repository periodically or when the batch is full.
func (s *UsageService) RecordUsage(ctx context.Context, tenantID, metric string, quantity float64) error {
	if quantity < 0 {
		return errors.BadRequest("quantity must be non-negative")
	}

	s.mu.RLock()
	_, known := s.meters[metric]
	s.mu.RUnlock()
	if !known {
		// Try loading from the repository.
		m, err := s.repo.GetMeter(ctx, metric)
		if err != nil {
			return errors.Wrap(errors.CodeBadRequest, fmt.Sprintf("unknown metric %q", metric), err)
		}
		s.RegisterMeter(*m)
	}

	rec := UsageRecord{
		ID:        fmt.Sprintf("ur_%s_%s_%d", tenantID, metric, time.Now().UnixNano()),
		TenantID:  tenantID,
		Metric:    metric,
		Quantity:  quantity,
		Timestamp: time.Now().UTC(),
		Reported:  false,
	}

	s.batchMu.Lock()
	s.batch = append(s.batch, rec)
	shouldFlush := len(s.batch) >= s.batchMax
	s.batchMu.Unlock()

	if shouldFlush {
		if err := s.flushBatch(ctx); err != nil {
			s.log.WithError(err).Error("failed to flush usage batch")
		}
	}

	return nil
}

// flushBatch persists all buffered records to the repository.
func (s *UsageService) flushBatch(ctx context.Context) error {
	s.batchMu.Lock()
	records := make([]UsageRecord, len(s.batch))
	copy(records, s.batch)
	s.batch = s.batch[:0]
	s.batchMu.Unlock()

	for i := range records {
		if err := s.repo.SaveRecord(ctx, &records[i]); err != nil {
			s.log.WithError(err).WithField("record_id", records[i].ID).Error("failed to save usage record")
			// Re-add to the batch for retry.
			s.batchMu.Lock()
			s.batch = append(s.batch, records[i])
			s.batchMu.Unlock()
		}
	}
	return nil
}

// flushLoop runs in the background and periodically flushes the record batch.
func (s *UsageService) flushLoop() {
	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := s.flushBatch(context.Background()); err != nil {
				s.log.WithError(err).Error("periodic flush failed")
			}
		case <-s.stopCh:
			// Drain remaining records on shutdown.
			_ = s.flushBatch(context.Background())
			return
		}
	}
}

// Stop gracefully shuts down the background flush loop.
func (s *UsageService) Stop() {
	close(s.stopCh)
}

// GetCurrentUsage returns the aggregated quantity for a metric in the current
// billing period (start of the current month to now).
func (s *UsageService) GetCurrentUsage(ctx context.Context, tenantID, metric string) (*UsageSummary, error) {
	now := time.Now().UTC()
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return s.getAggregatedUsage(ctx, tenantID, metric, periodStart, now)
}

// GetUsageHistory returns the aggregated quantity for a metric within an
// arbitrary time window.
func (s *UsageService) GetUsageHistory(ctx context.Context, tenantID, metric string, from, to time.Time) (*UsageSummary, error) {
	if to.Before(from) {
		return nil, errors.BadRequest("'to' must be after 'from'")
	}
	return s.getAggregatedUsage(ctx, tenantID, metric, from, to)
}

// getAggregatedUsage applies the meter's aggregation type over the raw records.
func (s *UsageService) getAggregatedUsage(ctx context.Context, tenantID, metric string, from, to time.Time) (*UsageSummary, error) {
	records, err := s.repo.ListRecords(ctx, tenantID, metric, from, to)
	if err != nil {
		return nil, errors.Wrap(errors.CodeInternal, "failed to list usage records", err)
	}

	s.mu.RLock()
	meter, ok := s.meters[metric]
	s.mu.RUnlock()
	if !ok {
		m, err := s.repo.GetMeter(ctx, metric)
		if err != nil {
			return nil, errors.Wrap(errors.CodeBadRequest, "unknown metric", err)
		}
		meter = *m
	}

	var quantity float64
	switch meter.AggregationType {
	case AggregationSum:
		for _, r := range records {
			quantity += r.Quantity
		}
	case AggregationMax:
		for _, r := range records {
			if r.Quantity > quantity {
				quantity = r.Quantity
			}
		}
	case AggregationLast:
		if len(records) > 0 {
			sort.Slice(records, func(i, j int) bool {
				return records[i].Timestamp.Before(records[j].Timestamp)
			})
			quantity = records[len(records)-1].Quantity
		}
	default:
		for _, r := range records {
			quantity += r.Quantity
		}
	}

	return &UsageSummary{
		Metric:      metric,
		Quantity:    quantity,
		Unit:        meter.Unit,
		PeriodStart: from,
		PeriodEnd:   to,
	}, nil
}

// ReportToStripe aggregates unreported records for a tenant and pushes the
// totals to Stripe metered billing.
func (s *UsageService) ReportToStripe(ctx context.Context, tenantID string) error {
	records, err := s.repo.UnreportedRecords(ctx, tenantID)
	if err != nil {
		return errors.Wrap(errors.CodeInternal, "failed to fetch unreported records", err)
	}
	if len(records) == 0 {
		return nil
	}

	stripeSubID, err := s.repo.GetStripeSubscriptionID(ctx, tenantID)
	if err != nil {
		return errors.Wrap(errors.CodeBillingError, "failed to resolve Stripe subscription", err)
	}

	// Group records by metric.
	groups := make(map[string][]UsageRecord)
	for _, r := range records {
		groups[r.Metric] = append(groups[r.Metric], r)
	}

	var reportedIDs []string

	for metric, recs := range groups {
		s.mu.RLock()
		meter, ok := s.meters[metric]
		s.mu.RUnlock()
		if !ok {
			s.log.WithField("metric", metric).Warn("skipping unknown metric during Stripe report")
			continue
		}
		if meter.StripePriceID == "" {
			continue
		}

		var total float64
		for _, r := range recs {
			total += r.Quantity
		}

		subItemID, err := s.stripe.GetSubscriptionItemID(ctx, stripeSubID, meter.StripePriceID)
		if err != nil {
			s.log.WithError(err).WithField("metric", metric).Error("failed to resolve subscription item")
			continue
		}

		idempotencyKey := fmt.Sprintf("%s_%s_%d", tenantID, metric, time.Now().Unix())
		if err := s.stripe.ReportUsage(ctx, subItemID, int64(total), time.Now().UTC(), idempotencyKey); err != nil {
			s.log.WithError(err).WithField("metric", metric).Error("failed to report usage to Stripe")
			continue
		}

		for _, r := range recs {
			reportedIDs = append(reportedIDs, r.ID)
		}
	}

	if len(reportedIDs) > 0 {
		if err := s.repo.MarkReported(ctx, reportedIDs); err != nil {
			return errors.Wrap(errors.CodeInternal, "failed to mark records as reported", err)
		}
	}

	s.log.WithField("tenant_id", tenantID).WithField("records", len(reportedIDs)).Info("usage reported to Stripe")
	return nil
}
