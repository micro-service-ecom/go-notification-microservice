# 12 · Health checks and graceful shutdown

[All stages](../README.md) · [Previous](11-recovery.md) · [Next](12a-central-monitoring.md)

**Goal** — Detect stalled work and safely drain one notification replica before adding centralized monitoring.

**Status** — Implemented for a single Go process per replica. The [test report](../../../test.md) records isolated verification. Central monitoring starts in 12A.

## Health behavior

Preserve the [existing health routes](../../../internal/transport/http/handlers.go) and response fields through Envoy. Use `GET /health/live` for process responsiveness and `GET /health/ready` for write traffic eligibility.

| Condition | Live | Ready | Action |
| --- | --- | --- | --- |
| Writable compatible database and available budget | 200 | 200 | Admit work. |
| Database down, read-only or incompatible | 200 while responsive | 503 | Stop new writes until a successful probe. |
| Broker or provider unavailable | 200 | 200 while capacity permits | Keep durable acceptance and record degraded delivery locally. |
| Notification budget reached | 200 | 503 | Reject new creates. Preserve safe receipt replay and inbox reads where routing permits. |
| Draining | 200 while listening | 503 | Remove the replica from rotation and reject new work. |

The [readiness cache](../../../internal/health/service.go) shares a refresh across concurrent requests on each replica. It stores successes and failures for `HEALTH_CACHE_TTL` (1s) after completion. PostgreSQL and RabbitMQ run concurrently within `HEALTH_PROBE_TIMEOUT` (3s). The broker also has its own `RABBITMQ_PROBE_TIMEOUT` (3s). A cancelled caller can leave independently. A blocked probe holds its slot until it exits, so later refreshes report that dependency down without accumulating goroutines. Draining cancels the refresh and overrides cached results. The acceptance transaction always checks storage.

## Background progress

The [supervisor](../../../internal/supervisor/supervisor.go) runs one goroutine per enabled component with a separate [progress tracker](../../../internal/health/tracker.go). Each tracker records generation, operation deadline, heartbeat, success, failure, connection state and retry timing. Inspect `docker compose logs -f notification-service` on each host. Health routes expose no component details.

| Component | Evidence of progress | When to investigate |
| --- | --- | --- |
| [Publisher](../../../internal/worker/publisher.go) | Polls, claims, broker confirms and persisted outcomes | Due events age without progress, or polling stops. |
| [Consumers](../../../internal/worker/consumer.go) | Active versus configured consumers, completed jobs and ACKs | No active consumer, or pending work outlasts the expected processing window. |
| Recovery scanner and dead-letter consumer | Last scan, resolved events and quarantine writes | An enabled loop stops or eligible work remains unresolved. |
| Outbox monitor | Completed stale-event checks | Checks fail or an overdue event warning persists. |

Component names are `publisher`, `worker-1` through the configured worker count, `recovery`, `dead-letter` and `outbox-monitor`. A connected consumer checking an empty queue is idle. Disabled loops stay off. Database and broker errors use normal retry paths. These states do not change liveness or gate writes independently of storage readiness.

- The watchdog checks every second. An operation gets its expected duration plus 5s tolerance, including scheduled waits and provider timeouts. Only the loop reports progress.
- On `stalled`, cancel the affected run and interrupt its I/O. After 5s without exit, log `stuck`. Never launch a second copy while the original is running. If it stays frozen, replace the replica using the procedure below.
- A panic, unexpected exit or cancelled stall restarts only the exited loop. Backoff starts at 1s, doubles, adds up to 20% jitter and caps at 60s. Each component permits five restarts in a rolling five-minute window, then waits at least five minutes. Shutdown interrupts retries. Logs omit panic values.
- [12C](12c-service-instrumentation.md) exports telemetry when enabled and [12F](12f-alerts.md) will alert on it. See [.env.example](../../../.env.example) for current settings.

## Shutdown and scaling procedure

[Bootstrap](../../../internal/bootstrap/application.go) binds the TLS listener before starting any background work. A bind or TLS error releases acquired resources. The [shutdown coordinator](../../../internal/bootstrap/shutdown.go) uses one absolute deadline, including time spent waiting for HTTP and database cleanup.

1. Start replacement capacity first. Check readiness and worker progress, keep Envoy available and drain one old replica at a time. Pause the rollout if errors rise or the backlog stops draining.
2. On SIGTERM or interrupt, fail readiness and stop intake, scans and restarts. Keep the listener open for `DRAIN_PROPAGATION_DELAY` (2s). Then allow up to `HTTP_SHUTDOWN_TIMEOUT` (10s) for active requests within the remaining budget.
3. Allow an admitted publish or channel to finish concurrently. Save confirms and release unstarted claims within the lease and publisher cleanup budget. Persist delivery outcomes or retry obligations before ACK. If another channel remains, leave the message unacknowledged for redelivery. An interrupted submission may have reached the provider. Existing uncertainty and lease recovery rules apply.
4. At 37s by default, cancel active work and interrupt blocked sockets. Close the pool after its users finish or on forced cancellation. The final 3s are reserved for cleanup. A forced shutdown returns an error. The process deadline is 40s and Compose allows 45s.
5. Keep `SHUTDOWN_TIMEOUT` above propagation plus cleanup reserve and below the deployment grace. Allow enough work time for the longest provider timeout and persistence. The default 30s email deadline plus a 5s database operation fit within the 37s work window. Lease checks remain in force.

## Acceptance checks

Use [isolated fixtures](../../testing.md), fake providers and the [Stage 07A replica and crash scenarios](07a-resilience.md). Exercise the local behavior before starting 12A. Reserve the full monitoring stack and production-like routing checks for [12G](12g-operations-verification.md).

- [x] Test every health state, concurrent refresh, cache expiry, probe timeout and a drain that starts during a successful refresh. Verify no downstream outage causes a restart loop.
- [x] Verify independent publisher and worker panic recovery, cooperative stall cancellation, frozen-loop isolation, idle waits and restart limits.
- [x] Send termination during HTTP commit, publish confirmation, provider submission and result persistence. Verify bounded exit, no premature ACK and recovery of unfinished work after restart.
- [x] Exercise listener startup failure and repeated termination signals. Verify cleanup runs once and closes resources in dependency order.
- [x] Route requests to a second healthy replica while the first drains. Verify the replacement keeps serving and completed channels are not submitted again.

Run the [Stage 12 checks](../../testing.md#stage-12-replica-operations) before changing budgets or rolling out new replicas.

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
