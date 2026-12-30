# 12F · Monitoring alerts

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12e-grafana-dashboards.md) · [Next](12g-operations-verification.md)

**Goal** — Use the [local health and progress signals from Stage 12](12-operations.md#background-progress), [exported metrics](12c-service-instrumentation.md) and [Grafana dashboards](12e-grafana-dashboards.md) to notify the right operator when work stalls.

## Alert ownership

Use Grafana-managed rules and built-in notification routing. Defer external Alertmanager until independent routing or multiple rule producers require it. Provision rules, policies and runbook links in `monitoring`. Set severity, evaluation interval, sustained duration, recovery condition and no-data behavior per rule. Name the on-call rotation and test recipient before enabling production paging.

| Signal | Proposed first responder | First action |
| --- | --- | --- |
| Too few ready Envoys for a service, rising authentication failures or upstream timeouts | Gateway and service owners | Check endpoint inventory, certificate status and proxy failures before comparing Go responses. |
| Sustained 5xx or high acceptance latency | Service on-call | Compare versions, readiness, gateway timeouts and database waits. |
| Rising pool waits, blocked transactions or low storage | Service and database operators | Check pool budgets across replicas, free disk and notification schema budget. |
| Oldest due age rising, failed routing, missing confirms or expired publication leases | Messaging operator | Inspect publisher progress, broker reachability, bindings and held events. |
| Ready work with no consumer progress or persistent unacknowledged work | Service on-call | Check enabled workers, leases, prefetch and provider deadlines. |
| Provider throttling, rejection spikes or uncertain submissions | Delivery owner | Check affected channel, account status and retry policy. Preserve uncertainty evidence. |
| Quarantine growth, exhausted attempts or repeated recovery | Delivery owner | Review [Stage 11](11-recovery.md) and audit history before any replay. |
| Host saturation, missing targets, dropped telemetry or full queues | Platform operator | Compare expected inventory, agent heartbeat, certificates, disk and backend health. |

Use a controlled receiver for test alerts. Suppress duplicate pages during a known upstream incident while retaining evidence. Arrange a check independent of Grafana for a total monitoring outage. Use [12G](12g-operations-verification.md) to exercise rules and [Stage 13](13-release.md) measurements to set production thresholds.

## Alert conditions

Combine missing progress with outstanding work and expected processing time. Treat a failed scrape as missing data. Distinguish a planned drain from an unexpected loss of capacity. A monitoring outage must never change the service's readiness decision.

- Compare ready capacity per service pool with deployment inventory. Track expected API pairs, active worker and publisher roles, and one agent per monitored host separately. A configured worker count alone does not prove workers are enabled. The current production mode queues external jobs without senders. Flag a mismatch if live delivery is expected.
- Group by environment, service and cause. Group confirmed shared-host failures by host across affected services. Keep an independent capacity alert if a service loses too many replicas. A missing agent alone indicates a telemetry gap.
- Evaluate delivery and error objectives from unsampled counters and backlog age. Keep identifiers, secrets, payloads and raw errors out of alert labels and notifications. Test the independent monitoring check outside the central failure domain.

## Acceptance checks

- [ ] Trigger and resolve each rule against a controlled receiver. Verify the owner, severity, dashboard and runbook.
- [ ] A stalled publisher or worker with pending work triggers the correct alert. Idle, disabled and intentionally draining replicas do not page.
- [ ] Lose a shared host and verify one grouped incident plus any sustained service capacity violations. Scale a healthy service and drain a replica without false alarms. Restore normal routing after recovery.
- [ ] Stop an agent and then the central monitoring system. Confirm missing-data handling and independent escalation.

**Decisions for review** — Approve production thresholds, evaluation windows, escalation contacts and maintenance policy.

**Next phase** [12G · Operations verification](12g-operations-verification.md)
