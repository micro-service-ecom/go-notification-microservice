# 12G · Operations verification

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12f-alerts.md) · [Next](13-release.md)

**Goal** — Prove that operators can locate a failed request across hosts, that collection failures have bounded impact and that a replica can exit without abandoning a committed obligation. Record measurements for the release review.

## Test environment

Follow the [development rules](../../../AGENTS.md) and [test isolation procedure](../../testing.md). Run the decoy before infrastructure tests. Use fresh per-run networks, generated credentials and explicitly verified resource ownership before migrations, writes, fault injection or cleanup. Fail closed on Docker or identity errors. Keep test-only fault hooks out of production builds.

Extend [Stage 07A](07a-resilience.md) with a disposable monitoring stack, a trusted gateway simulator and a test load balancer. Start at least two notification replicas with separate Envoys, collectors and host identities. Use a shared isolated PostgreSQL database and RabbitMQ queue, fake push provider and SMTP sink. Use a synthetic upstream service until a real caller exists. Repeat the routing and drain tests on separate disposable hosts before claiming host failure tolerance.

Do not use project environment files, developer endpoints, existing volumes, production telemetry, provider credentials or real paging recipients. Record image digests, versions, test clock offsets, worker settings, load, retention and machine limits with each run.

## Existing baseline

Run from the notification service root. Stop on the first failure. Repeat the [Stage 12 health and shutdown checks](12-operations.md#acceptance-checks) with monitoring enabled. Include a blocked exporter and verify the local agent stays available for the final bounded flush.

```powershell
go test -count=1 ./...
go test -count=1 -tags=integration -run '^TestDatabaseIsolation$' ./tests/integration/postgres/...
go test -count=1 -timeout=20m -tags=integration -skip '^TestDatabaseIsolation$' ./tests/integration/postgres/...
```

Run the [replica and crash profiles](07a-resilience.md#profiles) separately on an isolated runner. The current replica profile distributes requests from the client. Add a real health-aware test load balancer to validate removal and replacement.

## Verification matrix

| Test | Action | Required evidence |
| --- | --- | --- |
| Clean deployment | Start empty stores, provision dashboards, restart and restore a backup. | Data sources resolve, roles hold and prior samples remain queryable until expiry. |
| Routing and identity | Send concurrent creates through the load balancer. Route one acceptance, publication and delivery through different replicas using controlled fixtures. | One accepting replica per HTTP attempt, correct host and service identity per operation, a connected trace and one logical receipt. |
| Replay and retry | Lose a response, repeat the key and force one email retry after push succeeds. | Original notification ID, no duplicate initial work, one push, two email attempts, distinct event IDs and safe ACKs. |
| Broker and provider | Disconnect RabbitMQ, force a return, slow a provider and inject an uncertain SMTP result. | Durable backlog, correct degraded health, routing alerts, retry history and visible recovery without duplicate completed channels. |
| Database and capacity | Block writes, simulate schema mismatch and reach the configured storage budget. | Readiness fails, liveness stays responsive, writes are protected, safe replay and read behavior match the contract. |
| Telemetry failure | Stop an agent, isolate the central collector, stop stores individually and fill export queues. | Business results unchanged, memory and disk bounded, loss and recovery measured, no false zero-data dashboard. |
| Shutdown and replacement | Signal during HTTP commit, confirm wait, provider call, result write and before ACK. Repeat with one unresponsive dependency. | Readiness changes before removal, replacement serves traffic, exit meets the deadline, incomplete jobs recover and interrupted attempts remain auditable. |
| Privacy and access | Send synthetic canaries in tokens, keys, email, body, URL and provider errors. Query as operator, restricted viewer and unauthenticated caller. | No secret in exported records, errors, labels or alerts. Unauthorized dashboard, ingestion and diagnostics access fails. |
| Alert lifecycle | Trigger a sustained failure, idle periods and recovery. Interrupt monitoring itself. | Correct owner, grouping, runbook and resolution in a fake receiver. The independent monitoring check detects total loss. |

## Capacity and trace completeness

1. Compare the same [load profiles](../../../tests/load/tests.md) with telemetry disabled and enabled at 100% sampling. Keep worker count, provider pacing and input traffic constant. Include steady load, bursts, idle time, one slow provider and an outage followed by recovery.
2. Count unique test ingress attempts independently of exported traces. Compare expected root IDs with observed IDs after a bounded export delay. Check expected child spans and links, including retries. Record missing, duplicate, delayed and orphaned spans. Separate rejected requests and probes from business requests.
3. Reconcile accepted IDs with receipts, per-channel outcomes, outstanding leases, queued obligations, quarantine and fake provider calls. A dashboard alone cannot establish delivery correctness.
4. Record HTTP and delivery p50/p95/p99, throughput, error rate, peak due age, drain time, CPU, memory, network traffic, series count, queue occupancy and loss per signal. Compare outcomes during and after a collector failure.
5. Measure raw bytes per complete trace, compressed transfer and actual storage growth separately. For illustration, 100,000 daily requests at 3.1 KB per trace produce 310 MB per day, 9.3 GB in 30 days and 113.15 GB in 365 days using decimal units. This excludes logs, metrics, indexes and replication. Size retained storage from measured growth and headroom.
6. Remove redundant attributes and duplicate spans first. Recheck completeness and overhead with the same workload. Record any proposed sampling change for explicit review.

## Release evidence

- [ ] Healthy runs account for every controlled request and required span after the export window. Fault runs quantify any telemetry loss and the resulting visibility gap.
- [ ] Each matrix row has a named automated test or reproducible operator check, expected result, observed result and redacted evidence. Separate simulated hosts from real multi-host results.
- [ ] Compare actual retention cost and query performance with the proposed 30-day trace and log windows and 90-day metrics window. Test expiry and restore.
- [ ] Update [test.md](../../../test.md) with commands, versions, measured results and open risks. Keep raw reports in the ignored test-results directory and attach only sanitized summaries.
- [ ] Hand the [release review](13-release.md#acceptance-checks) agreed thresholds, shutdown budget, rollback procedure, on-call ownership and outstanding tests for real callers. Defer rollout if committed work is lost, ACK precedes persistence or sensitive data escapes.

**Next stage** [13 · Integration testing and deployment](13-release.md)
