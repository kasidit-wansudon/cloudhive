# ADR-003: Billing System Integration

**Status:** Accepted
**Date:** 2024-01-22
**Decision Makers:** Kasidit Wansudon, CloudHive Engineering Team

## Context

CloudHive needs a billing system that supports multiple pricing models to accommodate different customer segments. The system must handle recurring subscriptions, per-seat pricing for team-based plans, and metered usage billing for API-heavy customers. It must also manage invoices, payment methods, and plan changes (upgrades, downgrades, cancellations) reliably.

The key requirements are:

- **Multiple pricing models**: Flat-rate subscriptions, per-seat billing, and usage-based metering.
- **Reliable state synchronization**: The billing state in CloudHive must always reflect the source of truth at the payment processor.
- **PCI compliance**: CloudHive must never handle raw credit card numbers or sensitive payment data.
- **Proration**: Plan changes mid-cycle must be prorated automatically.
- **Invoice management**: Tenants must be able to view and download invoices.

### Options Considered

1. **Build in-house** -- Full control but massive engineering effort for payment processing, PCI compliance, tax calculation, and fraud detection.
2. **Stripe as payment processor** -- Industry-standard API with built-in support for subscriptions, metered billing, invoicing, and webhook-driven event notification.
3. **Hybrid (Stripe + in-house ledger)** -- Use Stripe for payment processing but maintain a parallel ledger for custom billing logic.

## Decision

We adopt **Stripe as the primary payment processor** with **webhook-driven state synchronization**. CloudHive maintains a local billing state derived from Stripe events but treats Stripe as the authoritative source of truth for payment and subscription status.

### Subscription Management

- Plans are defined in Stripe as Products with Prices. CloudHive's `GET /billing/plans` endpoint reads from a cached local copy that is refreshed periodically and on relevant webhook events.
- Subscription creation (`POST /billing/subscribe`) creates a Stripe Subscription via the API and stores the initial state locally.
- Plan changes, cancellations, and resumptions are initiated through CloudHive's API, which calls the corresponding Stripe API, and the final state is confirmed through webhooks.

### Per-Seat Billing

- Per-seat plans use Stripe's `quantity` parameter on the subscription item.
- Adding or removing seats updates the quantity through the Stripe API. Proration is handled automatically by Stripe.

### Usage-Based Billing

- Usage metrics are recorded locally in the `usage_records` table via the metering service.
- At the end of each billing period, the worker aggregates usage and reports it to Stripe using Usage Records on a metered subscription item.
- Stripe generates the invoice with the calculated usage charges.

### Webhook Processing

- Stripe sends webhook events to `POST /billing/webhooks/stripe`.
- The webhook handler verifies the `Stripe-Signature` header using the webhook signing secret.
- Events are processed idempotently: each event ID is stored in Redis with a 48-hour TTL to prevent duplicate processing.
- Key events handled: `invoice.paid`, `invoice.payment_failed`, `customer.subscription.updated`, `customer.subscription.deleted`, `payment_method.attached`.

### Payment Methods

- Payment method collection uses Stripe Elements on the frontend (client-side tokenization). CloudHive never receives raw card data.
- The `POST /billing/payment-method` endpoint records the attachment request; the actual attachment is confirmed via the `payment_method.attached` webhook.

## Consequences

### Positive

- **PCI compliance**: Stripe handles all sensitive payment data. CloudHive only stores Stripe customer and subscription IDs.
- **Reliable billing**: Webhook-driven synchronization ensures CloudHive's billing state converges with Stripe's, even if API calls fail or timeout.
- **Proration and invoicing**: Stripe handles proration calculations, invoice generation, and payment collection automatically.
- **Multiple pricing models**: Stripe natively supports flat-rate, per-seat, and metered billing, reducing custom implementation.
- **Global payments**: Stripe supports 135+ currencies and local payment methods.

### Negative

- **Stripe lock-in**: Deep integration with Stripe's API, data model, and webhook events makes switching payment processors a significant effort.
- **Webhook reliability**: The system must handle out-of-order events, duplicates, and temporary webhook delivery failures. Idempotency keys and event ordering logic add complexity.
- **Latency on billing operations**: Subscription changes require round-trips to Stripe's API before confirmation, adding latency compared to local-only operations.
- **Stripe fees**: Transaction fees (2.9% + 30 cents per transaction for US cards) apply to all charges. High-volume or low-margin tenants may find this costly.

## References

- [Stripe Subscriptions Documentation](https://stripe.com/docs/billing/subscriptions/overview)
- [Stripe Webhooks Best Practices](https://stripe.com/docs/webhooks/best-practices)
- [Stripe Usage-Based Billing](https://stripe.com/docs/billing/subscriptions/usage-based)
