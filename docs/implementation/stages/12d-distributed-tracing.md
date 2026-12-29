# 12D · Distributed tracing

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12c-service-instrumentation.md) · [Next](12e-grafana-dashboards.md)

**Goal** — Follow one request across machines, database commits, queue transfers and provider retries. Explain repeated requests and recovery actions even when their work runs under a different trace.

## Trace boundaries

The gateway, Auth and Order services are future integrations. Start with a trusted gateway simulator and the existing [Envoy sidecar](04a-envoy-sidecar.md). A request can enter on replica A, publish on B and reach a worker on C. The load balancer chooses an HTTP replica. It does not assign background jobs.

| Boundary | Work and evidence |
| --- | --- |
| Ingress and Envoy | Set a trusted W3C `traceparent` at ingress. Validate internal parents and start a fresh root for untrusted, malformed or duplicated context. Keep the validated `X-Request-ID` for support. Trace rejected requests at the rejecting proxy. |
| Go HTTP handler | Extract context after establishing the trusted peer. Create one server span with the route template. Attach the committed notification ID to restricted logs and spans. |
| PostgreSQL outbox | Save the current producer context beside each newly committed event. Close the HTTP span when the response completes, independently of delivery time. |
| Publisher | Restore the saved parent for each claim, start a new publish span for each submission and inject its context into AMQP headers. Record confirm, return, timeout and persistence separately. |
| Consumer | Extract valid headers, create a processing span per delivery, record redelivery and trace durable completion followed by ACK. Preserve the existing outcome rules. |
| Provider | Create a separate call span for each push or SMTP attempt. Record channel, duration, safe outcome and attempt number. End visibility at the provider boundary unless the provider offers verified tracing. |
| Retry and recovery | Carry context into a newly scheduled event. Link independent recovery scans, dead letters and operator actions back to the original event when context exists. |

Record **100% of requests** at instrumented boundaries. Configure the gateway, Envoy, SDK and collectors consistently, including upstream unsampled flags. Test the policy with valid trusted and untrusted inputs. Exporter outages, finite queues and retention can still cause gaps. Reconcile expected and received traces in [12G](12g-operations-verification.md).

## Implementation sequence

1. Version the shared sidecar changes separately. Preserve JWT, mTLS, allowed routes and sanitized identity headers. Disable arbitrary baggage. Drop unapproved `tracestate` and prevent external clients from choosing internal trace identities or sampling behavior. Keep trace IDs out of authorization and idempotency logic.
2. Add a reversible migration pair after [migration 8](../../../migrations/000008_recovery.up.sql). Propose a nullable bounded `traceparent` field on `notification.outbox_events`. Store only validated canonical context. Leave existing rows readable. Do not persist caller headers, baggage or secrets.
3. Update `internal/postgres/accept.go`, `deliveries.go`, `recovery.go` and `operator.go` for all event creation paths. Preserve the transaction that owns the event. Extend `outbox.go` claim results with internal metadata excluded from the serialized body. Keep receipt fingerprints and the notification payload unchanged.
4. In [RabbitMQ publishing](../../../internal/rabbitmq/jobs.go), keep the v1 envelope, event ID as AMQP message ID, mandatory routing and confirm checks. Pass context separately from the body. The [worker decoder](../../../internal/notification/application/deliver.go) rejects unknown JSON fields. Extend [consumer handling](../../../internal/worker/consumer.go) for main and dead-letter headers.
5. On absent or invalid telemetry context, start a new trace and correlate through verified business identifiers. Process valid legacy jobs normally. Never quarantine or retry a valid notification solely because tracing metadata is missing.
6. Roll out the additive schema first, then compatible readers, then writers and proxy changes. Check readiness against the required schema before activating writes. For rollback, stop new writers and restore compatible binaries before considering a downgrade. Keep pending events and attempt histories intact.

## Correlation and privacy

A trace ID identifies a request journey. A span ID identifies one operation. A notification ID persists across matching HTTP replays. Preserve event ID on republish, assign a new event ID for a scheduled retry and keep delivery ID stable. Record attempt number only when a provider attempt starts.

Use restricted structured logs with `trace_id`, `span_id`, `request_id`, `notification_id`, `event_id`, `delivery_id`, `attempt` and the relevant service and host fields as available. Use trace links or these stable identifiers across independent requests. Keep them out of metric labels and Loki stream labels. Exclude tokens, raw keys, recipient identities, content, email addresses, SQL values and full provider responses. Never forward internal trace headers to an external provider by default.

## Acceptance checks

- [ ] Submit a two-channel request, lose the response and replay on a second replica. Link both requests to one receipt without another initial event. A changed payload still returns 409.
- [ ] Force one SMTP retry after push succeeds. Find both email attempts, the new event and final ACK across replicas. Verify no second push.
- [ ] Test a lost confirm, redelivery, dead letter, expired lease and approved replay. Distinguish each submission from an additional provider attempt.
- [ ] Cover legacy events, malformed headers, independent concurrent requests and mixed-version upgrade and rollback. Verify private context never crosses tenants or enters the public response.
- [ ] Inspect proxy and application telemetry with synthetic canary values. Confirm health, authentication failures and normal HTTP requests follow the declared sampling policy.

**Decisions for review** — Agree on the trusted ingress boundary, allowed context fields, correlation retention and rollout order with future service owners.

**Next phase** [12E · Grafana dashboards](12e-grafana-dashboards.md)
