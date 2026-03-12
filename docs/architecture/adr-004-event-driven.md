# ADR-004: Event-Driven Architecture

**Status:** Accepted
**Date:** 2024-01-25
**Decision Makers:** Kasidit Wansudon, CloudHive Engineering Team

## Context

CloudHive performs several operations that should not block HTTP request handling: email delivery, outbound webhook dispatch, usage aggregation, and audit log persistence. These tasks vary in latency and reliability requirements. We need an asynchronous processing layer that decouples the API server from background work and supports reliable message delivery with retry semantics.

The key requirements are:

- **Decoupled processing**: The API server must return responses quickly without waiting for email delivery, webhook dispatch, or analytics aggregation.
- **Reliable delivery**: Messages must not be lost. Failed tasks must be retried with backoff.
- **Scalable workers**: The worker pool must scale independently of the API server.
- **Operational simplicity**: The messaging system should be lightweight and easy to operate alongside the existing infrastructure.

### Options Considered

1. **Redis Streams** -- Lightweight and already in the stack, but limited consumer group semantics and no built-in persistent replay.
2. **RabbitMQ** -- Mature message broker with rich routing, but adds operational overhead for a system that primarily needs simple pub/sub and work queues.
3. **NATS with JetStream** -- Lightweight, high-performance messaging with JetStream providing persistence, at-least-once delivery, and consumer acknowledgment.
4. **Apache Kafka** -- Excellent for high-throughput event streaming but operationally heavy for the scale CloudHive targets initially.

## Decision

We adopt **NATS with JetStream** as the asynchronous messaging layer for background job processing and inter-service communication.

### Message Flow

- The API server publishes messages to NATS subjects when events occur (e.g., `user.registered`, `invoice.paid`, `webhook.dispatch`).
- The background worker subscribes to these subjects through JetStream durable consumers, ensuring messages are not lost if the worker is temporarily unavailable.
- Each message is acknowledged after successful processing. Failed messages are redelivered with exponential backoff (configurable max retries).

### Subject Naming Convention

Subjects follow the pattern `cloudhive.<domain>.<event>`:

- `cloudhive.auth.password_reset` -- Trigger password reset email
- `cloudhive.notification.email` -- Generic email delivery
- `cloudhive.notification.webhook` -- Outbound webhook dispatch
- `cloudhive.billing.usage_sync` -- Usage aggregation and Stripe reporting
- `cloudhive.audit.log` -- Async audit log persistence

### Worker Architecture

- The worker binary (`cmd/worker`) runs as a separate process (or container) from the API server.
- It registers handlers for each subject and processes messages concurrently with a configurable concurrency limit.
- Health checks verify NATS connectivity and consumer lag.

## Consequences

### Positive

- **Decoupled services**: The API server is not blocked by slow external calls (SMTP servers, third-party webhook endpoints, Stripe API). Response latency is predictable.
- **Reliable delivery**: JetStream provides at-least-once delivery with acknowledgment. Messages survive NATS restarts through persistence to disk.
- **Independent scaling**: Workers can be scaled horizontally without changing the API server deployment. Consumer groups distribute work across worker instances.
- **Lightweight operations**: NATS is a single binary with minimal configuration. It runs well as a sidecar or standalone container with low memory and CPU overhead.

### Negative

- **At-least-once semantics**: Handlers must be idempotent because messages may be delivered more than once during retries or rebalancing.
- **Operational overhead**: NATS is an additional service to monitor, back up (JetStream data directory), and upgrade. Persistent storage requires volume management in Kubernetes.
- **Limited ecosystem**: NATS has a smaller ecosystem of monitoring and management tools compared to Kafka or RabbitMQ.
- **Message ordering**: NATS JetStream provides ordering within a single subject but not across subjects. Cross-domain event ordering requires application-level coordination.

## References

- [NATS Documentation](https://docs.nats.io/)
- [NATS JetStream](https://docs.nats.io/nats-concepts/jetstream)
- [CloudHive Worker Implementation](../../cmd/worker/main.go)
