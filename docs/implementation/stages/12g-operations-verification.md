# 12G · Operations verification

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12f-alerts.md) · [Next](13-release.md)

**Goal** — Prove that operators can locate a failed request across hosts, that collection failures have bounded impact and that a replica can exit without abandoning a committed obligation. Record measurements for the release review.

## Test environment

Follow the [development rules](../../../AGENTS.md) and [test isolation procedure](../../testing.md). Run the decoy before infrastructure tests. Use fresh per-run networks, generated credentials and explicitly verified resource ownership before migrations, writes, fault injection or cleanup. Fail closed on Docker or identity errors. Keep test-only fault hooks out of production builds.

Extend [Stage 07A](07a-resilience.md) with a disposable monitoring stack and a trusted gateway simulator that routes through health-aware service pools. Use isolated shared PostgreSQL and RabbitMQ, a fake push provider and an SMTP sink.

1. Start two notification replicas plus a synthetic second service on one simulated host. Give each API its own Envoy, matching certificates and private upstream. Share one agent.
2. Add a second simulated host with its own network, host identity, agent and notification replica. Forward both agents to a separate telemetry gateway. Change only the notification pool and verify the other service remains reachable.
3. Repeat routing, host loss and draining on independent disposable hosts before claiming host failure tolerance. Verify deployment automation restores capacity and updates inventory. Record any untested failure domains.

Do not use project environment files, developer endpoints, existing volumes, production telemetry, provider credentials or real paging recipients. Record image digests, versions, test clock offsets, worker settings, load, retention and machine limits with each run. Extend [test isolation](../../../internal/testkit/isolation.go) to clear inherited `OTEL_*` settings and monitoring destinations. Use decoy receivers to prove no telemetry escapes the fixture.

## Existing baseline

Run from the notification service root. Stop on the first failure. Repeat the [Stage 12 health and shutdown checks](12-operations.md#acceptance-checks) with telemetry off, enabled, blocked and completely absent. Include the final bounded flush when time permits.

```powershell
go test -count=1 ./...
go test -count=1 -tags=integration -run '^TestDatabaseIsolation$' ./tests/integration/postgres/...
go test -count=1 -timeout=20m -tags=integration -skip '^TestDatabaseIsolation$' ./tests/integration/postgres/...
```

Run the [replica and crash profiles](07a-resilience.md#profiles) separately on an isolated runner. Client-selected endpoints alone cannot verify automatic traffic removal.

**Publisher checkpoint.** At final verification, use [Stage 07B](13-release.md#todo-before-release--stage-07b-publisher-throughput) to measure polling, confirms and database writes before increasing sustained load. The [recorded 10/s runs](../../../test.md) left 402 and 165 unresolved events near completion under different host conditions. Reproduce the baseline on a dedicated runner. Compare combined processes with separate roles if introduced. Preserve lease checks, routed confirms and ACK ordering.

## Verification matrix

| Test | Action | Required evidence |
| --- | --- | --- |
| Clean deployment | Start empty stores, provision dashboards, restart and restore a backup. | Data sources resolve, roles hold and prior samples remain queryable until expiry. |
| Routing and identity | Drive concurrent requests through the gateway pool. Accept on A, publish on B and consume on C. Restart a process on the same host. | One logical receipt, correct Envoy pairing, distinct process series, correct host history and connected spans or links. |
| Placement and failure | Saturate one container, lose a shared host, then replace its replicas. Check pool discovery and expected host inventory. | Remaining capacity and error rates recorded per service. No duplicate shared gauges. One lost agent alone never removes a healthy API. |
| Independent scaling | Change worker concurrency, then publisher or API counts separately where roles exist. | Record enabled components, database budgets including rollout overlap, queue age, provider pacing and throughput. Report role separation as pending while processes remain combined. |
| Replay and retry | Lose a response, repeat the key and force one email retry after push succeeds. | Original notification ID, no duplicate initial work, one push, two email attempts, distinct event IDs and safe ACKs. |
| Broker and provider | Disconnect RabbitMQ, force a return, slow a provider and inject an uncertain SMTP result. | Durable backlog, correct degraded health, routing alerts, retry history and visible recovery without duplicate completed channels. |
| Database and capacity | Block writes, simulate schema mismatch and reach the configured storage budget. | Readiness fails, liveness stays responsive, writes are protected, safe replay and read behavior match the contract. |
| Telemetry failure | Stop an agent, isolate the central collector, stop stores individually and fill export queues. | Business results unchanged, memory and disk bounded, loss and recovery measured, no false zero-data dashboard. |
| Shutdown and replacement | Signal during HTTP commit, confirm wait, provider call, result write and before ACK. Repeat with one unresponsive dependency. | No new work after drain begins. Replacement serves traffic, exit meets the deadline, incomplete jobs recover and interrupted attempts remain auditable. |
| Compose rollout | Rehearse the actual deployment stop sequence. The current Envoy dependency can stop the proxy first during stack teardown. Start replacement capacity, withdraw the old pair, signal Go and keep Envoy available through drain. | Verify health-aware removal, in-flight completion and no premature proxy exit. With defaults, force at 37s if needed, exit by 40s within the 45s Compose grace, even with blocked telemetry. |
| Gateway expansion | Before adding ingestion gateways, move streams between instances and restart one. If tail sampling is enabled, exercise trace-ID routing and late spans. | No inflated counter rates, stale series expire, and missed or split traces are quantified. |
| Privacy and access | Send synthetic canaries in tokens, keys, email, body, URL and provider errors. Query as operator, restricted viewer and unauthenticated caller. | No secret in exported records, errors, labels or alerts. Unauthorized dashboard, ingestion and diagnostics access fails. |
| Alert lifecycle | Trigger a sustained failure, idle periods and recovery. Interrupt monitoring itself. | Correct owner, grouping, runbook and resolution in a fake receiver. The independent monitoring check detects total loss. |

## Capacity and trace completeness

The [12C measurements](../../../test.md#load-measurements) cover disconnected, disabled and connected export on one Docker Desktop VM. The previous publisher accumulated pending work at 10/s in all three modes with batches of ten and a delay after each batch. The connected 4/s soak passed for 30 minutes. Recheck sustained capacity on a dedicated runner before raising traffic. The per-request HTTP timings varied between runs, so these samples do not establish a production overhead budget.

1. Compare the same [load profiles](../../../tests/load/tests.md) with telemetry off, metrics only, metrics plus logs, full local tracing and the proposed production sampling rate. Hold workload, concurrency and provider pacing constant. Include bursts, slow providers, idle time, telemetry outages and recovery.
2. Count unique test ingress attempts independently of exported traces. Compare expected root IDs with observed IDs after a bounded export delay. Check expected child spans and links, including retries. Record missing, duplicate, delayed and orphaned spans. Separate rejected requests and probes from business requests.
3. Reconcile accepted IDs with receipts, per-channel outcomes, outstanding leases, queued obligations, quarantine and fake provider calls. A dashboard alone cannot establish delivery correctness.
4. Record HTTP and delivery p50/p95/p99, throughput, error rate, peak due age, drain time, CPU, memory, network traffic, series count, queue occupancy and loss per signal. Compare outcomes during and after a collector failure.
5. Measure raw bytes per trace, compressed network traffic and physical storage growth separately. Compare queue saturation, dropped spans and metric points, ingestion lag and cost across sampling policies.
6. Remove redundant attributes and duplicate spans first. Repeat under identical load. Agree on latency, CPU, loss and cost budgets before production.

### Load progression

Use the existing 5/s smoke and 10/s baseline, then 50/s, 200/s and the ramp to 1,000/s as capacity permits. Separate burst results from sustainable throughput. Track offered versus achieved traffic, HTTP 503s and dropped iterations. Require stable backlog, acceptable latency and reconciled outcomes before increasing steady load. Soak for 30 minutes at 80% of the measured sustainable rate.

Treat **100,000 incoming requests per second** as a long-term planning scenario. Confirm the notification share, create/read mix, provider quotas and peak duration. Above the existing harness range, validate generator capacity and use distributed load generation as needed.

| Estimate | Calculation |
| --- | --- |
| Trace ingestion | Requests/s × average spans/request including async work × fraction recorded at source. Tail sampling affects retention after ingestion. |
| Raw log bytes/day | Average requests/s × retained logs/request × bytes/log × 86,400, plus background logs. |
| Metric samples/s | Active series divided by scrape interval in seconds, summed across scrape jobs. Include histogram buckets. |
| Storage | Measured stored bytes/day × retention days × replication factor, plus index and free-space allowances where excluded from measurements. |
| Collector count | Divide peak input per second by measured sustainable input per Collector at target utilization. Round up and allow for failure. |
| Queue memory | Input bytes/s × desired buffer seconds plus measured overhead. Cap memory and measure loss beyond that window. |
| Delivery demand | Creates/s × mean external channels/create × attempts/channel. Backlog drains only when sustainable completion rate exceeds incoming work. |

For illustration, sustained 100,000 requests/s yields 8.64 billion requests/day. At one 3.1 KB trace per request, full retention gives 26.784 TB/day raw, or 267.84 GB/day at 1% uniform sampling. These decimal estimates exclude extra linked traces, compression, logs, metrics, indexes and replication.

## Release evidence

- [ ] Healthy 100% runs account for every controlled request and required span after the export window. Sampled runs separate intentional exclusions from unexpected loss. Fault runs quantify visibility gaps.
- [ ] Each matrix row has a named automated test or reproducible operator check, expected result, observed result and redacted evidence. Separate simulated hosts from real multi-host results.
- [ ] Compare storage and query cost against the [12A retention proposals](12a-central-monitoring.md#access-and-retention). Test expiry, quotas and restore.
- [ ] Update [test.md](../../../test.md) with commands, versions, measured results and open risks. Keep raw reports in the ignored test-results directory and attach only sanitized summaries.
- [ ] Hand the [release review](13-release.md#acceptance-checks) agreed thresholds, shutdown budget, rollback procedure, on-call ownership and outstanding tests for real callers. Defer rollout if committed work is lost, ACK precedes persistence or sensitive data escapes.

**Next stage** [13 · Integration testing and deployment](13-release.md)
