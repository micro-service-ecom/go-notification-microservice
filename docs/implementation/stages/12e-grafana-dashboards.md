# 12E · Grafana dashboards

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12d-distributed-tracing.md) · [Next](12f-alerts.md)

**Goal** — Let an operator start with a fleet-wide symptom, isolate a host or service and follow the affected request through its background work from one Grafana login.

## Provisioning

1. In the proposed `monitoring` repository, create `grafana/provisioning/datasources/` for Prometheus, Tempo and Loki. Give each a stable UID. Keep private endpoints and secrets in deployment configuration.
2. Load dashboard definitions from `grafana/dashboards/` through a versioned file provider. Split shared fleet views from notification-specific queries. Provision links and variables so a clean deployment needs no manual panel editing.
3. Start with environment, time range and service. Filter by version, host, instance and runtime role, then route template, channel or outcome where relevant. Preserve selections and time range across links. Allow a host view even when a service is down.
4. Use the [identity contract](12b-server-collector.md#identity-contract) to map resource names consistently in all stores. Check actual exporter names against the [metric contract](12c-service-instrumentation.md#measurement-contract). Keep trace and business identifiers as search fields in restricted data.
5. Provide a read-only operations role, restricted log and trace access, and a separate provisioning role. Test permissions on direct data source queries and shared links. Document production sign-in, access review and revocation. If the Grafana edition lacks data-source restrictions, enforce isolation through separate organizations or backend access controls.

## Dashboard inventory

| View | Panels | Investigation |
| --- | --- | --- |
| System overview | Expected and reporting replicas, request and error rates, oldest outstanding work, telemetry freshness | Compare a single-host issue with a shared outage. |
| Host and container resources | CPU, memory, throttling, free disk, I/O, network, limits and restarts | Compare all services on one host with its single agent. |
| Replica performance | Instance, version, role, Go CPU, heap, goroutines, GC, active requests, errors and latency | Detect one slow replica, an uneven traffic split or a regression after replacement. |
| Envoy and authentication | Ready endpoints per pool, JWT failures, upstream latency, connection failures, timeouts and local replies | Separate Envoy 401s, application 403s and upstream failures. |
| Service health | Traffic, HTTP classes, p50/p95/p99, in-flight work, replay and conflict counts, readiness and drain state | Compare replicas and versions during rollout. |
| PostgreSQL | Pool occupancy and acquisition latency, timeouts, slow operations, blocked work, deadlocks, schema budget and physical capacity | Distinguish a local pool wait from database-wide pressure. |
| RabbitMQ and outbox | Pending and due rows, oldest due age, publication latency, confirms, returns, ready and unacknowledged jobs, redelivery, consumers and dead letters | Separate publisher failure from worker or provider delay. |
| Notifications | API commit latency, end-to-end delivery latency, provider call duration, attempts, throttles, uncertainty, held work, recovery and quarantine | Compare push and email. Show accepted, rejected and exhausted outcomes separately. |
| Workers and recovery | Enabled and connected consumers, in-flight jobs, last progress, restarts, stalled loops, retries, recovery and drain time | Identify the affected component and compare backlog with provider limits. |
| Observability infrastructure | Agent and gateway CPU, memory, ingestion, queue utilization, refusals, failed exports, drops, scrape freshness and storage | Distinguish one failed agent from a central outage. |

## Trace and log exploration

Provision metric exemplars to Tempo where supported. Verify the negotiated scrape format preserves them. Configure links in both directions between Tempo spans and Loki logs. Index only stable, low-cardinality log fields. Keep instance IDs and [12D correlation fields](12d-distributed-tracing.md#correlation-and-privacy) in restricted structured metadata. Show explicit missing data for stopped agents, stale samples or failed scrapes.

## Query rules

- Calculate request rate per second from counter increases. Compute the 5xx fraction against matching requests over the same window, keeping client errors, authentication failures and replays separately visible. Treat zero traffic as idle.
- Aggregate histogram buckets across the selected replicas before computing each percentile. Do not average replica percentiles. Use distinct panels for HTTP acceptance, receipt-to-channel completion and one provider call.
- Sum independent worker and HTTP rates. Read cluster-wide queue depth and outbox counts once. Use the worst replica for saturation and identify the owner. Compare expected hosts with recent samples to detect silent failures.
- Keep business and trace IDs out of enumerated dashboard variables. When an exemplar is unavailable, narrow logs by service and time, then use a trusted request or notification ID to find related attempts.

## Operator walkthrough

Open the proposed local Grafana at `http://127.0.0.1:3000` after [12A](12a-central-monitoring.md). Choose the test environment and `notification-service`. Locate a rising delivery percentile, filter to email, and inspect worker progress and oldest due age. Search for the sample notification ID in authorized logs, open its trace, then compare the accepting host with the worker host. Confirm one persisted result before considering [operator replay](../../../README.md#operator-replay).

## Acceptance checks

- [ ] Provision on empty volumes twice and confirm the same data sources, dashboard UIDs, links and access boundaries.
- [ ] With two replicas and a slow SMTP fixture, isolate the correct service, role, host, version, instance and channel. Follow a sampled failure to its logs and investigate an unsampled failure by notification ID.
- [ ] Reconcile displayed counts with receipts, outbox events, broker observations and fake provider records. Replication must not inflate totals.
- [ ] Stop a collector and verify missing data is visible. Confirm a restricted viewer cannot retrieve protected logs or trace attributes.
- [ ] Add a synthetic second service on a shared host, then replace a replica. Verify all ten views, the affected Envoy pool and one agent per host without editing notification queries.

**Decisions for review** — Agree on dashboard maintainers, refresh intervals, permitted search fields and the default operational time range. Keep the prior dashboard bundle for rollback.

**Next phase** [12F · Monitoring alerts](12f-alerts.md)
