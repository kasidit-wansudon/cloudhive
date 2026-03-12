package usage

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kasidit-wansudon/cloudhive/internal/pkg/logger"
)

// ---------- mocks ----------

type mockUsageRepo struct {
	records []UsageRecord
	meters  map[string]*Meter
}

func newMockUsageRepo() *mockUsageRepo {
	return &mockUsageRepo{
		records: make([]UsageRecord, 0),
		meters:  make(map[string]*Meter),
	}
}
func (m *mockUsageRepo) SaveRecord(_ context.Context, rec *UsageRecord) error {
	m.records = append(m.records, *rec)
	return nil
}
func (m *mockUsageRepo) ListRecords(_ context.Context, tenantID, metric string, from, to time.Time) ([]UsageRecord, error) {
	var out []UsageRecord
	for _, r := range m.records {
		if r.TenantID == tenantID && r.Metric == metric &&
			!r.Timestamp.Before(from) && !r.Timestamp.After(to) {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *mockUsageRepo) MarkReported(_ context.Context, ids []string) error { return nil }
func (m *mockUsageRepo) UnreportedRecords(_ context.Context, _ string) ([]UsageRecord, error) {
	return nil, nil
}
func (m *mockUsageRepo) GetMeter(_ context.Context, name string) (*Meter, error) {
	mt, ok := m.meters[name]
	if !ok {
		return nil, fmt.Errorf("meter not found")
	}
	return mt, nil
}
func (m *mockUsageRepo) ListMeters(_ context.Context) ([]Meter, error) { return nil, nil }
func (m *mockUsageRepo) GetStripeSubscriptionID(_ context.Context, _ string) (string, error) {
	return "sub_test", nil
}

type mockStripeReporter struct{}

func (m *mockStripeReporter) ReportUsage(_ context.Context, _ string, _ int64, _ time.Time, _ string) error {
	return nil
}
func (m *mockStripeReporter) GetSubscriptionItemID(_ context.Context, _, _ string) (string, error) {
	return "si_test", nil
}

func newTestUsageService(repo *mockUsageRepo) *UsageService {
	log := logger.NewLogger("error", "json")
	svc := &UsageService{
		repo:          repo,
		stripe:        &mockStripeReporter{},
		log:           log.WithField("component", "usage"),
		meters:        make(map[string]Meter),
		batch:         make([]UsageRecord, 0, 256),
		batchMax:      100,
		flushInterval: 60 * time.Second,
		stopCh:        make(chan struct{}),
	}
	return svc
}

// ---------- tests ----------

func TestRecordUsageAddsRecords(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	defer svc.Stop()

	svc.RegisterMeter(Meter{Name: MetricAPICalls, DisplayName: "API Calls", Unit: "calls", AggregationType: AggregationSum})

	ctx := context.Background()
	if err := svc.RecordUsage(ctx, "t1", MetricAPICalls, 10); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := svc.RecordUsage(ctx, "t1", MetricAPICalls, 5); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	svc.batchMu.Lock()
	count := len(svc.batch)
	svc.batchMu.Unlock()

	if count != 2 {
		t.Errorf("expected 2 records in batch, got %d", count)
	}
}

func TestGetCurrentUsageReturnsCorrectTotal(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	defer svc.Stop()

	svc.RegisterMeter(Meter{Name: MetricAPICalls, DisplayName: "API Calls", Unit: "calls", AggregationType: AggregationSum})

	now := time.Now().UTC()
	repo.records = []UsageRecord{
		{ID: "r1", TenantID: "t1", Metric: MetricAPICalls, Quantity: 100, Timestamp: now.Add(-1 * time.Hour)},
		{ID: "r2", TenantID: "t1", Metric: MetricAPICalls, Quantity: 50, Timestamp: now.Add(-30 * time.Minute)},
	}

	ctx := context.Background()
	summary, err := svc.GetCurrentUsage(ctx, "t1", MetricAPICalls)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.Quantity != 150 {
		t.Errorf("expected quantity 150, got %f", summary.Quantity)
	}
	if summary.Metric != MetricAPICalls {
		t.Errorf("expected metric %q, got %q", MetricAPICalls, summary.Metric)
	}
}

func TestUsageAggregationByMetric(t *testing.T) {
	tests := []struct {
		name        string
		aggType     AggregationType
		quantities  []float64
		expectedQty float64
	}{
		{"sum aggregation", AggregationSum, []float64{10, 20, 30}, 60},
		{"max aggregation", AggregationMax, []float64{10, 50, 30}, 50},
		{"last aggregation", AggregationLast, []float64{10, 20, 99}, 99},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newMockUsageRepo()
			svc := newTestUsageService(repo)
			defer svc.Stop()

			svc.RegisterMeter(Meter{Name: "test_metric", Unit: "units", AggregationType: tt.aggType})

			now := time.Now().UTC()
			for i, q := range tt.quantities {
				repo.records = append(repo.records, UsageRecord{
					ID:        fmt.Sprintf("r%d", i),
					TenantID:  "t1",
					Metric:    "test_metric",
					Quantity:  q,
					Timestamp: now.Add(time.Duration(i) * time.Minute),
				})
			}

			ctx := context.Background()
			from := now.Add(-1 * time.Hour)
			summary, err := svc.GetUsageHistory(ctx, "t1", "test_metric", from, now.Add(time.Hour))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if summary.Quantity != tt.expectedQty {
				t.Errorf("expected quantity %f, got %f", tt.expectedQty, summary.Quantity)
			}
		})
	}
}

func TestEmptyUsageReturnsZero(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	defer svc.Stop()

	svc.RegisterMeter(Meter{Name: MetricStorageGB, Unit: "GB", AggregationType: AggregationSum})

	ctx := context.Background()
	summary, err := svc.GetCurrentUsage(ctx, "t_empty", MetricStorageGB)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.Quantity != 0 {
		t.Errorf("expected quantity 0 for empty usage, got %f", summary.Quantity)
	}
}

func TestUsageHistoryRespectsTimeRange(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	defer svc.Stop()

	svc.RegisterMeter(Meter{Name: MetricAPICalls, Unit: "calls", AggregationType: AggregationSum})

	now := time.Now().UTC()
	repo.records = []UsageRecord{
		{ID: "r1", TenantID: "t1", Metric: MetricAPICalls, Quantity: 100, Timestamp: now.Add(-48 * time.Hour)},
		{ID: "r2", TenantID: "t1", Metric: MetricAPICalls, Quantity: 50, Timestamp: now.Add(-1 * time.Hour)},
	}

	ctx := context.Background()
	from := now.Add(-2 * time.Hour)
	to := now
	summary, err := svc.GetUsageHistory(ctx, "t1", MetricAPICalls, from, to)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Only the record within the time range should be counted
	if summary.Quantity != 50 {
		t.Errorf("expected quantity 50 (only in-range record), got %f", summary.Quantity)
	}
}

func TestRecordUsageNegativeQuantityRejected(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	defer svc.Stop()

	svc.RegisterMeter(Meter{Name: MetricAPICalls, Unit: "calls", AggregationType: AggregationSum})

	ctx := context.Background()
	err := svc.RecordUsage(ctx, "t1", MetricAPICalls, -5)
	if err == nil {
		t.Fatal("expected error for negative quantity, got nil")
	}
}

func TestBatchAccumulation(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	svc.batchMax = 3
	defer svc.Stop()

	svc.RegisterMeter(Meter{Name: MetricAPICalls, Unit: "calls", AggregationType: AggregationSum})

	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := svc.RecordUsage(ctx, "t1", MetricAPICalls, float64(i+1)); err != nil {
			t.Fatalf("unexpected error on record %d: %v", i, err)
		}
	}

	// After hitting batchMax, flushBatch should have been called, persisting records to repo
	if len(repo.records) < 3 {
		t.Errorf("expected at least 3 records flushed to repo, got %d", len(repo.records))
	}
}

func TestGetUsageHistoryInvalidRange(t *testing.T) {
	repo := newMockUsageRepo()
	svc := newTestUsageService(repo)
	defer svc.Stop()

	ctx := context.Background()
	now := time.Now().UTC()
	_, err := svc.GetUsageHistory(ctx, "t1", MetricAPICalls, now, now.Add(-1*time.Hour))
	if err == nil {
		t.Fatal("expected error for invalid time range (to before from), got nil")
	}
}
