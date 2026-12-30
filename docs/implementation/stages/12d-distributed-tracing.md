# 12D · Distributed tracing

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12c-service-instrumentation.md) · [Next](12e-grafana-dashboards.md)

**Goal** — Follow one request across machines, database commits, queue transfers and provider retries. Explain repeated requests and recovery actions even when their work runs under a different trace.

## Trace boundaries

The API Gateway, Auth and Order services are future integrations. Use a trusted gateway simulator with [per-service routing](12b-server-collector.md#routing-and-scaling). Trace each HTTP submission separately, including same-key retries. When the gateway gains its own outbox, carry the original context across that handoff too. A request can enter on replica A, publish on B and reach a worker on C.

| Boundary | Work and evidence |
| --- | --- |
| Ingress and Envoy | Set a trusted W3C `traceparent` at ingress. Validate internal parents and start a fresh root for untrusted, malformed or duplicated context. Keep the validated `X-Request-ID` for support. Trace rejected requests at the rejecting proxy. |
| Go HTTP handler | After peer verification, create one server span with the route template. Record authorization, validation, acceptance and database operations. Attach the committed notification ID only to restricted logs and spans. |
| PostgreSQL outbox | Save the current producer context beside each newly committed event. Close the HTTP span when the response completes, independently of delivery time. |
| Publisher | Restore each event's saved context. Create a send span per submission and inject it into AMQP headers. Record confirm, return, timeout and persistence separately. |
| Consumer | Extract valid headers, create a processing span per delivery, record redelivery and trace durable completion followed by ACK. Preserve the existing outcome rules. |
| Provider | Create a separate call span for each push or SMTP attempt. Record channel, duration, safe outcome and attempt number. End visibility at the provider boundary unless the provider offers verified tracing. |
| Retry and recovery | Carry context into a newly scheduled event. Link independent recovery scans, dead letters and operator actions back to the original event when context exists. |

## Sampling and trace links

- Continue the trusted parent for synchronous calls and prompt single-event publication and consumption. End HTTP spans at response completion. Use the worker's own cancellation and deadline for background work.
- Start a new trace linked to the saved context for delayed processing, scheduled retries, recovery, DLQ handling and operator replay. Link batch operations to each contributing context within a bounded batch. Never choose one unrelated message as parent for the whole batch.
- Record 100% in enabled local and controlled full-trace runs. In production use a configurable ratio at trusted roots and honor trusted parent decisions downstream. Test unsampled parents and proxy rejections. Always record aggregate outcomes independently of trace sampling.
- Head sampling decides at entry and can miss later failures. If the cost is justified, test tail sampling for errors, slow operations and a fraction of successes. Route all spans of each trace to the same sampling gateway by trace ID. Bound memory and decision time. Test late spans and gateway changes. Tail sampling cannot recover spans dropped upstream.
- For a 202 followed by a failure, search restricted logs by notification ID across all attempts, then open available traces. Check persisted delivery and attempt records when traces expire or are missing.

## Implementation sequence

1. Version the shared sidecar separately. Preserve JWT, mTLS, request IDs, allowed routes and sanitized identity headers. Sanitize external trace headers before they influence sampling. Drop baggage and unapproved `tracestate`. Verify proxy spans and bounded statistics for JWT failures, upstream errors, timeouts and latency with the pinned Envoy image. Keep admin access private.
2. Add a reversible migration pair after [migration 8](../../../migrations/000008_recovery.up.sql). Propose a nullable bounded `traceparent` field on `notification.outbox_events`. Store only validated canonical context. Leave existing rows readable. Do not persist caller headers, baggage or secrets.
3. Cover all five event writers in their existing transactions. Initial acceptance uses [accept.go](../../../internal/postgres/accept.go), retry uses [deliveries.go](../../../internal/postgres/deliveries.go), pacing uses [limits.go](../../../internal/postgres/limits.go), and recovery uses [recovery.go](../../../internal/postgres/recovery.go). [Operator replay](../../../internal/postgres/operator.go) calls the SQL function defined in migration 8. Extend that function through a new migration, preserving grants, old callers and action deduplication. Carry context separately in [claim results](../../../internal/postgres/outbox.go). Leave the receipt fingerprint and payload unchanged.
4. In [RabbitMQ publishing](../../../internal/rabbitmq/jobs.go), keep the v1 envelope, event ID as AMQP message ID, mandatory routing and confirm checks. Pass context separately from the body. The [worker decoder](../../../internal/notification/application/deliver.go) rejects unknown JSON fields. Extend [consumer handling](../../../internal/worker/consumer.go) for main and dead-letter headers.
5. On absent or invalid telemetry context, start a new trace and correlate through verified business identifiers. Process valid legacy jobs normally. Never quarantine or retry a valid notification solely because tracing metadata is missing.
6. Roll out the additive schema first, then compatible readers, then writers and proxy changes. Check readiness against the required schema before activating writes. For rollback, stop new writers and restore compatible binaries before considering a downgrade. Keep pending events and attempt histories intact.

## Correlation and privacy

A trace ID identifies a request journey. A span ID identifies one operation. A notification ID persists across matching HTTP replays. Preserve event ID on republish, assign a new event ID for a scheduled retry and keep delivery ID stable. Record attempt number only when a provider attempt starts.

Use restricted structured logs with `trace_id`, `span_id`, `request_id`, `notification_id`, `event_id`, `delivery_id`, `attempt` and the relevant service and host fields as available. Use trace links or these stable identifiers across independent requests. Keep them out of metric labels and Loki stream labels. Exclude tokens, raw keys, recipient identities, content, email addresses, SQL values and full provider responses. Never forward internal trace headers to an external provider by default.

## Acceptance checks

- [ ] Submit a two-channel request, lose the response and replay on a second replica. Link both requests to one receipt without another initial event. A changed payload still returns 409.
- [ ] Force one SMTP retry after push succeeds. Find both email attempts, the new event and final ACK across replicas. Verify no second push.
- [ ] Exercise each event writer, including throttled deferral without an attempt, recovery and repeated operator approval. Check links, lost confirms, redelivery, dead letters, expired leases and batched claims. Distinguish each submission from an additional provider call.
- [ ] Cover legacy events, malformed headers, independent concurrent requests and mixed-version upgrade and rollback. Verify private context never crosses tenants or enters the public response.
- [ ] Inspect proxy and application telemetry with synthetic canary values. Confirm health, authentication failures and normal HTTP requests follow the declared sampling policy.

**Decisions for review** — Agree on the trusted ingress boundary, allowed context fields, correlation retention and rollout order with future service owners.

**Performance checkpoint** — Revisit [07B publisher throughput](13-release.md#todo-before-release--stage-07b-publisher-throughput) with the new measurements before scaling load. Compare independent roles only when contention warrants a split.

**Next phase** [12E · Grafana dashboards](12e-grafana-dashboards.md)
