# 12C · Notification service instrumentation

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12b-server-collector.md) · [Next](12d-distributed-tracing.md)

**Goal** — Measure the cost and outcome of each service operation. The first Go service establishes conventions that later services can reuse without importing notification business logic.

## Startup and ownership

The [HTTP middleware](../../../internal/transport/http/middleware.go) already validates or generates a request ID, logs status and duration and recovers panics. The [bootstrap package](../../../internal/bootstrap/application.go) owns the pool and background jobs. Extend these paths once and preserve the [architecture rules](../../architecture.md).

| Proposed change | Responsibility |
| --- | --- |
| `internal/config/observability.go`, `.env.example`, `compose.yaml` | Parse, validate and pass the settings to the application container. Document private agent DNS, TLS files and opt-in development mode. |
| `internal/observability/setup.go`, `shutdown.go` | Construct the Go OpenTelemetry SDK, resource identity, OTLP metric and trace exporters, batch limits and one bounded flush function. |
| `internal/observability/metrics.go`, `tracing.go`, `logging.go` | Define instruments, allowed attributes, span helpers and a redacted JSON `slog` handler. Supply no-op implementations for disabled telemetry. |
| `internal/bootstrap/application.go` | Initialize once before workers start. Inject narrow observers or adapter wrappers. Close exporters after the last application write. |
| `internal/transport/http/`, `internal/postgres/` | Integrate `otelhttp` and evaluate `otelpgx` with pgx v5. Disable raw statements, bind values, URL queries and unsanitized errors. Use explicit spans where defaults cannot meet the policy. |
| `internal/worker/`, `internal/rabbitmq/`, `internal/delivery/` | Measure claims, publish confirms, provider calls, persistence and ACKs separately. Use the [12D context contract](12d-distributed-tracing.md). |

Keep SDK packages out of the domain. Record application decisions at their source through small interfaces. Avoid duplicate server spans and double-counted requests when combining wrappers with existing middleware. Use one JSON stdout pipeline for logs and the agent from [12B](12b-server-collector.md) for forwarding.

## Proposed configuration

- Use `OTEL_SERVICE_NAME=notification-service` and deployment-controlled `OTEL_RESOURCE_ATTRIBUTES` for the [shared identity fields](12b-server-collector.md#identity-contract).
- Configure `OTEL_EXPORTER_OTLP_ENDPOINT` for the local agent and `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`. Use trusted certificates in production and restrict any plaintext development exception to the isolated local network.
- Use an always-on sampler for the agreed 100% trace policy. Disable downstream sampling. Reject invalid explicit settings at startup. Bound export time and queues so an unreachable collector cannot block acceptance or trigger delivery retries.
- When telemetry is disabled for local runs, preserve request IDs, structured logs and public API behavior. Document the proposed toggle and defaults alongside the other runtime settings before enabling export.

## Measurement contract

These are proposed Prometheus output names. Verify the actual names and units after OTLP translation before writing dashboard queries. Use seconds for durations, bytes for space and counters for events.

| Signal | Proposed series | Boundary and dimensions |
| --- | --- | --- |
| HTTP | `notification_http_requests_total`, `notification_http_duration_seconds` | One result per request by route template, bounded method and response class. Group unknown routes and methods. Count Envoy rejections separately. |
| Acceptance | `notification_acceptance_total`, `notification_acceptance_duration_seconds` | New commit, matching replay, conflict, rejection or failure through receipt decision. Count new notifications only on commit. |
| PostgreSQL | `notification_db_pool_connections`, `notification_db_acquire_seconds`, `notification_db_operations_total` | Pool state, acquisition delay, logical operation, timeout, rollback, deadlock and slow operation. |
| Outbox | `notification_outbox_pending`, `notification_outbox_oldest_due_seconds`, `notification_publications_total` | Separate unresolved, held and expired leases. Distinguish confirmed, returned, timed out and failed publications. |
| Consumers | `notification_jobs_total`, `notification_acks_total`, `notification_worker_progress_timestamp_seconds` | Received, redelivered, resolved and ACK outcomes. Keep publisher, consumer and recovery progress separate. |
| Delivery | `notification_provider_attempts_total`, `notification_provider_duration_seconds`, `notification_delivery_duration_seconds` | Channel, bounded outcome and throttle category. Separate one call from receipt-to-terminal latency including retries. |
| Recovery | `notification_recoveries_total`, `notification_quarantine_pending`, `notification_operator_replays_total` | Scheduled, exhausted, expired, quarantined and approved actions. Use durable audit records for short-lived replay commands. |

Measure oldest due age from the earliest eligible pending time or expired lease. Exclude future scheduled retries and return zero only after a successful empty sample. Report failed reads as stale or missing. Use one owner for shared gauges or aggregate identical replica observations with a maximum. Sum rates from independent process counters. Keep DB sampling bounded and off request paths.

## Acceptance checks

- [ ] In-memory exporters and a fake clock prove one HTTP result, correct units and distinct new, replay and conflict counts. Include panic, deadline and rejected requests.
- [ ] Two replicas produce distinct series without multiplying shared backlog or replay counts. Redelivery alone never increments provider attempts.
- [ ] Unique IDs, raw paths, recipient data, credentials, query text and provider error bodies are absent from labels. Canary secrets are absent from logs, spans and error responses.
- [ ] No collector, a slow exporter and a full export queue leave commits, retry decisions and ACK rules unchanged. Record overhead in [12G](12g-operations-verification.md).

**Decisions for review** — Approve histogram buckets, metric dimensions, export intervals, SDK resource limits and dependency versions after the prototype.

**Next phase** [12D · Distributed tracing](12d-distributed-tracing.md)
