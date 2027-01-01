# Notification Service test results

## Stage 07B publisher polling · 2027-01-01

- PASS. The [publisher tests](internal/worker/publisher_test.go) and [batch configuration tests](internal/config/jobs_test.go) passed 20 consecutive runs. The default is 50 events per claim and explicit overrides still apply. With a simulated clock, a full batch of 50 and a partial batch of one completed without a polling delay. Empty and failed claims each waited one second.
- PASS. The publisher stopped claiming when the broker closed. With insufficient lease time after the first confirmation, the second event returned to pending and the publisher selected the normal poll delay. The [health tests](internal/worker/operations_test.go) verified recovery from a failed claim and idle reporting on an empty claim.
- PASS. Uncached unit and architecture tests and `go vet -tags=integration,resilience ./...` passed.
- PASS. The database isolation decoy completed in 21.931s. The remaining PostgreSQL and RabbitMQ integration suite passed in 227.600s, including `TestPublisherWorkers`.
- PASS. A fresh isolation decoy passed in 11.328s. The [Linux race build](tests/race.Dockerfile) ran `go test -p 2 -race -count=1 ./...` with networking disabled. All 25 packages with tests passed without a race report.
- PASS. Six isolated [resilience tests](tests/integration/postgres/resilience_test.go) passed in 506.439s with the new default batch of 50. The fixtures used fake providers, a 200ms idle poll interval and shortened leases. Race detection ran separately from the Docker integration scenarios.
  - All 16 [crash scenarios](tests/integration/postgres/crash_test.go) recovered, including a mid-batch kill and database outages during publication and consumption. The provider ledger matched the expected retries. No duplicate retry events were found.
  - All eight [replica replacements and four component restart checks](tests/integration/postgres/operations_test.go) passed. Seven normal exits took 2.305–2.376s. The deliberately stalled replica exited with the expected status 1 in 7.296s.
  - Three API replicas handled two successive replica losses and rolling restarts. Twelve concurrent requests using the same key produced one receipt. The [three-node RabbitMQ test](tests/integration/postgres/quorum_test.go) verified follower loss, leader loss and recovery after losing quorum.
  - After broker outages of 60s and 5s, the cumulative receipt count reached 279 and 303 respectively. Recovery took 36.070s and 16.880s from the start of each broker restart. No unresolved events, unfinished attempts or unexpected provider submissions remained.
- Parallel publishing and throughput tests were deferred. The [12C load results](#load-measurements) below predate this change.

## Stage 12C instrumentation · 2027-01-01

Windows, Go 1.27.4, OpenTelemetry Go 1.48.0 and Docker Desktop with Linux containers. All application traffic used disposable fixtures and fake providers. See [how to reproduce](docs/testing.md#stage-12c-instrumentation).

- PASS. Module verification, build, uncached unit and architecture tests, and `go vet -tags=integration,resilience ./...`. Twenty consecutive runs of the in-memory telemetry tests passed. The [worker test](internal/worker/telemetry_test.go) also passed 20 times with a stalled exporter and a full queue. A failed retry commit received no ACK. After a successful commit the worker scheduled the expected two-second delay and acknowledged once without waiting for export. Coverage includes a blocked sink, saturated span queue, redaction, units, HTTP deadlines, panic recovery, provider validation, SQL error classification and ACK ordering.
- PASS. The Windows toolchain lacked cgo. The [Linux race build](tests/race.Dockerfile) passed with networking disabled during the tests. Compose validation used generated values and confirmed default export off, three API networks when enabled, and the 45s grace period.
- PASS. The final isolation decoy passed in 11.277s. The remaining isolated PostgreSQL and RabbitMQ integration suite passed in 194.004s. The telemetry fixture verified commit, replay, conflict, future retry exclusion, expired leases and failed sample handling.
- PASS. All ten resilience tests passed together in 1,282.003s. These covered 16 crash boundaries, storage and queue capacity, two-replica telemetry, rolling replacement, component restart, quorum and replica failover, broker outages and the Envoy smoke profile. Seven normal exits took 2.317–5.947s. The deliberately stalled process exited with status 1 in 7.321s using the short test budget.
- PASS. The two-replica test verified Go and Python OTLP traffic, JSON log ingestion, distinct process series, Loki-to-Tempo trace IDs and matching database spans through Grafana's API. The 216.54s rerun verified four successful ACKs, two process gauges for one shared quarantine row, processing during an agent outage and a fresh correlated log and trace after recovery. The first fixture attempts exposed a network ID versus name mismatch and missing Windows plugin discovery variables. Both were corrected.
- PASS. The final link check verified 27 local references and anchors across the 12C stage, test instructions, agent runbook and the two 12C reports.

### Load measurements

Five requests/s for 30s passed in all three modes. The isolated monitoring stack initially timed out while other Docker work was running. Its separate rerun passed. The first 10/s enabled run failed with 11 transport errors, 16 overloads and 59 dropped iterations. The observed receipt count differed from client successes. This run cannot establish end-to-end reconciliation. Host contention varied, so the latency differences do not isolate SDK overhead.

Each row shows a successful run. The 5/s runs lasted 30s and 10/s runs lasted 120s. HTTP and delivery latencies are p50 / p95 / p99. The CPU column is the mean of application container samples. Memory and unresolved event counts are sampled peaks. The first two smoke profiles overlapped other Docker work. The three baseline reruns ran serially. None of these seven successful runs reported transport errors, ID mismatches, overloads or dropped iterations.

| Target | Export mode | New | Replays | HTTP ms | Delivery s | CPU | MiB | Backlog | Drain |
| --- | --- | ---: | ---: | --- | --- | ---: | ---: | ---: | ---: |
| 5/s | Disabled | 151 | 4 | 60.18 / 2677.57 / 3738.30 | 3.91 / 6.03 / 6.34 | 7.7% | 12.67 | 24 | 1.04s |
| 5/s | Agent absent | 151 | 4 | 20.66 / 78.03 / 623.15 | 0.75 / 1.75 / 2.34 | 8.7% | 13.55 | 5 | 26ms |
| 5/s | Connected | 150 | 3 | 17.45 / 32.68 / 73.96 | 0.71 / 1.16 / 1.35 | 11.3% | 15.64 | 5 | 33ms |
| 10/s | Disabled | 1201 | 25 | 18.45 / 46.84 / 242.62 | 11.88 / 17.89 / 18.70 | 13.1% | 12.89 | 149 | 15.46s |
| 10/s | Agent absent | 1200 | 24 | 17.67 / 27.24 / 38.80 | 7.06 / 12.41 / 13.06 | 18.8% | 15.01 | 109 | 7.36s |
| 10/s | Connected | 1201 | 25 | 14.25 / 122.33 / 188.28 | 13.19 / 33.62 / 34.96 | 17.2% | 20.64 | 229 | 29.60s |
| 4/s soak | Connected | 7201 | 145 | 11.08 / 24.53 / 117.93 | 0.65 / 1.11 / 2.06 | 8.8% | 19.36 | 14 | 67ms |

The connected 10/s rerun matched 1,202 receipts and 1,684 provider calls including warmup. Backlog increased at 10/s with export both enabled and disabled. The 50/s, 200/s and 1,000/s profiles were gated on a stable backlog. The publisher used in these runs handled at most one batch of ten per polling cycle, which included a one-second wait plus confirmation and persistence time. These results do not certify production capacity.

**30-minute soak passed.** With the agent connected, `-Profile load -Telemetry on -Workload soak -SustainableRate 5` offered 4/s, using the successful 5/s smoke as a conservative reference. The test sent 7,346 requests. Telemetry matched 7,202 receipts and 10,084 fake provider calls including warmup. There were no unexpected submissions in the provider ledger, no ID mismatches, no HTTP overloads, no dropped iterations and no unresolved obligations after drain. The 346 resource samples averaged 2.43 unresolved events. Grafana returned live request logs and span export counts. The service reported zero failed span exports and zero stdout queue drops. This count does not prove that every span arrived at the backend.

## Stage 12B release checklist · 2027-01-01

- PASS. The uncached unit suite passed with `go test -p 1 -count=1 ./...`. The database isolation check passed in 14.139 s. The remaining PostgreSQL and RabbitMQ integration suite passed in 180.406 s with `-skip '^TestDatabaseIsolation$'`.
- PASS. Verified the four links for the [Stage 12B release checklist](docs/implementation/stages/13-release.md#todo-before-release--stage-12b-host-monitoring). The monitoring simulation used synthetic APIs on a single Linux VM. Independent servers, production access controls, certificate rotation, service load and database storage remain open release checks.

## Stage 12 verification rerun · 2026-12-30

All checks interrupted on December 29 have now passed. The previously successful resilience cases were retained from that run.

- Verified the full IDs and ownership labels of five stopped test containers and two networks left after Docker stopped. Removed those fixtures and their anonymous volumes. The database isolation check passed in 14.323 s before the new infrastructure tests.
- PASS. `TestBrokerOutage` and `TestResilienceSmoke` passed together in 217.113 s. After the 60s and 5s broker outages, cumulative receipt counts reached 257 and 279 in 45.994 s and 18.996 s after restart. The fake provider ledger showed no duplicate submissions. The Envoy inbox check also passed.
- PASS. The remaining PostgreSQL and RabbitMQ integration suite passed in 210.180 s with `-skip '^TestDatabaseIsolation$'`. Docker reported zero containers and networks labelled `pmf.test.run` after cleanup.
- PASS. The first Linux race run detected a concurrent read of the captured log in [TestIndependentRestartAndCooldown](internal/supervisor/supervisor_test.go). The assertion now reads the buffer after all test goroutines exit. The full `go test -race -count=1 ./...` suite and 50 additional supervisor runs under the race detector passed in Linux with networking disabled. Native Windows `go test -count=1 ./...` and supervisor vet also passed.

## Stage 12 replica operations · 2026-12-29

- PASS. Module verification, build, static checks with the standard, integration and resilience tags, and the uncached Go suite. [Readiness tests](internal/health/service_test.go) cover 100 concurrent callers, cancellation, positive and negative expiry and blocked dependencies. [Supervisor tests](internal/supervisor/supervisor_test.go) cover panic redaction, unexpected returns, backoff, cooldown, stalled and stuck loops.
- PASS. [Shutdown timing tests](internal/bootstrap/shutdown_test.go) verified early completion, forced cancellation at 37s and return by 40s with a stuck worker or pool. Initial runs exposed a repeated listener close and a simulated-clock wait on a blocked pool close. Cleanup now starts once and signals completion independently. The corrected timing test passed 20 consecutive runs.
- PASS. `TestDatabaseIsolation` ran first in 11.986 s. The remaining PostgreSQL and RabbitMQ integration tests passed in 266.266 s. A focused `TestPublisherWorkers` rerun passed in 44.949 s with checks for pending and resolved events during drain.
- PASS. [Rolling replacement tests](tests/integration/postgres/operations_test.go) exercised two isolated replicas with fake providers. The final operations profile passed in 166.210 s. Seven clean exits took 2.484–3.850 s. The deliberately blocked delivery exited with status 1 in 7.680 s as measured through Docker using a shortened 7s process budget. The other replica continued serving. The provider ledger showed no duplicate submissions.
- PASS. Independent worker and publisher panics and stalls triggered replacements. The blocked runs logged stalled and stuck before release, without an overlapping generation. Readiness stayed at 200. Bootstrap, application, health, supervisor and worker packages each passed 20 consecutive runs.
- PASS. The production API image built. Compose validation used dummy credentials and verified 45s default grace and a 55s override. The offline browser walkthrough passed. The guide, README and testing document check verified 195 links and anchors. The 32 monitoring checks in 12A–12G remain open.
- PARTIAL. `./scripts/test-resilience.ps1 -Profile all -Workload smoke` passed all 16 crash boundaries, queue and storage capacity, rolling replacement, component restart, quorum failover, replica failover and smoke load. The load run recorded 155 requests, 151 accepted and four replays with zero transport errors, server errors or ID mismatches.
- INTERRUPTED. The broker-outage test timed out waiting for resolution. The subsequent smoke test and an additional integration rerun failed while Docker Desktop was unavailable. The host drive ran low on space and the isolated race build reported a read-only filesystem before tests started. Docker could not verify ownership for all fixture cleanup. See the [verification rerun](#stage-12-verification-rerun--2026-12-30) for follow-up results.

## Stage 12 planning review · 2026-12-29

- PASS. Checked 130 local Markdown links and anchors across the implementation roadmap, [Stage 12](docs/implementation/stages/12-operations.md), its seven phase guides and Stage 13. Verified the previous and next links through 12A–12G.
- PASS. `go test -count=1 ./...` covered the existing unit and architecture suites.
- PASS. The disposable database isolation check passed in 28.510 s. The remaining isolated PostgreSQL and RabbitMQ integration suite passed in 240.797 s using the [baseline commands](docs/implementation/stages/12g-operations-verification.md#existing-baseline).
- This review covers the plans and existing service behavior. All 32 phase checks remain open pending implementation of the monitoring stack and service changes.

## Stage 11 recovery | 2026-12-29

- PASS. `go test -count=1 ./...`, `go vet -tags=integration ./...` and `go build ./...`. Unit coverage includes retry delay bounds, the earlier push deadline, uncertain SMTP policy, CLI validation, environment overrides and quarantine storage failures.
- PASS. The disposable database isolation check ran first. The isolation and migration checks passed together in 162.809 s, including rollback and restore. The remaining PostgreSQL and RabbitMQ integration suite passed in 267.942 s with `-skip '^TestDatabaseIsolation$'`.
- PASS. The final focused run covered the publisher, broker dead letters and provider pacing. The new rollback test initially used an invalid fixture key. After correcting the key, `TestRecovery` passed in 16.421 s, including the forced retry insert failure, live publication lease, expired retries, operator grants and duplicate actions.
- PASS. `TestBrokerOutage` ran with isolated Docker resources and simulated providers in 208.283 s. After outages of 60 s and 5 s, the cumulative receipt counts reached 239 and 261 in 55.77 s and 33.69 s after restart. Both channels completed with no duplicate provider submissions.
- PASS. A Compose configuration check with dummy values verified the recovery override and isolated operator credentials. The Docker tools image built successfully.
- The external gateway and live providers were outside this verification. Keep the 30-day gateway window in the gateway configuration.

## Technical design verification · 2026-12-28

- PASS. Unit and architecture tests passed with `go test -p 1 -count=1 ./...` after a retry with Go build cache access.
- PASS. `TestDatabaseIsolation` passed in 17.540 s. The remaining PostgreSQL and RabbitMQ integration suite passed in 260.660 s on disposable infrastructure.
- PASS. The [technical design](docs/technical-design.md) sequence diagram rendered in light and dark themes using VS Code's bundled Mermaid renderer.

## GitHub Actions CI · 2026-12-28

- PASS locally. Actionlint v1.7.9 validated the [workflow](.github/workflows/ci.yml). Module verification, integration-tagged vet, unit and architecture tests, Go build and Docker build passed.
- PASS. `TestDatabaseIsolation` passed in 22.141 s. The remaining PostgreSQL and RabbitMQ integration tests passed in 343.365 s. The workflow runs the isolation check first and excludes it from the second command.

## Runtime configuration and publication limits · 2026-12-28

- PASS. Module verification, build, tagged vet and notification unit and architecture coverage took 89.72 s. Go reported 309 passed tests and subtests, 0 failed and 0 skipped, with 60.3% statement coverage. These counts exclude integration and sidecar runs.
- PASS. [Configuration tests](internal/config/runtime_test.go) cover environment precedence, empty settings, explicit false and zero, overrides, inheritance, retry delays, bad input and quoted secrets. The example documents 104 distinct keys. Compose passed through all 87 synthetic values checked. Remaining fields include native URLs, deployment parameters and credentials. A separate check confirmed the service keeps the provider credentials out of other containers.
- PASS. Database isolation decoy (19.179 s), isolated integration suite (340.278 s), and focused [publication accounting, channel pacing and worker checks](tests/integration/postgres/providers_test.go) (134.458 s). Stale claims and duplicate reservations were rejected. Held publications survived until rollback to version 6 returned them to pending.
- PASS. Both modules passed Linux race tests on a fresh snapshot. An earlier race build overlapped a source change and failed to compile. The sidecar build, isolated two-consumer authentication and restart suite and offline browser simulation passed.
- PASS. The 30 s smoke profile accepted 151 first requests and four replays with zero unexpected responses, overloads, ID mismatches or dropped iterations. HTTP p95 was 62.34 ms versus 1,414 ms in the earlier smoke run. Host workloads differed, so this is not a controlled speed comparison.
- The first 10/s baseline attempt timed out during warm-up alongside other Docker suites. Cleanup returned an error for one container. A subsequent exact-ID check confirmed that container no longer existed.
- PASS on rerun. The 10/s baseline accepted 1,200 new notifications and 24 replays with zero unexpected responses, overloads, ID mismatches or dropped iterations. HTTP p95 was 33.70 ms. Delivery p50/p95/p99 was 12.30/21.04/23.16 s. At 116 s there were 165 unresolved events. The queue drained in 17.86 s after load, compared with 68.52 s in the previous baseline. The earlier run had a different workload on the host. Sustained 10/s capacity remains unproven.
- PASS after rerun. Seven of eight resilience scenarios passed on the initial run (1,184.038 s). Replica failover failed during concurrent testing. The filtered log did not identify the exact cause. A fresh sequential baseline (183.77 s) and replica failover (55.74 s) passed without changing the test thresholds. Crash boundaries, both capacity tests, load, quorum failover, replica failover, broker outage and the Envoy smoke test have all passed.
- Live OneSignal and Mailtrap submissions were excluded. Higher load, stress and soak profiles need a dedicated test host and a measured sustainable rate. No developer database migrations were run.

## Stages 09 and 10 · OneSignal and Mailtrap Sandbox · 2026-12-28

- PASS. Go build, vet with integration and resilience tags, all unit and architecture tests, and Compose validation with placeholder credentials.
- PASS. [Provider configuration](internal/config/providers_test.go) rejects mixed modes, missing credentials, unsafe SMTP settings and invalid limits. [OneSignal tests](internal/delivery/onesignal/client_test.go) cover single-user targeting, generic previews, lost responses, duplicate keys, timeout, invalid targets, authentication, throttling, malformed replies and expired keys.
- PASS. [SMTP tests](internal/delivery/smtp/client_test.go) use a local STARTTLS server. Cases include untrusted certificates, missing TLS, authentication failure, 4xx and 5xx replies, a lost final response, disconnection after acceptance, header injection, dot-stuffing, long Unicode subjects and stable message identity.
- PASS. Database isolation decoy (11.648 s), PostgreSQL and RabbitMQ integration suite (196.072 s), then [provider pacing](tests/integration/postgres/providers_test.go) and worker rerun (53.320 s). Verified migration 6 and rollback, shared cooldowns, deferred work without consuming attempts, reservation priority, independent outcomes and stable retry identity.
- PASS. Resilience smoke, crash boundaries and queue capacity (223.367 s) on disposable infrastructure with simulated providers.
- PASS. Storage capacity, broker outage, replica failover, quorum failover and the 30-second smoke workload (364.323 s combined). The load test used simulated providers.
- Pending manual verification. No live provider credentials or devices were used. Follow the [development instructions](README.md#onesignal-and-mailtrap-sandbox) for a real OneSignal push and a Mailtrap Sandbox capture.

## Stage 08 · Persistent inbox · 2026-12-28

- PASS. Go 1.27.4 module verification, build, vet with integration and resilience tags, unit and architecture tests, Linux unit race checks and Compose configuration validation.
- PASS. [Metadata](internal/notification/domain/metadata_test.go), [receipt replay and cursors](internal/notification/application/inbox_test.go), [cursor key configuration](internal/config/tests/cursor_test.go) and [HTTP contract](internal/transport/http/tests/inbox_test.go). Two application instances sharing a key could continue the same page sequence. A changed key, owner, filter or cursor failed validation.
- PASS. Database isolation decoy (39.235 s) followed by the disposable PostgreSQL and RabbitMQ integration suite (340.522 s). The [inbox fixture](tests/integration/postgres/inbox_test.go) verified owner isolation, equal timestamps, concurrent reads, failed bulk update rollback, cutoff retries, unavailable storage and pending deliveries without providers.
- PASS. [Envoy smoke](tests/integration/postgres/resilience_test.go) (91.203 s) created ten entries and exercised all four routes with a signed user token. Marking one item read and applying the page cutoff updated nine more and left zero unread.
- PASS. The sibling sidecar's two-service Compose suite ran without RabbitMQ. It verified JWT and mTLS handling, foreign item protection, rejected query overrides, production-mode inbox access and POST replay after restart. The Go verifier took 21.300 s.

### Inbox query plans

The focused Stage 02 and 08 rerun passed in 209.164 s. [PostgreSQL 17 plans](tests/integration/postgres/plans_test.go) used 100,000 synthetic notifications with 30,000 entries and 300 unread for one recipient. These are individual local SQL execution times. HTTP and connection-pool latency are excluded.

| Operation | Index | Time |
| --- | --- | --- |
| First 21 rows | `idx_notifications_recipient_created` | 0.421 ms |
| Next 21 unread after a timestamp and UUID | `idx_notifications_recipient_unread` | 1.588 ms |
| Count unread | `idx_notifications_recipient_unread` | 3.166 ms |
| Mark 300 unread rows read | `idx_notifications_recipient_unread` | 23.853 ms |

## Test isolation and Stage 07A · 2026-12-25

PASS. Linux unit race checks in a disposable Go Alpine container with read-only source mounts. These checks exclude the Docker integration suites.

### Isolation and resilience

- PASS. Unit and architecture tests, vet with both test tags, and the disposable PostgreSQL/RabbitMQ integration suite (283.457 s). The decoy received no connections. An unrelated fixture and an incorrect port were rejected. The sibling sidecar harness passed the two-consumer Compose suite with its own credentials and database.
- PASS. All 16 checkpoint cases passed across the initial run and a focused rerun. The first quarantine run used a stale host port after broker restart. The harness now resolves current ports by verified container ID. The rerun covered mid-batch restart, quarantine and both database interruption cases.
- PASS. Capacity checks forced queue rejection and storage refusal. Twelve concurrent same-key requests across three replicas produced one receipt. The service recovered after losing one and then two replicas, and completed a rolling restart. Three RabbitMQ nodes survived follower and leader loss and resumed after losing and restoring quorum.
- PASS on rerun. A concurrent run with a shortened database deadline saw a 503 during the broker outage. With the normal 5 s database timeout, the 60 s outage recovered 233 cumulative receipts in 45.51 s. The second 5 s outage recovered 256 cumulative receipts in 22.96 s. No HTTP retry was logged on this rerun. These fault tests use shorter leases and a faster publisher poll than the load tests.

### k6 results

Windows Docker Desktop, Linux containers, 16 CPUs and about 7.2 GiB Docker memory. One instrumented service, four fake workers, normal publisher settings and real Envoy. Some runs overlapped other test suites. Timings include contention and test instrumentation. The delivery percentile query includes the warmup delivery.

| Target and duration | Accepted / replays | HTTP 503 on first request | Dropped iterations | HTTP p50 / p95 / p99 (ms) | Delivery p50 / p95 / p99 (s) | Drain (s) |
|---|---:|---:|---:|---|---|---:|
| 5/s for 30 s | 150 / 3 | 0 | 0 | 125 / 1414 / 1794 | 10.95 / 12.53 / 13.16 | 9.98 |
| 10/s for 120 s | 1200 / 24 | 0 | 0 | 30 / 1166 / 1997 | 32.94 / 66.56 / 68.51 | 68.52 |
| 50/s for 8 s | 400 / 8 | 0 | 0 | 14 / 35 / 48 | 22.71 / 52.81 / 53.93 | 50.85 |
| 200/s for 5 s, first measured burst | 621 / 15 | 331 | 49 | 200 / 950 / 1073 | 48.93 / 105.67 / 108.45 | 103.38 |
| 200/s for 5 s, final burst | 907 / 19 | 60 | 34 | 19 / 1124 / 1355 | 56.25 / 107.03 / 111.02 | 107.86 |

The final burst passed reconciliation. There were no ID mismatches, unexpected responses, unfinished attempts, quarantined events or messages left in either queue. The 503s and dropped iterations show that the offered load exceeded capacity. Peak sampled API memory was 15.5 MiB and peak sampled API CPU was 81.09%. A separate 10 s smoke check passed with queue depth and database connection sampling enabled.

The first measured 200/s burst failed one HTTP check. The summary lacked the exact cause. Committed receipts, notifications, final deliveries and fake calls reconciled. A second burst accepted 826 first requests and logged two replay overloads. API logs showed only 202 and 503 for POSTs. One replay was still unavailable after a 250 ms retry. That run timed out during drain across an extended host timing interruption. The final harness counts replay overload, ID mismatches, server and transport failures separately and uses 5 s and 10 s retry delays for duplicate checks. Initial 503 responses remain counted without retry.

At 10/s, 402 events remained unresolved in the last sample at 118 s. The publisher had marked 639 events published. The sampled API peak was about 13 MiB. Stable sustained capacity has not been established. The short bursts are not full-duration capacity tests. Full normal, high, ramp and soak workloads remain for a dedicated host. See [Stage 07A](docs/implementation/stages/07a-resilience.md) and the [load guide](tests/load/tests.md).

## Stages 06 and 07 · 2026-12-24

- PASS. Go unit and architecture tests, vet with integration tags and Docker Compose configuration validation. Linux race checks passed in Go 1.27.4 Alpine before the final worker readiness check and batch tests. Native Windows race testing requires CGO.
- PASS. The complete integration suite ran in 133.942 seconds with isolated PostgreSQL 17 and RabbitMQ 4. [TestPublisherWorkers](tests/integration/postgres/jobs_test.go) exercised HTTP acceptance, publisher reconnect, four consumers, email uncertainty and exhaustion with a two-attempt test limit, push deduplication, quarantine, expired ownership, dead-letter routing, message contents and a removed queue.
- PASS. [Batch tests](internal/worker/publisher_test.go) cover cancellation, confirm timeout and storage failure. [Confirm tests](internal/rabbitmq/jobs_test.go) cover a buffered return with positive confirmation, negative confirmation and sequence mismatch.
- Remaining staging checks include capacity and memory under sustained outage, forced process termination at each send boundary and replica failover. Real provider traffic stays disabled.

## Stage 05 validation responses · 2026-12-24

- PASS. [TestCreateErrorResponse](internal/transport/http/tests/create_test.go) verifies 20 cases with exact status, content type, code, message, request ID and optional field map. The configured size limit appears for streamed and known-length requests. Unsafe field names and internal errors remain redacted.
- PASS. Through the local Envoy listener on port 8001, an authorized POST without a key returned HTTP 400 and `The Idempotency-Key header is required.` A POST with just the email channel and a valid key returned HTTP 422 with five missing fields. PostgreSQL and RabbitMQ both reported up.
- PASS. The full PostgreSQL suite took 64.792 s. The focused Stage 05 rerun after separating JSON decoding took 24.364 s. Both Go modules passed unit and architecture checks, module verification, vet with integration tags and build.

## Stage 05 acceptance · 2026-12-24

Go 1.27.4. Both modules passed module verification, unit and architecture tests, vet, build and Linux race checks. The race run used a disposable Go Alpine container with GCC. Database integration ran separately on PostgreSQL 17.

| Check | Observed result |
| --- | --- |
| [Create handler](internal/transport/http/tests/create_test.go) and [domain rules](internal/notification/domain/notification_test.go) | PASS. Strict decoding, authorization boundary, validation errors, body and field limits, draining and redaction. |
| [Fingerprint](internal/notification/application/accept_test.go) and [mailbox](internal/mailbox/keys_test.go) | PASS. Replay equivalence, changes to each delivery field, version handling, key rotation and tamper rejection. |
| [Database acceptance](tests/integration/postgres/accept_test.go) | PASS. 100 simultaneous posts produced 64 initial 202s and 36 temporary 503s. All retries returned the same UUID. One receipt, one inbox entry, one event and two deliveries persisted. |
| Transaction and recovery | PASS. Failure after each insert, blocked reservation released by rollback, changed content, two callers, read-only database, capacity rejection and replay. A wrapper simulated an unknown commit result. Tests discarded or corrupted a committed HTTP response before retry. |
| Full PostgreSQL suite | PASS in 78.769 s including migrations, privileges and query plans. After adding read-only and response-loss checks the focused Stage 05 run passed in 8.559 s. |
| Sidecar 1.1.0 with two services | PASS. Started offline, recovered after database bootstrap without restarting Go, accepted both channels without RabbitMQ, restarted in production mode and returned the original ID. |

The gateway remains external. These checks use a simulated caller and local test credentials. No actual gateway lease, live provider delivery or forced host crash was tested.

## Historical Stage 04 results

Run on 2026-12-23 using Go 1.27.4. Unit run elapsed 41.5s. 105 leaf cases or harness checks passed. Elapsed times are in seconds. [Test commands and prerequisites](docs/testing.md).

See the [interactive simulator verification](#interactive-flow-simulator) for the browser results.

## Request walkthrough verification

On 2026-12-24, the Notification Service passed `go test -p 1 -count=1 ./...` and `go test -p 1 -count=1 -tags=integration ./tests/integration/postgres/...` with Go 1.27.4. The timings in the original results table below are from 2026-12-23.

The [32-step walkthrough](docs/request-walkthrough.md) was checked against the local Stage 04 development stack. Each POST used a fresh request ID. The matching access logs showed where each request stopped.

| Case | Request to `POST /api/v1/notifications` | Observed HTTP response | Matching logs |
| --- | --- | --- | --- |
| WALK-01 | [PowerShell example](docs/request-walkthrough.md#send-one-request) with the allowed service | PASS · 202 with `Demo: notification accepted` and the original request ID | Envoy and Go |
| WALK-02 | Omit Authorization | PASS · 401 | Envoy only |
| WALK-03 | Send `Bearer abc.def.ghi` | PASS · 401 | Envoy only |
| WALK-04 | Use a valid user token for the POST | PASS · 403 | Envoy and Go |
| WALK-05 | Supply `caller_id` in JSON with an authorized service token | PASS · 400 | Envoy and Go |

The documentation check passed for the step sequence, 163 project links and anchors, Markdown table structure, code fences and JSON examples. The live POST checks exercise the static handler. Database acceptance remains planned for Stage 05.

## Results

| Case ID | Suite | Case and source | Expected | Observed | Seconds | Rerun from repository root |
| --- | --- | --- | --- | --- | ---: | --- |
| NS-8BE2A9FE | Go | [TestArguments](cmd/migrate/tests/main_test.go) | Accept supported migration operations and reject invalid arguments | PASS | 0.000 | `go test -count=1 -run '^TestArguments$' ./cmd/migrate/tests` |
| NS-40B4473A | Go | [TestCredentialErrors](cmd/migrate/tests/main_test.go) | Return safe migration errors | PASS | 0.000 | `go test -count=1 -run '^TestCredentialErrors$' ./cmd/migrate/tests` |
| NS-DCD13D2B | Go | [TestClientPorts/POSTGRES_PORT](internal/config/tests/config_test.go) | Reject invalid configured port | PASS | 0.000 | `go test -count=1 -run '^TestClientPorts$/^POSTGRES_PORT$' ./internal/config/tests` |
| NS-1C679A7D | Go | [TestClientPorts/RABBITMQ_MANAGEMENT_PORT](internal/config/tests/config_test.go) | Reject invalid configured port | PASS | 0.000 | `go test -count=1 -run '^TestClientPorts$/^RABBITMQ_MANAGEMENT_PORT$' ./internal/config/tests` |
| NS-60FE8CA3 | Go | [TestClientPorts/RABBITMQ_PORT](internal/config/tests/config_test.go) | Reject invalid configured port | PASS | 0.000 | `go test -count=1 -run '^TestClientPorts$/^RABBITMQ_PORT$' ./internal/config/tests` |
| NS-85B29B75 | Go | [TestDatabase/DATABASE_URL](internal/config/tests/database_test.go) | Reject invalid database settings | PASS | 0.000 | `go test -count=1 -run '^TestDatabase$/^DATABASE_URL$' ./internal/config/tests` |
| NS-ADDA5514 | Go | [TestDatabase/DB_MAX_CONNS](internal/config/tests/database_test.go) | Reject invalid database settings | PASS | 0.000 | `go test -count=1 -run '^TestDatabase$/^DB_MAX_CONNS$' ./internal/config/tests` |
| NS-7A31E755 | Go | [TestDatabase/DB_MIN_CONNS](internal/config/tests/database_test.go) | Reject invalid database settings | PASS | 0.000 | `go test -count=1 -run '^TestDatabase$/^DB_MIN_CONNS$' ./internal/config/tests` |
| NS-6D0772A8 | Go | [TestDatabase/DB_OPERATION_TIMEOUT](internal/config/tests/database_test.go) | Reject invalid database settings | PASS | 0.000 | `go test -count=1 -run '^TestDatabase$/^DB_OPERATION_TIMEOUT$' ./internal/config/tests` |
| NS-5ECEAC9E | Go | [TestHTTPConfiguration/APP_ENV](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^APP_ENV$' ./internal/config/tests` |
| NS-206A78B3 | Go | [TestHTTPConfiguration/HTTP_ADDR](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_ADDR$' ./internal/config/tests` |
| NS-F8663F77 | Go | [TestHTTPConfiguration/HTTP_IDLE_TIMEOUT](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_IDLE_TIMEOUT$' ./internal/config/tests` |
| NS-4B33C453 | Go | [TestHTTPConfiguration/HTTP_MAX_BODY_BYTES](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_MAX_BODY_BYTES$' ./internal/config/tests` |
| NS-8BE21BEF | Go | [TestHTTPConfiguration/HTTP_MAX_IN_FLIGHT](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_MAX_IN_FLIGHT$' ./internal/config/tests` |
| NS-A6E736B6 | Go | [TestHTTPConfiguration/HTTP_READ_TIMEOUT](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_READ_TIMEOUT$' ./internal/config/tests` |
| NS-1807C068 | Go | [TestHTTPConfiguration/HTTP_REQUEST_TIMEOUT](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_REQUEST_TIMEOUT$' ./internal/config/tests` |
| NS-CA198BC1 | Go | [TestHTTPConfiguration/HTTP_WRITE_TIMEOUT](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^HTTP_WRITE_TIMEOUT$' ./internal/config/tests` |
| NS-8905FF2E | Go | [TestHTTPConfiguration/NOTIFICATION_ALLOWED_SENDERS](internal/config/tests/config_test.go) | Reject the invalid environment value | PASS | 0.000 | `go test -count=1 -run '^TestHTTPConfiguration$/^NOTIFICATION_ALLOWED_SENDERS$' ./internal/config/tests` |
| NS-ECDD5611 | Go | [TestReadinessConfig](internal/config/tests/config_test.go) | Populate optional readiness connection settings | PASS | 0.010 | `go test -count=1 -run '^TestReadinessConfig$' ./internal/config/tests` |
| NS-488B79F7 | Go | [TestDevKeys](internal/devtools/devkeys/main_test.go) | Generate matching signing material and workload certificates and refuse overwrite | PASS | 0.160 | `go test -count=1 -run '^TestDevKeys$' ./internal/devtools/devkeys` |
| NS-8E38E6AD | Go | [TestIssuer/service:okr-service](internal/devtools/devtoken/main_test.go) | Verify signature, lifetime, audience, key ID and scopes | PASS | 0.020 | `go test -count=1 -run '^TestIssuer$/^service:okr\-service$' ./internal/devtools/devtoken` |
| NS-B4DF59AC | Go | [TestIssuer/user:u-42](internal/devtools/devtoken/main_test.go) | Verify signature, lifetime, audience, key ID and scopes | PASS | 0.010 | `go test -count=1 -run '^TestIssuer$/^user:u\-42$' ./internal/devtools/devtoken` |
| NS-8136B650 | Go | [TestIssuerErrors/missing_arguments](internal/devtools/devtoken/main_test.go) | Reject issuance | PASS | 0.000 | `go test -count=1 -run '^TestIssuerErrors$/^missing_arguments$' ./internal/devtools/devtoken` |
| NS-48A401F3 | Go | [TestIssuerErrors/missing_key](internal/devtools/devtoken/main_test.go) | Reject issuance | PASS | 0.000 | `go test -count=1 -run '^TestIssuerErrors$/^missing_key$' ./internal/devtools/devtoken` |
| NS-31708673 | Go | [TestIssuerErrors/too_many_arguments](internal/devtools/devtoken/main_test.go) | Reject issuance | PASS | 0.000 | `go test -count=1 -run '^TestIssuerErrors$/^too_many_arguments$' ./internal/devtools/devtoken` |
| NS-77E555CD | Go | [TestIssuerErrors/unexpected_issuer](internal/devtools/devtoken/main_test.go) | Reject issuance | PASS | 0.000 | `go test -count=1 -run '^TestIssuerErrors$/^unexpected_issuer$' ./internal/devtools/devtoken` |
| NS-E9475B70 | Go | [TestIssuerErrors/unknown_kind](internal/devtools/devtoken/main_test.go) | Reject issuance | PASS | 0.000 | `go test -count=1 -run '^TestIssuerErrors$/^unknown_kind$' ./internal/devtools/devtoken` |
| NS-A4089C0E | Go | [TestPermissions/approved_sender](internal/notification/application/tests/authorization_test.go) | Allow | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^approved_sender$' ./internal/notification/application/tests` |
| NS-CB968E66 | Go | [TestPermissions/empty_allowlist](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^empty_allowlist$' ./internal/notification/application/tests` |
| NS-98FF73D3 | Go | [TestPermissions/empty_id](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^empty_id$' ./internal/notification/application/tests` |
| NS-AB3623F2 | Go | [TestPermissions/invalid_id](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^invalid_id$' ./internal/notification/application/tests` |
| NS-496E631C | Go | [TestPermissions/missing_scope](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^missing_scope$' ./internal/notification/application/tests` |
| NS-443C51A9 | Go | [TestPermissions/partial_scope](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^partial_scope$' ./internal/notification/application/tests` |
| NS-565F811E | Go | [TestPermissions/service_read](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^service_read$' ./internal/notification/application/tests` |
| NS-8D5B5D3E | Go | [TestPermissions/unknown_permission](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^unknown_permission$' ./internal/notification/application/tests` |
| NS-014EFD52 | Go | [TestPermissions/unknown_sender](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^unknown_sender$' ./internal/notification/application/tests` |
| NS-C965A7AB | Go | [TestPermissions/user_read](internal/notification/application/tests/authorization_test.go) | Allow | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^user_read$' ./internal/notification/application/tests` |
| NS-F641DC01 | Go | [TestPermissions/user_send](internal/notification/application/tests/authorization_test.go) | Deny | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^user_send$' ./internal/notification/application/tests` |
| NS-B603BB45 | Go | [TestPermissions/user_update](internal/notification/application/tests/authorization_test.go) | Allow | PASS | 0.000 | `go test -count=1 -run '^TestPermissions$/^user_update$' ./internal/notification/application/tests` |
| NS-DD96A971 | Go | [TestProbeFailure/cancelled](internal/postgres/health_test.go) | Report dependency down | PASS | 0.010 | `go test -count=1 -run '^TestProbeFailure$/^cancelled$' ./internal/postgres` |
| NS-29B2A043 | Go | [TestProbeFailure/malformed](internal/postgres/health_test.go) | Report dependency down | PASS | 0.000 | `go test -count=1 -run '^TestProbeFailure$/^malformed$' ./internal/postgres` |
| NS-0C626638 | Go | [TestProbeFailure/missing](internal/postgres/health_test.go) | Report dependency down | PASS | 0.000 | `go test -count=1 -run '^TestProbeFailure$/^missing$' ./internal/postgres` |
| NS-B6B88525 | Go | [TestInvalidPool](internal/postgres/tests/pool_test.go) | Reject invalid pool configuration or unavailable server | PASS | 0.000 | `go test -count=1 -run '^TestInvalidPool$' ./internal/postgres/tests` |
| NS-0FB4FC0C | Go | [TestProbeFailure/cancelled](internal/rabbitmq/health_test.go) | Report dependency down | PASS | 0.000 | `go test -count=1 -run '^TestProbeFailure$/^cancelled$' ./internal/rabbitmq` |
| NS-FB90F53E | Go | [TestProbeFailure/malformed](internal/rabbitmq/health_test.go) | Report dependency down | PASS | 0.000 | `go test -count=1 -run '^TestProbeFailure$/^malformed$' ./internal/rabbitmq` |
| NS-B39EC704 | Go | [TestProbeFailure/missing](internal/rabbitmq/health_test.go) | Report dependency down | PASS | 0.000 | `go test -count=1 -run '^TestProbeFailure$/^missing$' ./internal/rabbitmq` |
| NS-48F1C6B2 | Go | [TestServerTLS/absent](internal/transport/http/tls_test.go) | Require the configured key pair, CA and assigned sidecar URI | PASS | 0.000 | `go test -count=1 -run '^TestServerTLS$/^absent$' ./internal/transport/http` |
| NS-DF98D845 | Go | [TestServerTLS/assigned](internal/transport/http/tls_test.go) | Require the configured key pair, CA and assigned sidecar URI | PASS | 0.000 | `go test -count=1 -run '^TestServerTLS$/^assigned$' ./internal/transport/http` |
| NS-67845F79 | Go | [TestServerTLS/invalid_identity](internal/transport/http/tls_test.go) | Require the configured key pair, CA and assigned sidecar URI | PASS | 0.000 | `go test -count=1 -run '^TestServerTLS$/^invalid_identity$' ./internal/transport/http` |
| NS-68FB0D00 | Go | [TestServerTLS/missing_ca](internal/transport/http/tls_test.go) | Require the configured key pair, CA and assigned sidecar URI | PASS | 0.000 | `go test -count=1 -run '^TestServerTLS$/^missing_ca$' ./internal/transport/http` |
| NS-91CC49A4 | Go | [TestServerTLS/missing_key](internal/transport/http/tls_test.go) | Require the configured key pair, CA and assigned sidecar URI | PASS | 0.010 | `go test -count=1 -run '^TestServerTLS$/^missing_key$' ./internal/transport/http` |
| NS-82AA2F09 | Go | [TestServerTLS/other](internal/transport/http/tls_test.go) | Require the configured key pair, CA and assigned sidecar URI | PASS | 0.000 | `go test -count=1 -run '^TestServerTLS$/^other$' ./internal/transport/http` |
| NS-511D3507 | Go | [TestDeadline](internal/transport/http/tests/middleware_test.go) | Cancel timed-out work and produce a safe response | PASS | 0.020 | `go test -count=1 -run '^TestDeadline$' ./internal/transport/http/tests` |
| NS-E96D985E | Go | [TestGuard](internal/transport/http/tests/middleware_test.go) | Enforce request size and concurrency limits | PASS | 0.000 | `go test -count=1 -run '^TestGuard$' ./internal/transport/http/tests` |
| NS-20FF275F | Go | [TestNotificationAccess/count](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^count$' ./internal/transport/http/tests` |
| NS-D71B8A89 | Go | [TestNotificationAccess/create](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^create$' ./internal/transport/http/tests` |
| NS-61187A15 | Go | [TestNotificationAccess/duplicate_ID](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^duplicate_ID$' ./internal/transport/http/tests` |
| NS-9779BB1E | Go | [TestNotificationAccess/duplicate_scopes](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^duplicate_scopes$' ./internal/transport/http/tests` |
| NS-681EAE3F | Go | [TestNotificationAccess/list](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^list$' ./internal/transport/http/tests` |
| NS-959AB7DE | Go | [TestNotificationAccess/missing_identity](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^missing_identity$' ./internal/transport/http/tests` |
| NS-04AFA9BA | Go | [TestNotificationAccess/missing_scope](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^missing_scope$' ./internal/transport/http/tests` |
| NS-B4811740 | Go | [TestNotificationAccess/read](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^read$' ./internal/transport/http/tests` |
| NS-1A9A5B70 | Go | [TestNotificationAccess/read_all](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^read_all$' ./internal/transport/http/tests` |
| NS-AD744B02 | Go | [TestNotificationAccess/service_cannot_count](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^service_cannot_count$' ./internal/transport/http/tests` |
| NS-CA869956 | Go | [TestNotificationAccess/service_cannot_patch](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^service_cannot_patch$' ./internal/transport/http/tests` |
| NS-7CBFAF45 | Go | [TestNotificationAccess/service_cannot_patch_all](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^service_cannot_patch_all$' ./internal/transport/http/tests` |
| NS-37E0BF5F | Go | [TestNotificationAccess/service_cannot_read](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^service_cannot_read$' ./internal/transport/http/tests` |
| NS-0EFB4046 | Go | [TestNotificationAccess/unknown_type](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^unknown_type$' ./internal/transport/http/tests` |
| NS-6E5AE778 | Go | [TestNotificationAccess/unverified_transport](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^unverified_transport$' ./internal/transport/http/tests` |
| NS-7F1E6A08 | Go | [TestNotificationAccess/user_cannot_send](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^user_cannot_send$' ./internal/transport/http/tests` |
| NS-AB951188 | Go | [TestNotificationAccess/wrong_sender](internal/transport/http/tests/router_test.go) | Enforce the expected HTTP status for the caller and route | PASS | 0.000 | `go test -count=1 -run '^TestNotificationAccess$/^wrong_sender$' ./internal/transport/http/tests` |
| NS-14A5AC93 | Go | [TestObservation](internal/transport/http/tests/middleware_test.go) | Preserve request ID and recover panics | PASS | 0.000 | `go test -count=1 -run '^TestObservation$' ./internal/transport/http/tests` |
| NS-653BF0E1 | Go | [TestReadiness](internal/transport/http/tests/router_test.go) | Report each dependency and apply the development or production readiness policy | PASS | 0.000 | `go test -count=1 -run '^TestReadiness$' ./internal/transport/http/tests` |
| NS-3FEB133B | Go | [TestReadinessCancellation](internal/transport/http/tests/router_test.go) | Cancel dependency probes | PASS | 0.000 | `go test -count=1 -run '^TestReadinessCancellation$' ./internal/transport/http/tests` |
| NS-2EE8C0A5 | Go | [TestRoutes/development_false_GET_](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_GET_$' ./internal/transport/http/tests` |
| NS-F58D790E | Go | [TestRoutes/development_false_GET_api_v1_notifications](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_GET_api_v1_notifications$' ./internal/transport/http/tests` |
| NS-E9E99B86 | Go | [TestRoutes/development_false_GET_api_v1_notifications_unread-count](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_GET_api_v1_notifications_unread\-count$' ./internal/transport/http/tests` |
| NS-DB0DB02C | Go | [TestRoutes/development_false_GET_health_live](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_GET_health_live$' ./internal/transport/http/tests` |
| NS-5CAC55A9 | Go | [TestRoutes/development_false_GET_health_ready](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_GET_health_ready$' ./internal/transport/http/tests` |
| NS-AC92CDB7 | Go | [TestRoutes/development_false_GET_missing](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_GET_missing$' ./internal/transport/http/tests` |
| NS-95645364 | Go | [TestRoutes/development_false_PATCH_api_v1_notifications_1_read](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_PATCH_api_v1_notifications_1_read$' ./internal/transport/http/tests` |
| NS-FB4C6357 | Go | [TestRoutes/development_false_PATCH_api_v1_notifications_read-all](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_PATCH_api_v1_notifications_read\-all$' ./internal/transport/http/tests` |
| NS-55515B67 | Go | [TestRoutes/development_false_POST_api_v1_notifications](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_POST_api_v1_notifications$' ./internal/transport/http/tests` |
| NS-C1181CBC | Go | [TestRoutes/development_false_POST_health_live](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_POST_health_live$' ./internal/transport/http/tests` |
| NS-BA8CB708 | Go | [TestRoutes/development_false_PUT_api_v1_notifications](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_false_PUT_api_v1_notifications$' ./internal/transport/http/tests` |
| NS-BDDFC101 | Go | [TestRoutes/development_true_GET_](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_GET_$' ./internal/transport/http/tests` |
| NS-7103E575 | Go | [TestRoutes/development_true_GET_api_v1_notifications](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_GET_api_v1_notifications$' ./internal/transport/http/tests` |
| NS-177820DE | Go | [TestRoutes/development_true_GET_api_v1_notifications_unread-count](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_GET_api_v1_notifications_unread\-count$' ./internal/transport/http/tests` |
| NS-9E340CD1 | Go | [TestRoutes/development_true_GET_health_live](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_GET_health_live$' ./internal/transport/http/tests` |
| NS-9FE5E2B4 | Go | [TestRoutes/development_true_GET_health_ready](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_GET_health_ready$' ./internal/transport/http/tests` |
| NS-68DEC3B3 | Go | [TestRoutes/development_true_GET_missing](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_GET_missing$' ./internal/transport/http/tests` |
| NS-C2B568B3 | Go | [TestRoutes/development_true_PATCH_api_v1_notifications_1_read](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_PATCH_api_v1_notifications_1_read$' ./internal/transport/http/tests` |
| NS-843E8E7A | Go | [TestRoutes/development_true_PATCH_api_v1_notifications_read-all](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_PATCH_api_v1_notifications_read\-all$' ./internal/transport/http/tests` |
| NS-92027D4F | Go | [TestRoutes/development_true_POST_api_v1_notifications](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_POST_api_v1_notifications$' ./internal/transport/http/tests` |
| NS-0251ABA1 | Go | [TestRoutes/development_true_POST_health_live](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_POST_health_live$' ./internal/transport/http/tests` |
| NS-3E022B73 | Go | [TestRoutes/development_true_PUT_api_v1_notifications](internal/transport/http/tests/router_test.go) | Match method, path and visibility for the configured mode | PASS | 0.000 | `go test -count=1 -run '^TestRoutes$/^development_true_PUT_api_v1_notifications$' ./internal/transport/http/tests` |
| NS-5413CC37 | Go | [TestSaturatedDemo](internal/transport/http/tests/router_test.go) | Return 503 while the handler limit is exhausted | PASS | 0.000 | `go test -count=1 -run '^TestSaturatedDemo$' ./internal/transport/http/tests` |
| NS-070F7D16 | Go | [TestDisconnect](tests/main_test.go) | Propagate client disconnect cancellation | PASS | 0.000 | `go test -count=1 -run '^TestDisconnect$' ./tests` |
| NS-E2C7C8EB | Go | [TestDrain](tests/main_test.go) | Finish in-flight requests during shutdown | PASS | 0.160 | `go test -count=1 -run '^TestDrain$' ./tests` |
| NS-9A48973B | Go | [TestSlowRequests](tests/main_test.go) | Enforce HTTP listener time limits | PASS | 0.310 | `go test -count=1 -run '^TestSlowRequests$' ./tests` |
| NS-252FF8FC | Go | [TestCoreDependencies](tests/architecture/boundary_test.go) | All inspected policy imports satisfy the architecture rules | PASS | 0.000 | `go test -count=1 -run '^TestCoreDependencies$' ./tests/architecture` |
| NS-4257B93C | Go | [TestHTTPDependencies](tests/architecture/boundary_test.go) | HTTP handlers import application policy and dependency abstractions | PASS | 0.000 | `go test -count=1 -run '^TestHTTPDependencies$' ./tests/architecture` |
| NS-E2EB812D | PostgreSQL | [TestStage02/constraints](tests/integration/postgres/migrations_test.go) | Verify PostgreSQL constraints | PASS | 0.310 | `go test -count=1 -tags=integration -run '^TestStage02$/^constraints$' ./tests/integration/postgres` |
| NS-B08D0A94 | PostgreSQL | [TestStage02/plans](tests/integration/postgres/migrations_test.go) | Verify PostgreSQL plans | PASS | 71.680 | `go test -count=1 -tags=integration -run '^TestStage02$/^plans$' ./tests/integration/postgres` |
| NS-14D66EAD | PostgreSQL | [TestStage02/transactions](tests/integration/postgres/migrations_test.go) | Verify PostgreSQL transactions | PASS | 1.060 | `go test -count=1 -tags=integration -run '^TestStage02$/^transactions$' ./tests/integration/postgres` |

Module verification, vet, build and core dependency checks passed. The Linux race run passed for both modules. PostgreSQL integration and the two-consumer Docker suite ran with isolated dependencies.

Each link opens the assertions. A parent test with named subtests is counted once per leaf. Tests containing several assertions under one name report a single execution time. The Envoy harness reruns the deployed scenario as a group.

## Go statement coverage

Unit run total **70.5%**. Docker and database integration runs exercise additional paths outside this profile.

| Package | Covered / total statements | Coverage |
| --- | ---: | ---: |
| notification-service | 0 / 7 | 0.0% |
| notification-service/cmd/checkdeps | 0 / 14 | 0.0% |
| notification-service/cmd/devkeys | 0 / 7 | 0.0% |
| notification-service/cmd/devtoken | 0 / 6 | 0.0% |
| notification-service/cmd/migrate | 0 / 3 | 0.0% |
| notification-service/internal/bootstrap | 2 / 4 | 50.0% |
| notification-service/internal/config | 93 / 105 | 88.6% |
| notification-service/internal/devtools/devkeys | 55 / 71 | 77.5% |
| notification-service/internal/devtools/devtoken | 23 / 24 | 95.8% |
| notification-service/internal/health | 8 / 8 | 100.0% |
| notification-service/internal/migrate | 16 / 68 | 23.5% |
| notification-service/internal/notification/application | 6 / 6 | 100.0% |
| notification-service/internal/postgres | 10 / 41 | 24.4% |
| notification-service/internal/rabbitmq | 14 / 22 | 63.6% |
| notification-service/internal/transport/http | 186 / 200 | 93.0% |

The plan targets 90% overall. Process startup, OS and external dependency failure paths have gaps in the unit profile. The package figures above describe current coverage.

## Scenario details

- [cmd/migrate/tests](cmd/migrate/tests/tests.md)
- [internal/config/tests](internal/config/tests/tests.md)
- [internal/notification/application/tests](internal/notification/application/tests/tests.md)
- [internal/postgres/tests](internal/postgres/tests/tests.md)
- [internal/transport/http/tests](internal/transport/http/tests/tests.md)
- [tests/integration/postgres](tests/integration/postgres/tests.md)
- [tests](tests/tests.md)

## Executable test functions

Parent rows below include setup and assertions shared by subtests. The results table above counts their leaves.

- [TestArguments](cmd/migrate/tests/main_test.go)
- [TestCredentialErrors](cmd/migrate/tests/main_test.go)
- [TestHTTPConfiguration](internal/config/tests/config_test.go)
- [TestClientPorts](internal/config/tests/config_test.go)
- [TestReadinessConfig](internal/config/tests/config_test.go)
- [TestDatabase](internal/config/tests/database_test.go)
- [TestDevKeys](internal/devtools/devkeys/main_test.go)
- [TestIssuer](internal/devtools/devtoken/main_test.go)
- [TestIssuerErrors](internal/devtools/devtoken/main_test.go)
- [TestPermissions](internal/notification/application/tests/authorization_test.go)
- [TestProbeFailure](internal/postgres/health_test.go)
- [TestInvalidPool](internal/postgres/tests/pool_test.go)
- [TestProbeFailure](internal/rabbitmq/health_test.go)
- [TestObservation](internal/transport/http/tests/middleware_test.go)
- [TestGuard](internal/transport/http/tests/middleware_test.go)
- [TestDeadline](internal/transport/http/tests/middleware_test.go)
- [TestRoutes](internal/transport/http/tests/router_test.go)
- [TestNotificationAccess](internal/transport/http/tests/router_test.go)
- [TestSaturatedDemo](internal/transport/http/tests/router_test.go)
- [TestReadiness](internal/transport/http/tests/router_test.go)
- [TestReadinessCancellation](internal/transport/http/tests/router_test.go)
- [TestServerTLS](internal/transport/http/tls_test.go)
- [TestCoreDependencies](tests/architecture/boundary_test.go)
- [TestHTTPDependencies](tests/architecture/boundary_test.go)
- [TestStage02](tests/integration/postgres/migrations_test.go)
- [TestSlowRequests](tests/main_test.go)
- [TestDrain](tests/main_test.go)
- [TestDisconnect](tests/main_test.go)

## Coverage gaps by function

Figures are from the uncached Go unit run. The HTTP demo exercises the CLI and infrastructure in separate processes during integration tests.

| Function | Unit statement coverage |
| --- | ---: |
| `notification-service/cmd/checkdeps/main.go:16: main` | 0.0% |
| `notification-service/cmd/devkeys/main.go:9: main` | 0.0% |
| `notification-service/cmd/devtoken/main.go:11: main` | 0.0% |
| `notification-service/cmd/migrate/main.go:11: main` | 0.0% |
| `notification-service/internal/bootstrap/application.go:13: Run` | 50.0% |
| `notification-service/internal/config/config.go:28: setting` | 66.7% |
| `notification-service/internal/config/config.go:35: loadEnv` | 66.7% |
| `notification-service/internal/config/config.go:42: Load` | 88.0% |
| `notification-service/internal/config/database.go:18: MigrationURL` | 66.7% |
| `notification-service/internal/config/database.go:25: LoadDatabase` | 90.0% |
| `notification-service/internal/config/database.go:80: localURL` | 84.2% |
| `notification-service/internal/config/http.go:42: configureHTTP` | 95.0% |
| `notification-service/internal/devtools/devkeys/devkeys.go:23: Generate` | 77.5% |
| `notification-service/internal/devtools/devtoken/devtoken.go:12: Issue` | 95.8% |
| `notification-service/internal/migrate/command.go:43: Run` | 11.9% |
| `notification-service/internal/postgres/health.go:9: Ping` | 71.4% |
| `notification-service/internal/postgres/pool.go:19: Open` | 27.8% |
| `notification-service/internal/postgres/pool.go:45: Close` | 0.0% |
| `notification-service/internal/postgres/pool.go:46: Stat` | 0.0% |
| `notification-service/internal/postgres/transactions.go:13: WithTx` | 0.0% |
| `notification-service/internal/rabbitmq/health.go:11: Ping` | 63.6% |
| `notification-service/internal/transport/http/auth.go:14: PrincipalFromContext` | 0.0% |
| `notification-service/internal/transport/http/deadline.go:11: Deadline` | 80.0% |
| `notification-service/internal/transport/http/middleware.go:59: Observe` | 92.9% |
| `notification-service/internal/transport/http/server.go:17: Run` | 33.3% |
| `notification-service/internal/transport/http/server.go:37: serve` | 84.2% |
| `notification-service/main.go:14: main` | 0.0% |

## Interactive flow simulator

**117 browser checks passed** in headless Chrome. The Notification Service Go unit and PostgreSQL integration suites also passed on rerun.

Open the [standalone simulator](notification-flow.html) and choose **Planned · Transaction** in the chapter selector on the default POST. Steps 31–37 show Go saving the receipt, inbox entry, channel records and outbox job in one PostgreSQL transaction. Check **Response** before and after the commit. Steps 38–40 show Go returning the same `202 Accepted` receipt through Envoy to the original caller. Press Play to follow the job through delivery. The simulator models [Stage 05](docs/implementation/stages/05-acceptance.md) acceptance. The running Stage 04 handler still returns a demo response.

Select a failure scenario and use **Jump to failure**, **Validation** and **Response** to inspect the exchange. **Fix and retry** sends a corrected sample.

Run [the browser checks](tests/notification-flow.mjs) with `node tests/notification-flow.mjs` from this checkout using Node 22+ and Chrome or Edge. Set `CHROME_BIN` if the browser lives outside the default paths. The script checks for unexpected network requests, exercises the UI locally and prints the results as JSON. Each delivery row covers all compatible channel selections.

| Case ID | Scenario | Expected result | Observed |
| --- | --- | --- | --- |
| FLOW-001 | Direct access to port 8101 | Client · connection error | PASS · Verified rejection and retry |
| FLOW-002 | Envoy offline | Client · connection error | PASS · Verified rejection and retry |
| FLOW-003 | Read inbox as user | Go API · 200 | PASS · Verified response |
| FLOW-004 | Mark notification read | Go API · 200 | PASS · Verified response |
| FLOW-005 | Public health check | Go API · 200 | PASS · Verified response |
| FLOW-006 | Expired 10s ago · within skew | Go API · 200 | PASS · Verified response |
| FLOW-007 | Multiple audiences | Go API · 200 | PASS · Verified response |
| FLOW-008 | Send as OKR Service | Go API · 202 | PASS · Verified response |
| FLOW-009 | Forged headers stripped | Go API · 202 | PASS · Verified response |
| FLOW-010 | Invalid JSON | Go API · 400 | PASS · Verified rejection and retry |
| FLOW-011 | Identity in request body | Go API · 400 | PASS · Verified rejection and retry |
| FLOW-012 | Missing Authorization header | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-013 | Empty Authorization header | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-014 | Empty bearer token | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-015 | Malformed token | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-016 | Wrong scheme · Basic | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-017 | Missing Bearer prefix | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-018 | Duplicate Authorization headers | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-019 | Oversized credential | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-020 | Unsigned JWT | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-021 | Expired token | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-022 | Invalid signature | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-023 | Modified after signing | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-024 | Wrong signing key | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-025 | Wrong issuer | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-026 | Wrong audience | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-027 | HS256 algorithm | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-028 | Unknown key ID | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-029 | Missing key ID | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-030 | Wrong token type | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-031 | Issued in the future | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-032 | Not active yet | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-033 | Lifetime over 15 minutes | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-034 | Expiry before issuance | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-035 | Malformed subject | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-036 | Invalid scope format | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-037 | Missing claim · iss | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-038 | Missing claim · aud | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-039 | Missing claim · iat | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-040 | Missing claim · exp | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-041 | Missing claim · sub | Envoy · 401 | PASS · Verified rejection and retry |
| FLOW-042 | Unlisted service | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-043 | Missing scope | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-044 | Wrong scope | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-045 | User attempts POST | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-046 | Service reads inbox | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-047 | User lacks update scope | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-048 | Empty sender allowlist | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-049 | Partial scope match | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-050 | User forges service headers | Go API · 403 | PASS · Verified rejection and retry |
| FLOW-051 | Unknown endpoint | Envoy · 404 | PASS · Verified rejection and retry |
| FLOW-052 | Unsupported method | Envoy · 405 | PASS · Verified rejection and retry |
| FLOW-053 | Body over 64 KiB | Go API · 413 | PASS · Verified rejection and retry |
| FLOW-054 | Go API offline | Envoy · 503 | PASS · Verified rejection and retry |
| FLOW-055 | Expired mTLS certificate | Envoy · 503 | PASS · Verified rejection and retry |
| FLOW-056 | Wrong certificate identity | Envoy · 503 | PASS · Verified rejection and retry |
| FLOW-057 | Untrusted certificate authority | Envoy · 503 | PASS · Verified rejection and retry |
| FLOW-058 | Go API overloaded | Go API · 503 | PASS · Verified rejection and retry |
| FLOW-059 | Upstream timeout | Envoy · 504 | PASS · Verified rejection and retry |
| FLOW-060 | Delivery · Normal delivery | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-061 | Delivery · Go crash before commit | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-062 | Delivery · Database connection fails | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-063 | Delivery · Go restart before saving | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-064 | Delivery · Caller loses receipt on restart | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-065 | Delivery · HTTP retry limit | 503 · No new job | PASS · The caller receives 503 Service Unavailable |
| FLOW-066 | Delivery · Go requests backoff | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-067 | Delivery · Sender rate limit | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-068 | Delivery · DB down during request | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-069 | Delivery · API crash before reply | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-070 | Delivery · Lost HTTP response | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-071 | Delivery · Lost COMMIT · saved | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-072 | Delivery · Lost COMMIT · rolled back | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-073 | Delivery · Conflicting request key | 409 · No new job | PASS · The caller receives 409 Conflict |
| FLOW-074 | Delivery · Crash before publish | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-075 | Delivery · RabbitMQ offline | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-076 | Delivery · Unroutable job | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-077 | Delivery · Lost publish confirmation | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-078 | Delivery · Malformed queue message | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-079 | Delivery · Worker crash before send | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-080 | Delivery · Crash after push | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-081 | Delivery · Crash after SMTP | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-082 | Delivery · Temporary provider error | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-083 | Delivery · Retry limit reached | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-084 | Delivery · Permanent rejection | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-085 | Delivery · Crash before ACK | 202 · One committed job | PASS · The inbox is up to date |
| FLOW-086 | POST http://127.0.0.1:8001/api/v1/notifications | 202 | PASS · Matched route |
| FLOW-087 | GET http://127.0.0.1:8001/api/v1/notifications | 200 | PASS · Matched route |
| FLOW-088 | GET http://127.0.0.1:8001/api/v1/notifications/unread-count | 200 | PASS · Matched route |
| FLOW-089 | PATCH http://127.0.0.1:8001/api/v1/notifications/123/read | 200 | PASS · Matched route |
| FLOW-090 | PATCH http://127.0.0.1:8001/api/v1/notifications/read-all | 200 | PASS · Matched route |
| FLOW-091 | GET http://127.0.0.1:8001/ | 200 | PASS · Matched route |
| FLOW-092 | GET http://127.0.0.1:8001/health/live | 200 | PASS · Matched route |
| FLOW-093 | GET http://127.0.0.1:8001/health/ready | 200 | PASS · Matched route |
| FLOW-094 | Postman caller | 202 | PASS · Receipt returned to selected caller |
| FLOW-095 | Client application caller | 200 | PASS · Caller identity applied |
| FLOW-096 | OKR Service caller | 202 | PASS · Receipt returned to selected caller |
| FLOW-097 | User Service caller | 403 | PASS · Caller identity applied |
| FLOW-098 | Unknown service caller | 403 | PASS · Caller identity applied |
| FLOW-099 | API Gateway · planned caller | 202 | PASS · Receipt returned to selected caller |
| FLOW-100 | Delivery caller selection | OKR Service or future gateway | PASS · Original caller retained through the response |
| FLOW-101 | Token editor | 401 → 403 → 202 | PASS · Clock, altered signature, JSON, scope and reset |
| FLOW-102 | Expired token on public route | 200 | PASS · JWT skipped |
| FLOW-103 | Custom key ID and request body | 401 and 400 | PASS · Header and body editors |
| FLOW-104 | mTLS request inspection | Verified identity | PASS · Bearer removed and source shown |
| FLOW-105 | Simulated time +929s | 202 | PASS · 30-second tolerance boundary |
| FLOW-106 | Simulated time +930s | 401 | PASS · 30-second tolerance boundary |
| FLOW-107 | Go owns the transaction | One transaction before 202 | PASS · Step 34 writes from Go to PostgreSQL. Commit confirmed before response |
| FLOW-108 | Receipt forwarding | Go → Envoy → caller | PASS · Same 202 JSON and notification ID on each hop |
| FLOW-109 | Lost response replay | Same key, one outbox event | PASS · Original receipt recovered |
| FLOW-110 | Caller retry exhaustion | Five delays then 503 | PASS · Six failed attempts without acceptance |
| FLOW-111 | Rollback and retry | Two attempts with one commit | PASS · Receipt only after successful retry |
| FLOW-112 | Timeline controls | Pause on response and failure | PASS · Replay, seek, keyboard, phase and step controls |
| FLOW-113 | 320 × 780 | No horizontal page overflow | PASS · Request, delivery and failure rendered |
| FLOW-114 | 390 × 844 | No horizontal page overflow | PASS · Request, delivery and failure rendered |
| FLOW-115 | 768 × 1024 | No horizontal page overflow | PASS · Request, delivery and failure rendered |
| FLOW-116 | 1024 × 768 | No horizontal page overflow | PASS · Request, delivery and failure rendered |
| FLOW-117 | 1366 × 768 | No horizontal page overflow | PASS · Request, delivery and failure rendered |
