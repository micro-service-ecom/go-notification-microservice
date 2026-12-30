# 12B · Per-server telemetry collection

[All stages](../README.md) · [Stage 12](12-operations.md) · [Previous](12a-central-monitoring.md) · [Next](12c-service-instrumentation.md)

**Goal** — Give every application server a local OpenTelemetry Collector Contrib container. Distinguish a failing machine from a slow service replica and keep telemetry traffic off the user request path.

## Deployment unit

For 12A–12G, replace the [original placement example](12-operations.md#deployment-model) with shared Docker Compose hosts. Each API replica gets one Envoy. All services, replicas and workers on a monitored host share one local Collector. For example, 30 API replicas across six hosts need 30 Envoys and six agents. Host count depends on measured capacity.

```mermaid
flowchart TB
    GW[Future API Gateway or test router]
    GW --> N[Notification pool]
    GW --> O[Order pool]
    subgraph A[Host A]
        N1[Envoy + Notification 1] -.-> CA[Agent A]
        O1[Envoy + Order 1] -.-> CA
        W[Worker role when separated] -.-> CA
    end
    subgraph B[Host B]
        N2[Envoy + Notification 2] -.-> CB[Agent B]
        O2[Envoy + Order 2] -.-> CB
    end
    N --> N1
    N --> N2
    O --> O1
    O --> O2
    CA -.-> Central[Central OTel gateway]
    CB -.-> Central
```

Solid arrows show HTTP routing. Dotted arrows show telemetry. Both pools can live in one gateway. Order is illustrative. PostgreSQL and RabbitMQ are shared outside the replica pairs.

## Routing and scaling

- **Local development.** Keep the existing single pair. For multiple replicas use explicit Compose pairs or generated overrides with dedicated upstream aliases, matching certificate identities and distinct ingress endpoints. Scaling two services independently with a common upstream DNS name cannot guarantee pairing. Keep the Go listener private.
- **Across hosts.** Use Compose DNS within each host. Deployment automation maintains a list of reachable Envoy endpoints per service across hosts. The future API Gateway or a test router selects ready endpoints via `/health/ready`. Keep `/health/live` for responsiveness. Complete [cross-host transport checks](04a-envoy-sidecar.md#service-to-service-mtls) before forwarding credentials across machines.
- **Placement.** Spread critical replicas across hosts. Set CPU and memory limits, restart policies and spare capacity for host loss and rollout overlap. Automate replacement on surviving hosts and refresh the endpoint list. Compose alone cannot move workloads off a failed host.
- **Scaling.** Add replicas only to the busy service, then add hosts when resources run short. Retain combined Go processes initially. If contention warrants it, run API, publisher and worker roles from the same image with separate limits and database budgets. Background-only roles need no Envoy. Publishers claim leased rows and workers compete on the existing queue.
- **Shared infrastructure.** Use local PostgreSQL and RabbitMQ containers in development. Budget dedicated or managed database and broker resources for production. Spread quorum members across failure domains. Isolate heavy workers when measured contention affects other services.

Keep Docker Compose throughout these stages. A later scheduler can replace endpoint inventory and host placement while retaining the same image, environment settings, health checks, signal handling and OTLP endpoints.

## Host agent configuration

1. Use `collector/agent.yaml` in the [monitoring project](12a-central-monitoring.md). Deploy it once per host independently of application Compose projects. Validate the pinned build and isolate receivers and diagnostics from public ingress.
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
| `service.instance.id` | Generate a fresh UUID per process lifetime, including restarts and overlapping replacements. |
| `container.id` | Add from trusted runtime metadata when available. Omit if unknown. |
| `pmf.role` | Bounded deployment role such as `combined`, `api`, `publisher` or `worker`. |
| `host.id`, `host.name` | Deployment inventory ID and display name, independent of the container hostname |
| `deployment.environment.name`, `service.version` | Deployment environment and immutable build version |

Map environment, namespace, service, version, host and instance consistently across stores. Verify the final Prometheus series distinguish concurrent processes even on one host. Keep container IDs in metadata. Correlate Envoy with its assigned API through deployment inventory. Never derive identity from client headers. If a scheduler is adopted later, enrich records with available cluster, namespace, node, Pod UID and container metadata at collection time.

## Rollout and acceptance checks

Deploy to one isolated host first. Check the agent in Grafana, then introduce a second host with the same service name. Roll back agent configuration independently of the service. Retain compatible log checkpoints and queue files.

- [ ] Run two replicas and a second service on one host, then add another host. Verify one agent per host, correct Envoy pairing, distinct counters and continuity of host history after replacement.
- [ ] Compare host and container resource samples against a known load. Shared queue counts stay constant when a replica is added.
- [ ] Agent restart and log rotation preserve bounded collection without a duplicate log pipeline.
- [ ] Reject an invalid collector certificate. Disconnect central monitoring, saturate the queue and verify bounded resource use, observable loss and recovery.
- [ ] The service remains reachable with no Collector. Public requests cannot reach Collector ports. Scaling one service leaves other pools unchanged.

**Decisions for review** — Choose the endpoint inventory owner, restricted host access method, agent identity source and per-host resource budget.

**Next phase** [12C · Notification service instrumentation](12c-service-instrumentation.md)
