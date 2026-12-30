# 12A · Central monitoring infrastructure

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12-operations.md) · [Next](12b-server-collector.md)

**Goal** — Stand up one monitoring system that can receive telemetry from the first notification server and later serve the whole fleet. Prove the data paths using synthetic signals before changing the application.

## Ownership and deployment

Keep agent and gateway configurations in one proposed sibling repository, `monitoring`. Deploy them independently. The platform team manages access, storage and deployment. Service teams own their signals, dashboards and runbooks.

| Mode | What runs |
| --- | --- |
| Everyday development | Keep the existing application Compose project. Telemetry export defaults to off. No monitoring container, network or startup dependency is required. |
| Local observability | Opt into a Compose override and a private network. One Collector combines agent and gateway duties on the developer machine. Run single instances of Prometheus, Tempo, Loki and Grafana with short retention. |
| Distributed verification | Use the [12G fixtures](12g-operations-verification.md) with one agent per simulated host and a separate ingestion gateway. |
| Production target | Use [shared application hosts](12b-server-collector.md#deployment-unit) with one agent each. Start with one gateway on separate monitoring infrastructure. Size ingestion and storage independently and document the single gateway outage risk. |

The API Gateway routes business requests. The OpenTelemetry gateway processes telemetry. Neither service discovery nor readiness depends on monitoring. The default single-pair deployment can run without either gateway. Use [12B](12b-server-collector.md#deployment-unit) for the shared-host model throughout 12A–12G. These stages require only Docker Compose.

| Proposed path in monitoring | Purpose |
| --- | --- |
| `compose.yaml`, `.env.example` | Pin tested image versions, set resource limits, configure private networks, persistent volumes, health checks and secret mounts. |
| `collector/local.yaml`, `collector/agent.yaml`, `collector/gateway.yaml` | Pin Collector Contrib and validate the combined local, host agent and central gateway configurations separately. |
| `prometheus/prometheus.yml` | Scrape private metrics endpoints for the central collector, monitoring stack and designated infrastructure targets. |
| `tempo/tempo.yaml` | Receive traces over private OTLP and retain them for trace ID lookup. |
| `loki/loki.yaml` | Receive structured logs from the collector with a limited set of indexed labels. |
| `grafana/provisioning/`, `grafana/dashboards/` | Provision data sources, stable dashboard IDs, trace links and alert rules from version control. |
| `tests/`, `runbooks/` | Check ingestion and access, then document backup, restore, upgrades and loss of monitoring. |

## Wire the three pipelines

1. Receive OTLP over gRPC on private port `4317`. Use separate client identities for agents, verify server names and reject unauthorized senders. Reserve OTLP/HTTP on `4318` for a verified need. Keep the local and central listeners on distinct networks.
2. Apply memory limits, an attribute allowlist and batching. Bound retries, queue capacity and export time per destination. Count refused and dropped records. A blocked log backend must leave the metrics and trace paths usable.
3. Export cumulative metrics on a private endpoint scraped by Prometheus. Preserve instance identity in the final labels, including when scrape labels conflict. Check counter resets, stale series expiry and exporter memory as replicas churn.
4. Export spans to Tempo and structured logs to Loki over their private ingestion endpoints. Confirm the selected versions support the intended OTLP formats. Use the same environment and service fields in each store.
5. Connect Grafana to all three stores by internal DNS name. Resolve a trace ID from a log and query its metrics by service and time window. Keep the application out of the dashboard query path.

## Scaling the gateway

Keep one writer per metric stream. Before adding gateways, route updates for the same resource and series to one exporter and scrape each gateway once. Test reassignment, expiry and duplicate rates during failover. Randomly distributing successive counter updates across stateful exporters can inflate totals.

Scale trace and log forwarding separately when queue depth or sustained CPU indicates pressure. If [tail sampling](12d-distributed-tracing.md#sampling-and-trace-links) becomes necessary, route by trace ID before sampling. Measure the effect of losing a gateway.

## Access and retention

| Surface | Development proposal | Production policy |
| --- | --- | --- |
| Grafana | `http://127.0.0.1:3000` with a generated admin credential | Authenticated HTTPS through the operator network. Restrict log and trace access at the data source as well as the dashboard. |
| Prometheus | Optional loopback `127.0.0.1:9090` for debugging | Private access for Grafana and authorized operators. |
| Collectors, Tempo, Loki and self-metrics | Internal Compose network | Private endpoints with authenticated ingestion. No public gateway routes. |

Use these trial windows until [12G](12g-operations-verification.md#capacity-and-trace-completeness) measures storage cost and query performance.

| Environment | Traces | Logs | Metrics |
| --- | --- | --- | --- |
| Local | 6–24 hours | 1–3 days | 1–3 days |
| Initial production proposal | 3–7 days | 7–14 days | 30 days |

Set expiry, disk quotas, alerts and backup schedules. Test deletion with short-lived fixtures and verify restored data and access controls. Keep business receipts and audit retention independent. Revisit longer windows only with measured costs and approved access requirements.

Use Grafana's built-in alert routing initially. Evaluate Mimir if single-node Prometheus cannot meet measured ingestion, retention or availability needs. Consider object storage for Tempo and Loki as volume grows. Review backend redundancy and recovery targets before production.

## Bring-up and rollback

In a fresh monitoring checkout, supply generated secrets and create the private network. Validate with `docker compose config --quiet`, start with `docker compose up -d --wait`, then check each data source in Grafana. These commands target the proposed monitoring project. Keep application Compose independent. Roll back to the last compatible image and configuration set using preserved volumes and a tested backup if a storage format changed.

## Acceptance checks

- [ ] Start the default application stack with monitoring absent. Send synthetic counters, traces and JSON logs to the combined Collector and directly to the standalone gateway in separate runs. Confirm matching identities in Grafana. Verify host forwarding in 12B.
- [ ] Anonymous access, an untrusted agent and public requests to backend endpoints fail. A viewer cannot change provisioning or read restricted data.
- [ ] Restart the stack, restore a backup and verify stored samples, dashboard IDs and expiry behavior.
- [ ] Stop one backend and confirm bounded queues, visible drops and continued ingestion for the other two signals.

**Decisions for review** — Approve the deployment owner, DNS names, certificate rotation, storage budget, retention and recovery targets.

**Next phase** [12B · Per-server telemetry collection](12b-server-collector.md)
