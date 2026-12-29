# 11 · Retries, backoff and recovery

[All stages](../README.md) · [Previous](10-email.md) · [Next](12-operations.md)

**Goal** — Recover from transient outages, crashes and duplicate deliveries without unbounded retry loops. This stage brings together the gateway receipt, PostgreSQL outbox, provider policies and worker state from stages 05–10. Earlier stages must already save recovery obligations before acknowledging work.

## Who retries what

| Owner | Retry unit | Stable identity | Completion |
| --- | --- | --- | --- |
| Gateway publisher, outside this repository | POST after timeout, 429, 5xx or unusable response | Original caller, key and payload | Persisted HTTP 202 with valid notification ID |
| Notification publisher | Publication after a return, lost confirm, timeout or broker outage | Same event ID | Routed broker confirm saved |
| Delivery worker | One retryable channel | Delivery ID and provider key, new event ID per scheduled retry | Accepted, rejected, exhausted or held for review |
| Recovery scan | Expired leases or missing progress | Stored event, delivery and attempt number | Outstanding work has a durable next action |

Track gateway attempts, publication attempts and provider attempts separately. An outage before a provider call must never consume a provider retry simply because the queue redelivered a job. If an attempt started and its outcome is unknown, count the attempt conservatively.

## Retry schedule

The default is **six total provider attempts**, including the first call. After failure number `n`, compute `base = min(60s, 5s × 2^(n-1))`. Add random jitter up to 20% of the base and cap the local wait at 60 seconds. Apply a valid `Retry-After` as a minimum even when longer than 60 seconds. Provider-specific minimum delays take precedence.

| Failed attempt | Local delay before next attempt |
| --- | --- |
| 1 | 5–6 seconds |
| 2 | 10–12 seconds |
| 3 | 20–24 seconds |
| 4 | 40–48 seconds |
| 5 | 60 seconds |
| 6 | Stop automatic delivery attempts and alert |

Persist the chosen due time once. Avoid sleeping in a consumer or an immediate NACK loop. For broker-wide outages, reconnect with capped jitter and retain unpublished rows until service resumes. Escalate repeated routing failures for investigation. Permanent content failures require correction. Broken credentials pause the affected adapter.

## Recovery settings

Use the [environment template](../../../.env.example) and recreate affected containers after changes. Run migration 8 before restarting. The following defaults apply to workers with a configured sender.

| Setting | Default | Effect |
| --- | --- | --- |
| `PUSH_REPLAY_MAX_AGE`, `EMAIL_REPLAY_MAX_AGE` | `24h` each | Check retries and manual replay from receipt acceptance. A delayed first submission remains eligible. |
| `PUSH_IDEMPOTENCY_WINDOW` | `696h` | Also check push retries from the first provider attempt. The earlier deadline wins. |
| `EMAIL_RETRY_UNCERTAIN` | `true` | Retry uncertain SMTP attempts despite duplicate risk. False holds them for review. |
| `RECOVERY_ENABLED` | `true` | Scan expired sends and missing published jobs. |
| `RECOVERY_SCAN_INTERVAL`, `RECOVERY_IDLE_THRESHOLD` | `60s`, `5m` | Wait between scans and require this much inactivity for a confirmed job. |
| `RECOVERY_BATCH_SIZE` | `50` | Bound each scan. |
| `RECOVERY_COOLDOWN` | `5m` | Minimum spacing between recoveries of the same work. |
| `DLQ_AUTO_REPLAY_ENABLED` | `true` | Consume the dead-letter queue independently of periodic scans. |
| `RECOVERY_MAX_ATTEMPTS` | `3` | Shared budget for dead letters and missing jobs. Hold unresolved work after the last recovery fails. |
| `REPLAY_ADDITIONAL_ATTEMPTS` | `3` | Grant this many new provider calls per manual approval. |
| `REPLAY_DATABASE_URL` | Required for CLI | Individual PostgreSQL login with `notification_operator` membership. |

The external gateway owns `GATEWAY_REPLAY_MAX_AGE=720h` from first submission. The notification service retains matching receipt lookups indefinitely. A matching POST returns the original notification ID without scheduling another send.

## How recovery works

1. The publisher reclaims expired publication leases. The [recovery worker](../../../internal/notification/application/recovery.go) settles interrupted sends as uncertain under their existing attempt numbers. A stale worker cannot overwrite a new lease.
2. The scanner checks for a connected consumer and an empty ready queue before replacing idle jobs. If the broker is unavailable or backlogged, it still settles expired attempts. The [storage adapter](../../../internal/postgres/recovery.go) locks each event and rechecks current deliveries, recent progress, due times and active leases.
3. Each eligible channel receives a new scoped event. Its recovery count and cooldown survive provider pacing and restarts. The old event resolves in the same transaction. Duplicate dead letters and late deliveries of the old event cannot trigger another submission. Provider attempts have a separate budget.
4. The dead-letter consumer validates the envelope and database references. Invalid jobs enter quarantine with a digest and safe reason. Storage failures leave work unacknowledged. Quarantine has no automatic purge. Operators can inspect, resolve and manually remove records.
5. Investigate `recovery_exhausted`, `replay_expired`, held publications and growing quarantine counts. Check broker routing, provider availability and credentials. Follow the [operator instructions](../../../README.md#operator-replay) after fixing the cause. Review unexpected recovery bursts before increasing limits.

## Replay eligibility

The CLI previews `held` or `exhausted` deliveries and channels blocked by a held publication. Execution locks and rechecks the event, delivery and expiry before granting attempts. After approval, move the delivery to `retry_wait`, set its due time and update `current_event_id` to the new scoped event in the same transaction. Keep lifetime attempt numbers increasing. Store the granted additional attempts in the audit record. For `rejected` content, require a corrected request with a fresh caller key. An `accepted` delivery is never eligible for replay.

An expired lease on `in_progress` work does not prove that submission failed. Recover it as an interrupted attempt. If a safe retry cannot be established, move it to `held` with the evidence an operator needs. Quarantine stores a digest. To recover corrected content, submit a validated request through normal acceptance. Resolving a record never republishes its raw envelope.

## Incident examples and acceptance checks

- [ ] Shared database failure before the first gateway write leaves retry responsibility with the original caller. A gateway row already committed survives the same outage.
- [x] A lost response after API commit produces the same notification ID on replay. Changed content returns HTTP 409.
- [x] Check deterministic delay boundaries, a 120-second provider minimum, exhaustion, stored due times and concurrent recovery scans.
- [x] Simulate a missing confirmed job, repeated poison messages and expired claims. Every accepted channel is terminal, actively owned or recoverable from durable state.
- [x] Fail the retry transaction and quarantine write. Verify no premature ACK. Repeat one replay action twice and verify one new job.
- [x] Verify expired OneSignal keys require review and uncertain SMTP attempts preserve the operator’s duplicate-risk decision.

See the [test results](../../../test.md) for the isolated broker outage and database checks.

## Rollout

Back up the database and inspect existing dead letters. Follow the [upgrade instructions](../../../README.md#configuration) to bootstrap operator privileges and migrate. Test changes to thresholds under an isolated outage before deploying them. Watch held deliveries and the age of unresolved events after restart.

**Next stage** [12 · Health checks and graceful shutdown](12-operations.md)
