# 13 · Integration testing and deployment

[All stages](../README.md) · [Previous](12g-operations-verification.md) · [Release review](../README.md#review-process)

**Goal** — Establish that the release survives failures, protects user data and meets an agreed workload. This review requires the contracts, provider tests, recovery behavior and operational controls from stages 01–12.

## Release artifacts and test environments

| Planned location | Deliverable |
| --- | --- |
| `internal/.../*_test.go` | Domain, authorization, retry, provider mapping and adapter contract tests |
| `tests/integration/` | Disposable PostgreSQL and RabbitMQ setup, migrations, concurrency and recovery fixtures |
| `tests/e2e/` | Gateway simulator, signed test principals, OneSignal fake and SMTP sink |
| `tests/load/` | Repeatable traffic profiles, measured limits and comparison reports |
| `Dockerfile` and deployment configuration | Minimal non-root image, runtime configuration, secret references, checks and resource limits |
| CI configuration and release checklist | Reproducible builds, test reports, migration approval, rollout and rollback instructions |

Keep local and CI fixtures isolated from the shared production database. Use synthetic addresses and fake providers by default. Require dedicated test credentials and consenting test recipients for provider smoke checks.

## Verification sequence

1. Build from a clean checkout. Check formatting, dependencies, static analysis, unit tests and the Go race detector on a supported runner. Run data-race tests against concurrent publishing, draining and delivery claims.
2. Upgrade a populated database snapshot with anonymized fixtures. Test backward compatibility with the previous application. Check restricted runtime grants and restore a backup in isolation.
3. Send a gateway request for both channels. Confirm a single receipt, one user-visible item, two delivery outcomes and an acknowledged gateway row. Verify mark-read and count queries as the correct user and another user.
4. Run failure tests at each transaction and network boundary using controlled disconnections and process termination. Inspect durable rows and provider call history after restart.
5. Run steady traffic, a burst, a hot recipient, a provider slowdown, a queue backlog and a rolling deployment. Compare one worker with multiple competing consumers using the same queue.
6. Record acceptance and delivery percentiles separately. Review operational dashboards, alerts, recovery evidence and outstanding risks before allowing live sends.

## Required failure matrix

| Injected fault | Evidence required |
| --- | --- |
| Gateway cannot persist its first request | Original caller retains retry responsibility. No phantom notification appears. |
| Go API unavailable, killed before commit or loses the commit result | Same-key retry eventually produces one receipt and one inbox item |
| Commit succeeds but HTTP reply disappears | Replay returns the original notification ID |
| Broker offline, unroutable publish or missing confirm | Durable outbox survives and republishing is safe |
| Duplicate job or worker crash after one successful channel | Completed channels stay complete. Unfinished work resumes. |
| Provider accepts before result persistence | Push reuses its key. SMTP follows the documented uncertainty policy. |
| Failed retry write, poison job or expired lease | No premature ACK. Recovery or quarantine is durable and observable. |
| One replica drains during peak traffic | Replacement serves requests and unfinished work remains recoverable |

## Capacity review

Agree on peak creates per second, inbox reads per second, channel mix, provider quotas, maximum acceptable backlog age, recovery time and acceptable data loss before the run. Separate target values from measured results.

Estimate planned sends per second as creates per second multiplied by average external channels per request and average attempts per channel. For example, 50 creates per second with 1.5 channels and 1.1 attempts imply 82.5 provider calls per second. This is an illustrative workload. Measure real worker throughput with the same provider mix.

Estimate `drain time in seconds = remaining sends / (sustainable sends per second − incoming sends per second)`. If capacity is at or below incoming load, the backlog cannot drain. Repeat with one slow provider and check both channels. Verify peak replica count times each pool limit fits the shared database allocation, including upgrade overlap.

## TODO before release — Stage 07B publisher throughput

- [x] Increase the default `PUBLISH_BATCH` from 10 to 50. Keep one publication in flight.
- [x] Recheck for due work immediately after full and partial successful batches. Keep idle polling, failure backoff and lease checks.
- [ ] **High priority for final verification.** Compare the updated publisher with the [12C baseline at 10 requests/s](../../../test.md#load-measurements) on a dedicated runner if load testing is needed. Pending events peaked at 149 with export disabled, 109 with the agent absent and 229 with export connected. Measure polling delays, broker confirms and database writes in each mode. Verify that the backlog stays stable and every accepted notification reconciles before increasing load.
- [ ] Reproduce the [Stage 07A baseline](../../../test.md#test-isolation-and-stage-07a--2026-12-25) on a dedicated host. At 10 requests per second for two minutes, 402 events were unresolved at 118 seconds and the backlog took another 68.5 seconds to drain after traffic stopped.
- [ ] Consider parallel publishing only if measurements show the sequential publisher still limits throughput. Check lease duration and database pool capacity.
- [ ] If needed, evaluate batched result writes and bounded asynchronous confirms. Preserve per-event lease checks, mandatory returns, confirm correlation and safe retries after disconnects.
- [ ] At final verification, run [load tests](../../../tests/load/tests.md) at 10, 50, 100 and 1,000 requests/s as needed. Record sustainable throughput, delivery percentiles, overloads, dropped iterations and drain time. Recheck crash recovery and failover after publisher changes.

## TODO before release — Stage 09 OneSignal push verification

- [ ] In Postman, send a [push-only notification](09-push.md) to a test recipient with no subscription. Verify HTTP 202, one inbox item and a terminal push rejection with no retry.
- [ ] Integrate the OneSignal SDK in the frontend. On a consenting test device, grant push permission and link the signed-in user with `OneSignal.login(recipient_id)`.
- [ ] Send a new push from Postman with the same recipient and a fresh `Idempotency-Key`. Confirm the device displays the generic preview and tapping it opens the correct inbox item.
- [ ] Unlink the device on logout. Sign in as a different user and verify a new push to the previous user does not reach that device.

## TODO before release — Stage 12B host monitoring

The [12B checks](12b-server-collector.md#rollout-and-acceptance-checks) used synthetic APIs on two Docker networks sharing one Linux VM. Run these checks on independent, isolated servers with the intended deployment configuration. Attach redacted results to the [12G release evidence](12g-operations-verification.md#release-evidence).

- [ ] Verify production ingress and firewall rules from outside the private network. Only approved workloads can send to their local agent and only enrolled agents can reach the gateway. Rotate certificates on both hops, reject retired credentials and rehearse rollback.
- [ ] After [12C](12c-service-instrumentation.md), run the notification service at the agreed peak load with telemetry off, enabled, disconnected and recovering. Compare latency, errors, backlog, CPU, memory, queue saturation and telemetry loss. Reconcile accepted notifications and confirm readiness and delivery continue during monitoring outages.
- [ ] Lose an application host, restore capacity and verify Envoy pairing, endpoint discovery, fresh process IDs and continuous history for surviving hosts. Confirm shared RabbitMQ and PostgreSQL metrics still have one owner.
- [ ] Compare database free space with the actual PostgreSQL volume or managed storage signal. Verify that low space and missing samples are distinguishable in Grafana.

## TODO before release — External gateway recovery

- [ ] Use the actual gateway in an isolated environment. Interrupt database access before the first gateway write and again after its outbox row commits. Verify the caller retries the first request and the gateway resumes the committed request after restart.
- [ ] Drop the HTTP response after the notification API commits. Verify the gateway retries with the original caller, key and payload, saves the same notification ID and closes its outbox row. Confirm one receipt and one inbox item.
- [ ] Use aged fixtures to verify the gateway stops replay after 30 days from first submission. Confirm matching receipt lookups still return the original ID.

## TODO before release — Live SMTP delivery

- [ ] Once the [Stage 10 relay](10-email.md) supports live delivery, send a unique test message through the intended relay using dedicated credentials and a consenting test recipient.
- [ ] Verify the sender, recipient, subject and body in the recipient’s mailbox. Link redacted evidence of relay acceptance and mailbox receipt. Mailtrap Sandbox capture alone cannot close this check.

## TODO before release — Production-scale recovery

- [ ] In an isolated environment, run the agreed peak traffic and replica count with simulated providers. Interrupt RabbitMQ and one provider in separate runs. Keep traffic flowing during recovery.
- [ ] Record peak backlog, oldest job age, retry rate and drain time. Compare results with the [capacity targets](#capacity-review). Verify [Stage 11](11-recovery.md) recovery limits hold under load, reconcile every accepted delivery and investigate duplicate submissions.

## Deployment and rollback

1. Deploy additive migrations once. Validate compatibility, credentials, queue declarations and backlog limits. Back up before risky data changes.
2. Deploy a small release cohort with providers initially restricted to test recipients. Keep old consumers compatible with new event versions. Enable real gateway traffic only after validating the committed receipt contract.
3. Expand gradually while watching acceptance errors, oldest pending work, delivery latency and provider rejection rates. Add replicas before removing old ones. Maintain bounded prefetch and provider quotas.
4. On regression, stop the rollout, pause unsafe senders, drain and restore the last compatible binary. Preserve receipts, outbox rows, attempts and queued jobs. Use a forward migration for data fixes when rollback would destroy accepted work.
5. Reconcile unresolved events after recovery. Verify restored service against agreed objectives and document any uncertain external submissions.

## Acceptance checks

- [ ] **Sustained-load testing.** Complete [Stage 07B](#todo-before-release--stage-07b-publisher-throughput) on a dedicated host. Demonstrate stable backlog at the agreed rate and run the 30-minute soak at 80% of measured sustainable throughput. Link latency, backlog and delivery reconciliation results.
- [ ] **Real-device push testing.** Complete [Stage 09](#todo-before-release--stage-09-onesignal-push-verification) on a subscribed device. Record receipt, generic preview, correct inbox navigation and account isolation after logout. A successful API response alone cannot close this check.
- [ ] Link [Stage 12B host monitoring](#todo-before-release--stage-12b-host-monitoring) evidence for access, certificate rotation, load, host loss and database storage.
- [ ] Link [external gateway recovery](#todo-before-release--external-gateway-recovery) results showing retry ownership, receipt identity and replay expiry.
- [ ] Link [live SMTP delivery](#todo-before-release--live-smtp-delivery) evidence from the relay and recipient mailbox.
- [ ] Link the [production-scale recovery](#todo-before-release--production-scale-recovery) report showing recovery within agreed limits and delivery reconciliation.
- [ ] CI, migration rehearsal, integration tests and the failure matrix pass with linked evidence.
- [ ] Review the [service-to-service mTLS checklist](04a-envoy-sidecar.md#service-to-service-mtls) for each deployed connection. Link identity checks, certificate rotation tests and rollback evidence.
- [ ] Load reports show agreed percentile latency, error budget, provider quota compliance, drain time and shared database headroom.
- [ ] Demonstrate backup restoration, rolling replacement and rollback without losing committed notifications or repeating completed channels.
- [ ] Owners approve the operational runbook, duplicate risks, release thresholds and remaining limitations.
- [ ] Review [Stage 12G evidence](12g-operations-verification.md#release-evidence) for trace completeness, data access, telemetry loss, alert routing, retention cost and bounded shutdown.

## Decisions for review

Select the deployment platform, availability targets, peak workload, rollback triggers and production redundancy. A single Go process, one broker node or one database host each leaves an availability risk. Document which failures the deployment actually tolerates.

[Return to the roadmap](../README.md)
