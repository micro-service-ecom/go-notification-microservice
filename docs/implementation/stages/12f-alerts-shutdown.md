# 12F · Alerts, health and graceful shutdown

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12e-grafana-dashboards.md) · [Next](12g-operations-verification.md)

**Goal** — Alert the right operator when work stalls, remove a draining replica from traffic and finish active work within the deployment deadline.

## Alert ownership

Provision Grafana rules, notification policies and runbook links in the monitoring repository. Set severity, evaluation interval, sustained duration, recovery condition and no-data behavior for every rule. Group by environment, service and cause. Name the actual on-call rotation and test recipient before enabling production paging.

| Signal | Proposed first responder | First action |
| --- | --- | --- |
| Sustained 5xx or high acceptance latency | Service on-call | Compare versions, readiness, gateway timeouts and database waits. |
| Rising pool waits, blocked transactions or low storage | Service and database operators | Check pool budgets across replicas, free disk and notification schema budget. |
| Oldest due age rising, failed routing, missing confirms or expired publication leases | Messaging operator | Inspect publisher progress, broker reachability, bindings and held events. |
| Ready work with no consumer progress or persistent unacknowledged work | Service on-call | Check enabled workers, leases, prefetch and provider deadlines. |
| Provider throttling, rejection spikes or uncertain submissions | Delivery owner | Check affected channel, account status and retry policy. Preserve uncertainty evidence. |
| Quarantine growth, exhausted attempts or repeated recovery | Delivery owner | Review [Stage 11](11-recovery.md) and audit history before any replay. |
| Host saturation, missing targets, dropped telemetry or full queues | Platform operator | Compare expected inventory, agent heartbeat, certificates, disk and backend health. |

Use a controlled receiver for test alerts. Suppress duplicate pages during a known upstream incident while retaining evidence. Arrange a check independent of Grafana for a total monitoring outage. Use [12G](12g-operations-verification.md) to exercise rules and [Stage 13](13-release.md) measurements to set production thresholds.

## Health contract

Preserve the existing [HTTP paths](../../../internal/transport/http/handlers.go) through Envoy. Use `GET /health/ready` for load-balancer eligibility. Check `GET /health/live` independently for process responsiveness.

| Condition | Live | Ready | Action |
| --- | --- | --- | --- |
| Writable compatible database and available budget | 200 | 200 | Admit work. |
| Database down, read-only or incompatible | 200 while responsive | 503 | Stop new writes until a successful probe. |
| Broker or provider unavailable | 200 | 200 while capacity permits | Keep durable acceptance and alert on delayed delivery. |
| Notification budget reached | 200 | 503 | Reject new creates. Preserve safe receipt replay and inbox reads where routing permits. |
| Collector or telemetry backend unavailable | 200 | Unchanged | Bound exports, count losses and keep processing. |
| Draining | 200 while listening | 503 | Remove the replica and reject new work. |

In `internal/health/`, share concurrent probes and cache results briefly under `HEALTH_PROBE_TIMEOUT` and `RABBITMQ_PROBE_TIMEOUT`. Bound the caller wait even with a stalled dependency. Check drain state before and after the cache. Keep the acceptance transaction's storage checks authoritative. Preserve public response fields and expose detailed progress only to operators.

Track configured versus active consumers and publisher, dead-letter and recovery loops independently. Separate a healthy idle loop from stalled work by combining heartbeat, backlog and last successful completion. Suppress missing-worker alerts when sending is intentionally disabled.

## Shutdown sequence

The [entry point](../../../main.go) already handles termination signals. [Bootstrap](../../../internal/bootstrap/application.go) currently shares cancellation across the HTTP server and workers. [RabbitMQ sessions](../../../internal/rabbitmq/jobs.go) can close sockets on cancellation. Separate stopping intake from cancelling active work so final confirms, result writes and ACKs still have live connections.

1. Give bootstrap one absolute deadline below the deployment grace period. Account for readiness propagation, in-flight work, dependency shutdown and telemetry flush. Current defaults include a 15-second container grace period, a 10-second HTTP timeout and a 5-second publisher cleanup limit. Cap each phase by remaining time and reserve time for final cleanup. Validate the budget against provider deadlines and leases.
2. On SIGTERM, interrupt or partial startup failure, mark draining immediately. Stop new publisher claims, recovery scans and consumer deliveries. Let the load balancer observe 503 before removing the listener. Keep Envoy available for existing connections.
3. Drain `internal/transport/http/server.go`, active publish confirms and already-started provider attempts concurrently. Allow transactions to settle. Release unstarted claims safely. Track active goroutines and bound waits including dependency close operations.
4. Persist each valid outcome or retry obligation before ACK. On timeout interrupt blocked I/O, close consumer channels with unfinished jobs unacknowledged and leave unresolved leases for recovery. Record interrupted submissions as uncertain where applicable. Never infer provider rejection from a timeout.
5. Close broker sessions and database resources after their users finish or reach the forced deadline. Flush logs and exporters within the remaining budget. Keep the local agent alive through the flush. Repeated signals must not start duplicate cleanup.
6. For a rolling update, start replacement capacity first and verify readiness and worker progress. Drain one old replica at a time. Pause or roll back when error rate rises or backlog no longer drains.

## Acceptance checks

- [ ] Test each health state, concurrent probes, stale cache during drain and no restart loop during downstream outages.
- [ ] Trigger and resolve each rule in isolation. Idle healthy workers do not page. A missing heartbeat with pending work does.
- [ ] Send termination during HTTP commit, broker confirmation, provider submission and result persistence. Verify bounded exit and no premature ACK.
- [ ] Exercise listener startup failure, repeated signals and a blocked exporter. Prove a second replica serves through a drain.

**Decisions for review** — Approve the shutdown deadline, load-balancer removal delay, probe cache lifetime, production alert thresholds and escalation contacts.

**Next phase** [12G · Operations verification](12g-operations-verification.md)
