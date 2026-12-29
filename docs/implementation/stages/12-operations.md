# 12 · Health checks and graceful shutdown

[All stages](../README.md) · [Previous](11-recovery.md) · [Next](12a-central-monitoring.md)

**Goal** — Detect stalled work and safely drain one notification replica before adding centralized monitoring.

**Status** — Planned. The service already has request IDs, structured HTTP logs, dependency probes and HTTP draining. Complete the following work with local state, existing logs and isolated tests. No collector, Grafana instance or other microservice is required.

## Health behavior

Preserve the [existing health routes](../../../internal/transport/http/handlers.go) and response fields through Envoy. Use `GET /health/live` for process responsiveness and `GET /health/ready` for write traffic eligibility.

| Condition | Live | Ready | Action |
| --- | --- | --- | --- |
| Writable compatible database and available budget | 200 | 200 | Admit work. |
| Database down, read-only or incompatible | 200 while responsive | 503 | Stop new writes until a successful probe. |
| Broker or provider unavailable | 200 | 200 while capacity permits | Keep durable acceptance and record degraded delivery locally. |
| Notification budget reached | 200 | 503 | Reject new creates. Preserve safe receipt replay and inbox reads where routing permits. |
| Draining | 200 while listening | 503 | Remove the replica from rotation and reject new work. |

In [the health service](../../../internal/health/service.go), share one refresh across concurrent readiness requests. Start with a proposed one-second cache lifetime. Keep the cache lifetime separate from `HEALTH_PROBE_TIMEOUT` and `RABBITMQ_PROBE_TIMEOUT`. Bound every caller's wait, including when a dependency stalls. Check the drain flag before reading the cache and again before returning a result. A cached success must never override draining or bypass the acceptance transaction's storage checks.

## Background progress

Track each enabled loop in memory. Record when it last checked for work, when it last completed work and whether it is connected or waiting for a dependency. Log state changes with bounded reasons. Keep internal details out of public health responses.

| Component | Evidence of progress | When to investigate |
| --- | --- | --- |
| [Publisher](../../../internal/worker/publisher.go) | Polls, claims, broker confirms and persisted outcomes | Due events age without progress, or polling stops. |
| [Consumers](../../../internal/worker/consumer.go) | Active versus configured consumers, completed jobs and ACKs | No active consumer, or pending work outlasts the expected processing window. |
| Recovery scanner and dead-letter consumer | Last scan, resolved events and quarantine writes | An enabled loop stops or eligible work remains unresolved. |

An empty queue with a connected consumer is healthy. Distinguish idle, disabled, draining and stalled loops. Account for retry backoff, provider deadlines and lease duration before declaring a stall. Keep liveness and write readiness independent of these signals. [12C](12c-service-instrumentation.md) will export the same state and [12F](12f-alerts.md) will use it for alerts.

## Shutdown and scaling procedure

The [entry point](../../../main.go) already handles termination signals. [Bootstrap](../../../internal/bootstrap/application.go) currently shares cancellation across the HTTP server and workers. [RabbitMQ sessions](../../../internal/rabbitmq/jobs.go) can close sockets on cancellation. Separate stopping intake from cancelling active work so final confirms, result writes and ACKs still have live connections.

1. Give bootstrap one absolute deadline below the deployment grace period. Account for readiness propagation, in-flight work, dependency shutdown and final logging. Current defaults include a 15-second container grace period, a 10-second HTTP timeout and a 5-second publisher cleanup limit. Cap each phase by remaining time and reserve time for final cleanup. Validate the budget against provider deadlines and leases.
2. On SIGTERM, interrupt or partial startup failure, mark draining immediately. Stop new publisher claims, recovery scans and consumer deliveries. Allow a bounded interval for the load balancer to observe 503 before closing the listener. Keep Envoy available for existing connections.
3. Drain `internal/transport/http/server.go`, active publish confirms and already-started provider attempts concurrently. Allow transactions to settle. Release unstarted claims safely. Track active goroutines and bound waits including dependency close operations.
4. Persist each valid outcome or retry obligation before ACK. On timeout interrupt blocked I/O, close consumer channels with unfinished jobs unacknowledged and leave unresolved leases for recovery. Record interrupted submissions as uncertain where applicable. Never infer provider rejection from a timeout.
5. Close broker sessions and database resources after their users finish or reach the forced deadline. Flush logs within the remaining budget. Repeated signals must not start duplicate cleanup.
6. For a rolling update, start replacement capacity first and verify readiness and worker progress. Drain one old replica at a time. Pause or roll back when error rate rises or backlog no longer drains.

## Acceptance checks

Use [isolated fixtures](../../testing.md), fake providers and the [Stage 07A replica and crash scenarios](07a-resilience.md). Exercise the local behavior before starting 12A. Reserve the full monitoring stack and production-like routing checks for [12G](12g-operations-verification.md).

- [ ] Test every health state, concurrent refresh, cache expiry, probe timeout and a drain that starts during a successful refresh. Verify no downstream outage causes a restart loop.
- [ ] Stall the publisher and consumer independently. Detect each through local state and logs while an idle queue, disabled sender and scheduled backoff remain distinguishable.
- [ ] Send termination during HTTP commit, publish confirmation, provider submission and result persistence. Verify bounded exit, no premature ACK and recovery of unfinished work after restart.
- [ ] Exercise listener startup failure and repeated termination signals. Verify cleanup runs once and closes resources in dependency order.
- [ ] Route requests to a second healthy replica while the first drains. Verify the replacement keeps serving and completed channels are not submitted again.

**Decisions for review** — Confirm cache lifetime, stall detection windows, readiness propagation delay and the shared shutdown budget.

## Monitoring phases after Stage 12

| Phase | What the team should demonstrate |
| --- | --- |
| [12A · Central monitoring infrastructure](12a-central-monitoring.md) | Deploy Prometheus, Tempo, Loki, Grafana and central ingestion with private access. |
| [12B · Per-server telemetry collection](12b-server-collector.md) | Identify each application host and forward its telemetry through one local agent. |
| [12C · Notification service instrumentation](12c-service-instrumentation.md) | Measure HTTP, database, outbox, worker, provider and recovery operations. |
| [12D · Distributed tracing](12d-distributed-tracing.md) | Carry trace context through Envoy, the outbox, RabbitMQ and retries. |
| [12E · Grafana dashboards](12e-grafana-dashboards.md) | Move from fleet metrics to a host, request trace and related logs. |
| [12F · Monitoring alerts](12f-alerts.md) | Route alerts, handle missing data and verify escalation. |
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

**Next phase** [12A · Central monitoring infrastructure](12a-central-monitoring.md) · **After 12G** [13 · Integration testing and deployment](13-release.md)
