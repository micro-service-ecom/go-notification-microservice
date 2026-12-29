# 12 · Observability and graceful shutdown

[All stages](../README.md) · [Previous](11-recovery.md) · [Next](12a-central-monitoring.md)

**Goal** — Let operators trace a notification, detect stalled work and roll a process without abandoning a delivery. Instrument each earlier feature as it is built. This stage completes the shared monitoring, health and lifecycle behavior.

## Implementation phases

**Status** — Planned. The current service has request IDs, structured request summaries, dependency probes and HTTP draining. The following phases describe proposed changes. Their checks remain open until implementation and verification.

| Phase | What the team should demonstrate |
| --- | --- |
| [12A · Central monitoring infrastructure](12a-central-monitoring.md) | Deploy Prometheus, Tempo, Loki, Grafana and central ingestion with private access. |
| [12B · Per-server telemetry collection](12b-server-collector.md) | Identify each application host and forward its telemetry through one local agent. |
| [12C · Notification service instrumentation](12c-service-instrumentation.md) | Measure HTTP, database, outbox, worker, provider and recovery operations. |
| [12D · Distributed tracing](12d-distributed-tracing.md) | Carry trace context through Envoy, the outbox, RabbitMQ and retries. |
| [12E · Grafana dashboards](12e-grafana-dashboards.md) | Move from fleet metrics to a host, request trace and related logs. |
| [12F · Alerts, health and graceful shutdown](12f-alerts-shutdown.md) | Detect stalled work, route alerts and drain replicas within one deadline. |
| [12G · Operations verification](12g-operations-verification.md) | Verify cross-host behavior, fault tolerance, privacy and monitoring costs. |

## Deployment model

Each application server hosts one service replica with its own Envoy sidecar and OpenTelemetry (OTel) Collector. A logical load balancer for each service selects a ready replica. Notification is the first service. Future Auth and Order services can adopt the same contract without sharing application hosts.

```text
Gateway or trusted caller
        |
Notification load balancer
        |
        +---- Server A     Envoy -> Go replica A     Local OTel Collector A
        +---- Server B     Envoy -> Go replica B     Local OTel Collector B
        +---- Server C     Envoy -> Go replica C     Local OTel Collector C

All local collectors -> Central OTel Collector -> Prometheus (metrics)
                                            +-> Tempo (traces)
                                            +-> Loki (logs)

Grafana queries all three stores for dashboards, investigation and alerts.
```

The replicas share durable notification storage and the delivery queue. Any eligible replica can publish or consume committed work. Trace context must survive those handoffs. Keep the monitoring system independent of application availability. Start with 100% trace sampling and measure completeness, cost and retention before production.

## Signals and ownership

| Signal | What to collect | First investigation |
| --- | --- | --- |
| HTTP | Request rate, latency distribution, 4xx, 5xx, idempotent replays and conflicts | Gateway retries, deadlines and database waits |
| Storage | Pool utilization, acquisition delay, timeouts, deadlocks, slow queries and free space | Shared pool budget, missing indexes and blocked migrations |
| Outbox | Oldest due age, pending rows, lease expiry, confirms, returns and unresolved events | Publisher heartbeat, routing and broker connections |
| Queue | Ready and unacknowledged jobs, redelivery rate and active consumers | Worker health, prefetch and provider latency |
| Delivery | Acceptance latency, outcomes, attempts, throttles and uncertainty by channel | Provider status, credentials and affected destinations |
| Recovery | Exhausted deliveries, quarantine count, stuck leases and manual replay activity | Incident history and authorized recovery options |

Connect gateway request ID, notification ID, event ID, delivery ID and attempt number in restricted structured logs or traces. Propagate sanitized correlation across async boundaries. Keep metric labels low-cardinality, using route templates, channel and outcome. Never log bearer tokens, raw keys, email addresses, message content, credentials or full provider errors.

## Health behavior

| Condition | Liveness | HTTP readiness and action |
| --- | --- | --- |
| Healthy API and writable database | 200 | 200 |
| Database unavailable or schema incompatible | 200 while responsive | 503 until writes can be accepted safely |
| Broker or provider unavailable | 200 | 200 while durable backlog capacity remains, with degraded delivery alert |
| Monitoring unavailable | 200 | Keep the existing readiness decision and count lost telemetry. |
| Backlog threatens available storage | 200 | Throttle or reject new creates with 503. Preserve safe inbox reads where possible. |
| Draining process | 200 until exit | 503 so new traffic moves to other instances |

Do not restart a healthy API repeatedly because a downstream system is unavailable. Check worker and publisher progress independently so a live HTTP listener cannot hide a dead consumer.

## Shutdown and scaling procedure

1. Signal draining and fail readiness. Stop accepting new claims and cancel new consumer deliveries.
2. Allow in-flight HTTP transactions, broker confirmations and provider calls to finish within a bounded deadline. Retain database and broker connections while final writes and ACKs complete.
3. Finish committed jobs. On timeout, close the consumer channel with unfinished jobs unacknowledged. Leave unresolved leases for recovery and log interrupted provider submissions.
4. Close broker and database resources, flush telemetry within the remaining time and exit. During a rolling update, start and verify replacement capacity first.

## Acceptance checks

- [ ] Trace one logical request through a replay and an email retry without exposing content. Inspect logs, metrics and error responses for secret leakage.
- [ ] Inject database, broker, provider and telemetry outages. Health routes and alerts identify the affected component without restart loops.
- [ ] Send a shutdown signal during HTTP commit, publish confirmation and provider submission. Verify bounded exit, recovery and no premature ACK.
- [ ] Demonstrate that a second healthy replica can continue serving during a drain. A single instance alone cannot provide uninterrupted replacement.

## Decisions for review

Review the proposed 30-day trace and log retention and 90-day metric retention against measured usage. Approve the access policy, service-level targets, alert ownership and termination grace period. Decide how the deployment platform will expose separate worker health and write readiness.

**Next phase** [12A · Central monitoring infrastructure](12a-central-monitoring.md) · **After 12G** [13 · Integration testing and deployment](13-release.md)
