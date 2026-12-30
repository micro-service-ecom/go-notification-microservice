# 12C · Notification service instrumentation

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12b-server-collector.md) · [Next](12d-distributed-tracing.md)

**Goal** — Measure the cost and outcome of each service operation. The first Go service establishes conventions that later services can reuse without importing notification business logic.

## Startup and ownership

The [HTTP middleware](../../../internal/transport/http/middleware.go) already validates or generates a request ID, logs status and duration and recovers panics. The [bootstrap package](../../../internal/bootstrap/application.go) owns the pool and background jobs. Extend these paths once and preserve the [architecture rules](../../architecture.md).

| Proposed change | Responsibility |
| --- | --- |
| `internal/config/observability.go`, `.env.example`, `compose.yaml` | Parse, validate and pass the settings to the application container. Document private agent DNS, TLS files and opt-in development mode. |
| `internal/observability/setup.go`, `shutdown.go` | Construct the Go OpenTelemetry SDK, resource identity, OTLP metric and trace exporters, batch limits and one bounded flush function. |
| `internal/observability/metrics.go`, `tracing.go`, `logging.go` | Configure standard providers, metric views, runtime instrumentation and a redacting, context-aware JSON `slog` handler. Use SDK no-op providers when disabled. |
| `internal/observability/resource.go`, `http.go`, `propagation.go`, `amqp.go` | Apply the identity contract, HTTP instrumentation and W3C carrier helpers without importing notification types. |
| `internal/bootstrap/application.go` | Initialize once before workers start. Inject narrow observers or adapter wrappers. Close exporters after the last application write. |
| `internal/transport/http/`, `internal/postgres/` | Integrate `otelhttp` and evaluate `otelpgx` with pgx v5. Disable raw statements, bind values, URL queries and unsanitized errors. Use explicit spans where defaults cannot meet the policy. |
| `internal/worker/`, `internal/rabbitmq/`, `internal/delivery/` | Measure claims, publish confirms, provider calls, persistence and ACKs separately. Use the [12D context contract](12d-distributed-tracing.md). |

Start inside this module. When a second Go service needs the same setup, extract the proven generic files into a versioned Go module. Go's `internal` boundary prevents direct reuse by siblings. Keep the official tracer and meter APIs. Add `otelgrpc` handlers when an RPC transport exists.

Keep SDK dependencies out of domain policy. Define notification instruments with the owning adapters and observe business decisions through narrow interfaces. Extend [Observe](../../../internal/transport/http/middleware.go) once to preserve request IDs, panic handling and one HTTP outcome per request.

## Logging and shutdown

- Emit one JSON stdout stream per process. Add `trace_id` and `span_id` from valid active contexts. Allow only trusted correlation fields and safe reason codes. Exclude credentials, headers, raw URLs, private keys, user identities, addresses, device tokens, message content, SQL parameters, panic values and provider bodies. Filter again at the agent and gateway.
- Bound container logging buffers and rotation. Test slow log sinks. Update [lifecycle assertions](../../../tests/integration/postgres/operations_test.go) to read structured fields while retaining stall, restart and generation checks.
- Register the existing [tracker snapshots](../../../internal/health/tracker.go) for observation. Keep callbacks free of network I/O. Preserve [Stage 12 shutdown](../../../internal/bootstrap/shutdown.go). After business work, flush with a fresh context limited to the remaining absolute deadline. Skip the flush if time runs out. Preserve the 37s work cutoff, 40s total and 45s Compose grace by default.

## Proposed configuration

- Use `OTEL_SERVICE_NAME=notification-service` and deployment-controlled `OTEL_RESOURCE_ATTRIBUTES` for the [shared identity fields](12b-server-collector.md#identity-contract).
- Configure `OTEL_EXPORTER_OTLP_ENDPOINT` for the local agent and `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`. Use trusted certificates in production and restrict any plaintext development exception to the isolated local network.
- Default export off for local runs with `OTEL_SDK_DISABLED=true`. When enabled, use 100% sampling for local and controlled integration runs. Configure production through `OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` under the [12D policy](12d-distributed-tracing.md#sampling-and-trace-links).
- Trial a nonblocking 2,048-span queue, batches of 512, a 15s periodic metric reader and 3s export timeouts. Limit span sizes, metric cardinality and retries. Measure actual memory, drops and costs before setting production values.
- Validate settings before deployment. Never wait for Collector connectivity at startup. On telemetry initialization failure, disable the affected export and log a sanitized warning. Preserve TLS verification, business configuration checks, probes, commits, retries and ACKs.

## Measurement contract

These are proposed Prometheus output names. Verify the actual names and units after OTLP translation before writing dashboard queries. Use seconds for durations, bytes for space and counters for events.

| Signal | Proposed series | Boundary and dimensions |
| --- | --- | --- |
| HTTP | `notification_http_requests_total`, `notification_http_duration_seconds`, `notification_http_active` | Prefer equivalent standard instruments. Record bounded methods, route templates, response class, overloads and timeouts. Separate proxy rejections. |
| Acceptance | `notification_acceptance_total`, `notification_acceptance_duration_seconds` | New commit, matching replay, conflict, rejection or failure through receipt decision. Count new notifications only on commit. |
| PostgreSQL | `notification_db_pool_connections`, `notification_db_acquire_seconds`, `notification_db_operation_seconds`, `notification_db_operations_total` | Reuse pool statistics. Measure acquisition and execution separately, including timeouts, rollback, transaction failures and deadlocks. |
| Go runtime | Standard runtime and process instruments | CPU, memory, goroutines, heap allocations and GC duration. Compare with container saturation. |
| Supervision | Component states, restarts, last progress, in-flight work and shutdown duration | Group by component type and state. Distinguish idle, disabled, draining, stalled and stuck. Verify exit timing externally when final telemetry is lost. |
| Outbox | `notification_outbox_pending`, `notification_outbox_oldest_due_seconds`, `notification_publications_total`, `notification_publish_confirm_seconds` | Separate pending, scheduled retries, held and expired leases. Measure confirm latency, returns, NACKs, timeouts and persistence failures. |
| Consumers | `notification_jobs_total`, `notification_acks_total`, `notification_worker_progress_timestamp_seconds` | Received, redelivered, resolved and ACK outcomes. Keep publisher, consumer and recovery progress separate. |
| Delivery | `notification_provider_attempts_total`, `notification_provider_duration_seconds`, `notification_delivery_duration_seconds` | Channel, bounded outcome and throttle category. Separate one call from receipt-to-terminal latency including retries. |
| Recovery | `notification_recoveries_total`, `notification_quarantine_pending`, `notification_operator_replays_total` | Scheduled, exhausted, expired, quarantined and approved actions. Use durable audit records for short-lived replay commands. |

Count a new receipt only after commit. Record actual provider calls separately from reserved attempts, deferrals and redeliveries. Measure processing duration and committed channel transitions, including retry, held, rejected and exhausted outcomes. Provider acceptance alone cannot establish device or mailbox receipt.

Measure oldest due age from the earliest eligible pending time or expired lease. Exclude future scheduled retries and return zero only after a successful empty sample. Report failed reads as stale or missing. Use one owner for shared gauges or aggregate identical replica observations with a maximum. Sum rates from independent process counters. Keep DB sampling bounded and off request paths.

Use bounded labels and a tested series budget. Keep user, request, trace, notification, delivery, message and event IDs, idempotency keys, raw paths and arbitrary errors out of metric dimensions. Retain the [process identity](12b-server-collector.md#identity-contract) required to distinguish replicas.

## Acceptance checks

- [ ] In-memory exporters and a fake clock prove one HTTP result, correct units and distinct new, replay and conflict counts. Include panic, deadline and rejected requests.
- [ ] Two replicas produce distinct series without multiplying shared backlog or replay counts. Redelivery alone never increments provider attempts.
- [ ] Only approved resource and metric dimensions survive export. Check canary secrets across logs, spans, exemplars, labels and error responses. Verify trace correlation and supervision assertions.
- [ ] No collector, a slow exporter and a full export queue leave commits, retry decisions and ACK rules unchanged. Record overhead in [12G](12g-operations-verification.md).

**Decisions for review** — Approve histogram buckets, metric dimensions, export intervals, SDK resource limits and dependency versions after the prototype.

**Next phase** [12D · Distributed tracing](12d-distributed-tracing.md)
