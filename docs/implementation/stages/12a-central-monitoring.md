# 12A · Central monitoring infrastructure

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12-operations.md) · [Next](12b-server-collector.md)

**Goal** — Stand up one monitoring system that can receive telemetry from the first notification server and later serve the whole fleet. Prove the data paths using synthetic signals before changing the application.

## Ownership and deployment

Keep the central stack in a proposed sibling repository called `monitoring`. The platform team owns deployment, storage and access. Each service team supplies signal definitions, dashboards and runbooks for review. Local development can use separate Compose projects on one machine. Production uses a private monitoring network independent of application servers.

| Proposed path in monitoring | Purpose |
| --- | --- |
| `compose.yaml`, `.env.example` | Pin tested image versions, set resource limits, configure private networks, persistent volumes, health checks and secret mounts. |
| `otel-collector/central.yaml` | Run OpenTelemetry Collector Contrib as the central receiver. Validate agents, filter attributes and route the three signal types. |
| `prometheus/prometheus.yml` | Scrape private metrics endpoints for the central collector, monitoring stack and designated infrastructure targets. |
| `tempo/tempo.yaml` | Receive traces over private OTLP and retain them for trace ID lookup. |
| `loki/loki.yaml` | Receive structured logs from the collector with a limited set of indexed labels. |
| `grafana/provisioning/`, `grafana/dashboards/` | Provision data sources, stable dashboard IDs, trace links and alert rules from version control. |
| `tests/`, `runbooks/` | Check ingestion and access, then document backup, restore, upgrades and loss of monitoring. |

## Wire the three pipelines

1. Receive OTLP over gRPC on private port `4317`. Use separate client identities for agents, verify server names and reject unauthorized senders. Reserve OTLP/HTTP on `4318` for a verified need. Keep the local and central listeners on distinct networks.
2. Apply memory limits, an attribute allowlist and batching. Bound retries, queue capacity and export time per destination. Count refused and dropped records. A blocked log backend must leave the metrics and trace paths usable.
3. For metrics, expose a private Prometheus exporter on the collector and have Prometheus scrape it. Preserve unique series per service instance. Test cumulative counters from multiple replicas, stale series expiry and counter resets before adding another collector gateway.
4. Export spans to Tempo and structured logs to Loki over their private ingestion endpoints. Confirm the selected versions support the intended OTLP formats. Use the same environment and service fields in each store.
5. Connect Grafana to all three stores by internal DNS name. Resolve a trace ID from a log and query its metrics by service and time window. Keep the application out of the dashboard query path.

## Access and retention

| Surface | Development proposal | Production policy |
| --- | --- | --- |
| Grafana | `http://127.0.0.1:3000` with a generated admin credential | Authenticated HTTPS through the operator network. Restrict log and trace access at the data source as well as the dashboard. |
| Prometheus | Optional loopback `127.0.0.1:9090` for debugging | Private access for Grafana and authorized operators. |
| Collectors, Tempo, Loki and self-metrics | Internal Compose network | Private endpoints with authenticated ingestion. No public gateway routes. |

Start with **30 days of traces, 30 days of logs and 90 days of metrics** as trial settings. Configure expiry in each backend, measure real disk use and test deletion with short-lived fixtures. Set disk alerts, quotas and a backup schedule. Verify that restore preserves dashboard configuration and access controls. A single central host is a development starting point with a shared failure risk.

Keep the initial stack small. Evaluate Mimir for longer or larger metric workloads, S3-compatible storage for Tempo and Loki, and Alertmanager for additional alert routing only after measuring the need. Review backend redundancy and recovery targets before production.

## Bring-up and rollback

In a fresh monitoring checkout, supply generated secrets and create the private network. Validate with `docker compose config --quiet`, start with `docker compose up -d --wait`, then check each data source in Grafana. These commands target the proposed monitoring project. Keep application Compose independent. Roll back to the last compatible image and configuration set using preserved volumes and a tested backup if a storage format changed.

## Acceptance checks

- [ ] A synthetic service counter, trace and JSON log appear in Grafana with matching identity fields after a clean start.
- [ ] Anonymous access, an untrusted agent and public requests to backend endpoints fail. A viewer cannot change provisioning or read restricted data.
- [ ] Restart the stack, restore a backup and verify stored samples, dashboard IDs and expiry behavior.
- [ ] Stop one backend and confirm bounded queues, visible drops and continued ingestion for the other two signals.

**Decisions for review** — Approve the deployment owner, DNS names, certificate rotation, storage budget, retention and recovery targets.

**Next phase** [12B · Per-server telemetry collection](12b-server-collector.md)
