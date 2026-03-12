// Package queue provides a NATS-based asynchronous job queue with structured
// jobs, priority support, retry with exponential backoff, and dead-letter
// handling for CloudHive.
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

// Priority levels for jobs. Lower values indicate higher priority.
const (
	PriorityCritical = 0
	PriorityHigh     = 1
	PriorityNormal   = 2
	PriorityLow      = 3
)

// Job represents a unit of work published to the queue.
type Job struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	Priority   int             `json:"priority"`
	MaxRetries int             `json:"max_retries"`
	Attempts   int             `json:"attempts"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
	Error      string          `json:"error,omitempty"`
	TraceID    string          `json:"trace_id,omitempty"`
	TenantID   string          `json:"tenant_id,omitempty"`
}

// NewJob creates a Job with a generated UUID, zero attempts, and the current
// timestamp. MaxRetries defaults to 3 if set to 0.
func NewJob(jobType string, payload interface{}, priority int) (*Job, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("queue: marshal payload: %w", err)
	}

	maxRetries := 3
	if priority == PriorityCritical {
		maxRetries = 5
	}

	return &Job{
		ID:         uuid.New().String(),
		Type:       jobType,
		Payload:    data,
		Priority:   priority,
		MaxRetries: maxRetries,
		Attempts:   0,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}, nil
}

// Config holds NATS connection parameters.
type Config struct {
	URL            string        `json:"url" yaml:"url"`
	Name           string        `json:"name" yaml:"name"`
	MaxReconnects  int           `json:"max_reconnects" yaml:"max_reconnects"`
	ReconnectWait  time.Duration `json:"reconnect_wait" yaml:"reconnect_wait"`
	ConnectTimeout time.Duration `json:"connect_timeout" yaml:"connect_timeout"`
	DrainTimeout   time.Duration `json:"drain_timeout" yaml:"drain_timeout"`
}

func (c *Config) applyDefaults() {
	if c.URL == "" {
		c.URL = nats.DefaultURL
	}
	if c.Name == "" {
		c.Name = "cloudhive-worker"
	}
	if c.MaxReconnects == 0 {
		c.MaxReconnects = 60
	}
	if c.ReconnectWait == 0 {
		c.ReconnectWait = 2 * time.Second
	}
	if c.ConnectTimeout == 0 {
		c.ConnectTimeout = 10 * time.Second
	}
	if c.DrainTimeout == 0 {
		c.DrainTimeout = 30 * time.Second
	}
}

// Handler is the callback invoked for each received job. Returning an error
// signals that the job should be retried (if attempts remain).
type Handler func(ctx context.Context, job *Job) error

// Queue wraps a NATS connection and manages subscriptions.
type Queue struct {
	conn          *nats.Conn
	cfg           Config
	subscriptions []*nats.Subscription
	mu            sync.Mutex
	closed        bool
	onError       func(subject string, job *Job, err error)
	onDeadLetter  func(subject string, job *Job)
}

// NewQueue connects to NATS and returns a ready Queue. The optional callbacks
// are invoked on processing errors and dead-letter events.
func NewQueue(cfg Config, opts ...Option) (*Queue, error) {
	cfg.applyDefaults()

	nc, err := nats.Connect(
		cfg.URL,
		nats.Name(cfg.Name),
		nats.MaxReconnects(cfg.MaxReconnects),
		nats.ReconnectWait(cfg.ReconnectWait),
		nats.Timeout(cfg.ConnectTimeout),
		nats.DrainTimeout(cfg.DrainTimeout),
		nats.ReconnectBufSize(8*1024*1024), // 8 MB buffer during reconnect
	)
	if err != nil {
		return nil, fmt.Errorf("queue: connect: %w", err)
	}

	q := &Queue{conn: nc, cfg: cfg}
	for _, opt := range opts {
		opt(q)
	}

	return q, nil
}

// Option configures optional Queue behaviour.
type Option func(*Queue)

// WithErrorHandler registers a callback that fires when a job handler returns
// an error (before retry logic).
func WithErrorHandler(fn func(subject string, job *Job, err error)) Option {
	return func(q *Queue) { q.onError = fn }
}

// WithDeadLetterHandler registers a callback that fires when a job exhausts
// all retries and is moved to the dead-letter subject.
func WithDeadLetterHandler(fn func(subject string, job *Job)) Option {
	return func(q *Queue) { q.onDeadLetter = fn }
}

// Publish serialises the job and publishes it to the given NATS subject.
func (q *Queue) Publish(subject string, job *Job) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return fmt.Errorf("queue: publish on closed queue")
	}
	q.mu.Unlock()

	data, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("queue: marshal job: %w", err)
	}

	if err := q.conn.Publish(subject, data); err != nil {
		return fmt.Errorf("queue: publish to %q: %w", subject, err)
	}

	return nil
}

// PublishDelayed publishes a job that should not be processed until after
// delay. It spawns a goroutine that sleeps and then publishes.
func (q *Queue) PublishDelayed(subject string, job *Job, delay time.Duration) {
	go func() {
		time.Sleep(delay)
		_ = q.Publish(subject, job)
	}()
}

// Subscribe registers a handler for the given subject. Messages are decoded
// as Job structs and passed to the handler. Failed jobs are retried with
// exponential backoff up to MaxRetries; after that, they are published to
// a dead-letter subject ("<subject>.deadletter").
func (q *Queue) Subscribe(subject string, handler Handler) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return fmt.Errorf("queue: subscribe on closed queue")
	}
	q.mu.Unlock()

	sub, err := q.conn.Subscribe(subject, func(msg *nats.Msg) {
		var job Job
		if err := json.Unmarshal(msg.Data, &job); err != nil {
			if q.onError != nil {
				q.onError(subject, nil, fmt.Errorf("unmarshal: %w", err))
			}
			return
		}

		q.processJob(subject, &job, handler)
	})
	if err != nil {
		return fmt.Errorf("queue: subscribe %q: %w", subject, err)
	}

	q.mu.Lock()
	q.subscriptions = append(q.subscriptions, sub)
	q.mu.Unlock()

	return nil
}

// SubscribeQueue is like Subscribe but uses a NATS queue group so that only
// one subscriber in the group processes each message (load balancing).
func (q *Queue) SubscribeQueue(subject, group string, handler Handler) error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return fmt.Errorf("queue: subscribe on closed queue")
	}
	q.mu.Unlock()

	sub, err := q.conn.QueueSubscribe(subject, group, func(msg *nats.Msg) {
		var job Job
		if err := json.Unmarshal(msg.Data, &job); err != nil {
			if q.onError != nil {
				q.onError(subject, nil, fmt.Errorf("unmarshal: %w", err))
			}
			return
		}

		q.processJob(subject, &job, handler)
	})
	if err != nil {
		return fmt.Errorf("queue: queue subscribe %q/%q: %w", subject, group, err)
	}

	q.mu.Lock()
	q.subscriptions = append(q.subscriptions, sub)
	q.mu.Unlock()

	return nil
}

// processJob executes the handler and applies retry logic with exponential
// backoff if the handler returns an error.
func (q *Queue) processJob(subject string, job *Job, handler Handler) {
	job.Attempts++
	job.UpdatedAt = time.Now().UTC()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	err := handler(ctx, job)
	if err == nil {
		return // success
	}

	job.Error = err.Error()

	if q.onError != nil {
		q.onError(subject, job, err)
	}

	if job.Attempts >= job.MaxRetries {
		// Dead-letter the job.
		dlSubject := subject + ".deadletter"
		_ = q.Publish(dlSubject, job)
		if q.onDeadLetter != nil {
			q.onDeadLetter(subject, job)
		}
		return
	}

	// Retry with exponential backoff: base 500ms * 2^attempt, capped at 60s.
	backoff := computeBackoff(job.Attempts)
	q.PublishDelayed(subject, job, backoff)
}

// computeBackoff calculates exponential backoff with a cap.
func computeBackoff(attempt int) time.Duration {
	base := 500 * time.Millisecond
	multiplier := math.Pow(2, float64(attempt-1))
	backoff := time.Duration(float64(base) * multiplier)

	const maxBackoff = 60 * time.Second
	if backoff > maxBackoff {
		backoff = maxBackoff
	}

	return backoff
}

// Close drains the connection (allowing in-flight messages to complete)
// and then closes it.
func (q *Queue) Close() error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	q.closed = true
	q.mu.Unlock()

	// Unsubscribe all subscriptions first.
	for _, sub := range q.subscriptions {
		if err := sub.Drain(); err != nil {
			// Best effort; continue draining others.
			continue
		}
	}

	// Drain flushes pending messages then closes.
	if err := q.conn.Drain(); err != nil {
		q.conn.Close()
		return fmt.Errorf("queue: drain: %w", err)
	}

	return nil
}

// IsConnected returns true when the NATS connection is active.
func (q *Queue) IsConnected() bool {
	return q.conn.IsConnected()
}

// HealthCheck verifies the NATS connection status.
func (q *Queue) HealthCheck() error {
	if !q.conn.IsConnected() {
		return fmt.Errorf("queue: NATS not connected (status: %v)", q.conn.Status())
	}
	return nil
}

// Stats returns current NATS connection statistics.
type Stats struct {
	InMsgs     uint64 `json:"in_msgs"`
	OutMsgs    uint64 `json:"out_msgs"`
	InBytes    uint64 `json:"in_bytes"`
	OutBytes   uint64 `json:"out_bytes"`
	Reconnects uint64 `json:"reconnects"`
}

// GetStats returns messaging statistics for monitoring.
func (q *Queue) GetStats() Stats {
	s := q.conn.Stats()
	return Stats{
		InMsgs:     s.InMsgs,
		OutMsgs:    s.OutMsgs,
		InBytes:    s.InBytes,
		OutBytes:   s.OutBytes,
		Reconnects: s.Reconnects,
	}
}
