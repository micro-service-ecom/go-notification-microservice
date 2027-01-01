# 12C · Notification service instrumentation

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12b-server-collector.md) · [Next](12d-distributed-tracing.md)

**Goal** — Measure the cost and outcome of each service operation. The notification service is the first implementation of a language-independent observability standard.

## Shared observability standard

Each service chooses OpenTelemetry instrumentation for its own language and framework. Shared libraries are optional. Services can meet this contract without importing Go code or depending on the notification service.

| Signal | Contract for all services |
| --- | --- |
| Identity | Follow the [12B identity contract](12b-server-collector.md#identity-contract). Use a stable service name and a fresh instance UUID per process. |
| Metrics and traces | Export over OTLP/gRPC to the host agent using mutual TLS in production. Use standard HTTP and database conventions where applicable. Measure durations in seconds and sizes in bytes. Keep metric labels bounded. |
| Trace context | Follow the [12D trust and propagation rules](12d-distributed-tracing.md#trace-boundaries) for W3C Trace Context across HTTP and messaging boundaries. |
| Logs | Write JSON to stdout with an approved `event` code, an optional `outcome` and valid `trace_id` and `span_id` when available. The deployment log router supplies the host agent with per-process JSONL files. |
| Failure handling | Bound export queues, retries and shutdown time. Service startup and business operations must continue when the agent is unavailable. |

Each service owns its business metrics and runtime instruments. The `notification_*` series and Go runtime metrics below apply only to this service. Review agent and gateway allowlists for each service's names, attributes, log files and events before rollout.

## Notification service implementation in Go

The [HTTP middleware](../../../internal/transport/http/middleware.go) emits one outcome and one server span per request. It keeps request IDs for clients and drops them from exported telemetry. Route templates come from the router. Explicit pgx v5 hooks classify operations, time acquisition separately and omit SQL, bind values and error text. The application layer reports acceptance decisions through a callback. Domain policy has no OpenTelemetry dependency.

[Bootstrap](../../../internal/bootstrap/application.go) creates a process-local recorder. Workers and HTTP requests receive it through their contexts. Publish, consume and recovery operations start local spans. Propagating parents through Envoy, persisted outbox rows and AMQP headers belongs to [12D](12d-distributed-tracing.md). No schema or message changes are needed here.

The service counts a provider call at the network boundary after validation. A reserved or interrupted delivery has a separate claim count. A transition is counted after the storage transaction succeeds. The fake provider uses the same measurement boundary in tests.

## Logging and shutdown

- Emit one JSON stdout stream per process. Add `trace_id` and `span_id` from valid active contexts. Allow only trusted correlation fields and safe reason codes. Exclude credentials, headers, raw URLs, private keys, user identities, addresses, device tokens, message content, SQL parameters, panic values and provider bodies. Filter again at the agent and gateway.
- Bound container logging buffers and rotation. Test slow log sinks. Update [lifecycle assertions](../../../tests/integration/postgres/operations_test.go) to read structured fields while retaining stall, restart and generation checks.
- Register the existing [tracker snapshots](../../../internal/health/tracker.go) for observation. Keep callbacks free of network I/O. Preserve [Stage 12 shutdown](../../../internal/bootstrap/shutdown.go). After business work, flush with a fresh context limited to the remaining absolute deadline. Skip the flush if time runs out. Preserve the 37s work cutoff, 40s total and 45s Compose grace by default.

## Enabling telemetry

The base Compose project runs with export disabled. The optional [Compose overlay](../../../compose.telemetry.yaml) connects only the API to the local agent's external workload network. Set `WORKLOAD_NETWORK` and `OTEL_TLS_DIR` to the private network and a workload-only directory containing `ca.pem`, `cert.pem` and `cert-key.pem`. Set `OTEL_RESOURCE_ATTRIBUTES` to the deployment's `service.version` and `pmf.role`. The agent supplies host, namespace and environment. Set `OTEL_TRACES_SAMPLER_ARG` to the rollout's sampling ratio from 0 to 1. The overlay defaults to 100% for controlled runs.

```sh
docker compose -f compose.yaml -f compose.telemetry.yaml config --quiet
docker compose -f compose.yaml -f compose.telemetry.yaml up -d --build notification-service
```

For direct runs, set `OTEL_SDK_DISABLED=false` and the endpoint, protocol, CA, client certificate and key variables shown in the overlay. The agent requires TLS 1.3 on `https://otel-agent:4317`. Invalid telemetry settings or TLS files disable export and produce a sanitized warning. No agent connection is required at startup. To roll back, recreate the API with the base Compose file and leave the databases and queues intact.

Route the API's JSON stdout through the monitoring project's `agent/route_logs.py` to the agent log directory. Follow the monitoring runbook for rotation and permissions. The router runs outside the API. Metrics and traces travel separately via OTLP/gRPC.

The SDK uses a nonblocking 2,048-span queue, 512-span batches, a 15s metric reader, 3s exporter timeouts and a limit of 128 attribute sets per instrument. Exemplars are disabled. The JSON writer buffers 512 records. Inspect `notification_log_drops` and `notification_spans_total` grouped by `outcome`. Compare ended, exported and failed spans after draining. During active traffic, their difference includes queued and in-flight spans.

## Measurement contract

The table uses Prometheus output names after OTLP translation. Use seconds for durations, bytes for space and counters for events.

| Signal | Series | Boundary and dimensions |
| --- | --- | --- |
| HTTP | `notification_http_requests_total`, `notification_http_duration_seconds`, `notification_http_active` | Record bounded methods, route templates, response class, overloads and timeouts. Separate proxy rejections. |
| Acceptance | `notification_acceptance_total`, `notification_acceptance_duration_seconds` | New commit, matching replay, conflict, rejection or failure through receipt decision. Count new notifications only on commit. |
| PostgreSQL | `notification_db_pool_connections`, `notification_db_acquire_seconds`, `notification_db_operation_seconds`, `notification_db_operations_total` | Reuse pool statistics. Measure acquisition and execution separately, including timeouts, rollback, transaction failures and deadlocks. |
| Go runtime | `notification_go_goroutines`, `notification_go_heap_bytes`, `notification_go_allocated_bytes`, `notification_go_cpu_seconds`, `notification_go_gc_cpu_seconds` | Go runtime CPU estimates, heap, goroutines, allocations and GC CPU time. Compare with container saturation. |
| Supervision | Component states, restarts, last progress, in-flight work and shutdown duration | Group by component type and state. Distinguish idle, disabled, draining, stalled and stuck. Verify exit timing externally when final telemetry is lost. |
| Outbox | `notification_outbox_pending`, `notification_outbox_oldest_due_seconds`, `notification_publications_total`, `notification_publish_confirm_seconds` | Separate pending, scheduled retries, held and expired leases. Measure confirm latency, returns, NACKs, timeouts and persistence failures. |
| Consumers | `notification_jobs_total`, `notification_acks_total`, `notification_worker_progress_timestamp_seconds` | Received, redelivered, resolved and ACK outcomes. Keep publisher, consumer and recovery progress separate. |
| Delivery | `notification_provider_attempts_total`, `notification_provider_duration_seconds`, `notification_delivery_duration_seconds` | Channel, bounded outcome and throttle category. Separate one call from receipt-to-terminal latency including retries. |
| Recovery | `notification_recoveries_total`, `notification_quarantine_pending`, `notification_operator_replays` | Scheduled, exhausted, expired, quarantined and approved actions. Use durable audit records for short-lived replay commands. |

Count a new receipt only after commit. Record actual provider calls separately from reserved attempts, deferrals and redeliveries. Measure processing duration and committed channel transitions, including retry, held, rejected and exhausted outcomes. Provider acceptance alone cannot establish device or mailbox receipt.

Measure oldest due age from the earliest eligible pending time or expired lease. Exclude future scheduled retries and return zero only after a successful empty sample. Report failed reads as stale or missing. Aggregate the shared outbox, quarantine and audit gauges with a maximum across replicas. Only include instances with `notification_snapshot_up == 1`. The operator replay gauge counts durable audit rows. Sum rates from independent process counters. Keep DB sampling bounded and off request paths.

Use bounded labels and a tested series budget. Keep user, request, trace, notification, delivery, message and event IDs, idempotency keys, raw paths and arbitrary errors out of metric dimensions. Retain the [process identity](12b-server-collector.md#identity-contract) required to distinguish replicas.

## Acceptance checks

See [test instructions](../../testing.md#stage-12c-instrumentation) and [observed results](../../../test.md).

- [x] Verify the shared contract through the host agent using a language-neutral fixture with an OTLP metric, a span and a matching JSON log. Check the exported service and instance identity, metric unit, approved attributes and log-to-trace correlation without relying on Go SDK internals.
- [x] In-memory exporters and a fake clock prove one HTTP result, correct units and distinct new, replay and conflict counts. Include panic, deadline and rejected requests.
- [x] Two replicas produce distinct series. The maximum across both quarantine gauges matches one shared row. Repeated database samples preserve one approved replay. Redelivery alone never increments provider attempts.
- [x] Only approved resource and metric dimensions survive export. Check canary secrets across logs, spans, exemplars, labels and error responses. Verify trace correlation and supervision assertions.
- [x] Verify committed work during an agent outage. With the exporter stalled and its queue full, verify the retry delay and ACK only after persistence succeeds. See [12G](12g-operations-verification.md) for the load comparison and its limits.

**Publisher follow-up** — The 10 requests/s results predate the larger batches and immediate polling. Track any final load testing in [Stage 07B](13-release.md#todo-before-release--stage-07b-publisher-throughput).

**Production review** — Approve histogram buckets, metric dimensions, export intervals, SDK resource limits and dependency versions after the prototype.

**Next phase** [12D · Distributed tracing](12d-distributed-tracing.md)
