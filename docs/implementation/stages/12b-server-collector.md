# 12B · Per-server telemetry collection

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12a-central-monitoring.md) · [Next](12c-service-instrumentation.md)

**Goal** — Give every application server a local OpenTelemetry Collector Contrib container. Distinguish a failing machine from a slow service replica and keep telemetry traffic off the user request path.

## Deployment unit

Each application host runs one service replica, one Envoy sidecar and one local collector. Run the same versioned agent configuration on every host with deployment-specific identity and credentials. Keep PostgreSQL, RabbitMQ and central monitoring outside the application replica count.

| Placement | Receives | Sends |
| --- | --- | --- |
| Service load balancer | Requests for one service | Each request to one ready Envoy replica |
| Envoy | Gateway or approved service traffic | Authenticated requests to the local API over mTLS, plus telemetry to the local agent |
| Local agent | App and Envoy telemetry, host measurements and selected container logs | Batches to the [central collector](12a-central-monitoring.md) over authenticated OTLP |
| Shared infrastructure collector | Database and broker measurements | One authoritative series per monitored target |

Ten services with three replicas each require 30 application servers, 30 Envoys, 30 local agents and ten logical load balancers. Load balancers route API traffic. Competing workers across notification replicas consume the same RabbitMQ queue.

## Proposed agent repository

1. Create `otel-agent/compose.yaml` and `otel-agent/config.yaml` in a separate deployment project. Pin the collector build and validate its receivers, processors, extensions and exporters. Attach it to a private host-local network shared with the app and Envoy.
2. Document the network alias, central destination, host identity, environment, certificate paths, resource limits and queue budget in `.env.example`. Keep credentials in runtime mounts. In local multi-host tests use separate networks and unique simulated host IDs.
3. Bind the local OTLP receiver to the private network. The Go container uses the agent DNS name, for example `otel-agent:4317`. Loopback inside the Go container reaches only that container. Keep diagnostic endpoints operator-only.
4. Collect host CPU, memory, disk space, disk I/O and network traffic from explicitly mounted read-only host paths. Verify measurements against the host. A Docker Desktop VM represents the Linux VM. Record the actual platform being measured.
5. Collect container CPU, memory, restarts and limits from a restricted runtime metrics source. Evaluate cAdvisor if needed. Avoid mounting an unrestricted Docker socket. Tail only approved structured app and Envoy logs, checkpoint offsets, handle rotation and exclude the agent's export loop.
6. Assign RabbitMQ queue metrics and PostgreSQL server metrics to one designated collector or scrape job per target. Check queue depth, unacknowledged jobs, redeliveries, consumers, database locks and free storage. Use a restricted monitoring role or a PostgreSQL exporter if needed. Keep application pool measurements per replica.
7. Apply source identity checks, redaction, batching and bounded retries. Cap memory and disk queues. Export agent queue occupancy, refused records, drops and last successful export to the monitoring system. Make local diagnostics available during a central outage.

## Identity contract

| Field | Proposed value or source |
| --- | --- |
| `service.namespace` | `pmf` for application services |
| `service.name` | Stable workload name such as `notification-service`. Preserve separate Envoy and collector identities. |
| `service.instance.id` | Unique running instance ID. Keep old and new processes distinct during replacement. |
| `host.id`, `host.name` | Deployment inventory ID and display name, independent of the container hostname |
| `deployment.environment.name`, `service.version` | Deployment environment and immutable build version |

Map resource fields consistently to backend names. Keep instance identity on per-process series and host identity on machine metrics. Restrict high-churn dimensions to the queries that need them. Never accept identity labels from public request headers.

## Rollout and acceptance checks

Deploy to one isolated host first. Check the agent in Grafana, then introduce a second host with the same service name. Roll back agent configuration independently of the service. Retain compatible log checkpoints and queue files.

- [ ] Two replicas appear under one service and two distinct hosts. Replacing a replica preserves host history.
- [ ] Compare host and container resource samples against a known load. Shared queue counts stay constant when a replica is added.
- [ ] Agent restart and log rotation preserve bounded collection without a duplicate log pipeline.
- [ ] Reject an invalid collector certificate. Disconnect central monitoring, saturate the queue and verify bounded resource use, observable loss and recovery.
- [ ] The service remains reachable with no collector. The gateway cannot reach collector ports.

**Decisions for review** — Choose the production runtime, restricted host access method, agent identity source and per-host resource budget.

**Next phase** [12C · Notification service instrumentation](12c-service-instrumentation.md)
