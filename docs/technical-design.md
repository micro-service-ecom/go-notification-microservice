# Notification service technical design

Each new notification creates one inbox item for one recipient and can also trigger push and email. **HTTP 202 confirms a committed inbox item.** Provider acceptance and the recipient reading the item are separate events.

**Production runs the API and publisher only.** External jobs stay queued. Development supports simulated delivery or real OneSignal pushes and Mailtrap Sandbox email.

## Architecture and trade-offs

The service uses **Clean Architecture** within one Go application. Domain rules govern validation and delivery outcomes. Application use cases define the interfaces they need. [Startup](../internal/bootstrap/application.go) connects HTTP handlers, PostgreSQL, RabbitMQ and provider adapters. [Architecture tests](../tests/architecture/boundary_test.go) enforce the dependency boundaries.

| Decision | Benefit | Trade-off |
| --- | --- | --- |
| Keep business rules behind small interfaces | Tests can exercise acceptance and retry rules without live infrastructure. | Each adapter needs mapping code and integration tests. |
| Run the API, publisher and enabled workers in one process | One deployment and one database pool per replica. | Background jobs compete with inbox requests for connections. Scaling the API also adds publishers. |
| Use a PostgreSQL transactional outbox | The inbox item and delivery work commit together, even during a broker outage. | Polling adds latency and database load. A prolonged outage consumes storage. |
| Process push and email asynchronously on one RabbitMQ queue | The API responds without waiting for providers. Both channels share workers. | Slow email calls can delay push. Workers must handle duplicate jobs. |

Compare the age of pending push and email deliveries with database wait times. Consider separate queues if one channel repeatedly delays the other.

## Request flow

Envoy verifies the JWT. The private API verifies Envoy's client certificate over TLS 1.3, then checks the caller's permissions. PostgreSQL stores all durable state. RabbitMQ carries job references.

```mermaid
sequenceDiagram
    accTitle: Inbox creation and optional delivery
    accDescr: The API commits the inbox item before replying. A publisher queues references for external channels. Enabled workers record the outcome before acknowledging the job.
    participant API as Go API
    participant DB as PostgreSQL
    participant P as Publisher
    participant Q as RabbitMQ
    participant W as Worker
    API->>DB: Commit receipt, inbox item and optional work
    DB-->>API: Notification ID
    Note over API: Return 202
    opt External channels requested
        P->>DB: Claim due event
        P->>Q: Publish references
        Q-->>P: Confirm publication
        P->>DB: Record confirmation
        opt Worker enabled
            Q->>W: Deliver job
            W->>DB: Claim delivery
            Note over W: Call provider outside transaction
            W->>DB: Save outcome, schedule retries and resolve job
            W-->>Q: Acknowledge job
        end
    end
```

## API and permissions

All [protected routes](../deploy/routes.json) use `/api/v1/notifications`. Only allowlisted services can send. Inbox operations use the verified user's ID.

| Method and path | Required scope | Result |
| --- | --- | --- |
| `POST` on base path | `notifications:send` | 202 with `notification_id` |
| `GET` on base path | `notifications:read` | Items, next cursor and cutoff |
| `GET /unread-count` | `notifications:read` | Current unread count |
| `PATCH /{id}/read` | `notifications:update` | Original read timestamp on repeat |
| `PATCH /read-all` | `notifications:update` | Number updated through the supplied cutoff |

POST requires JSON, one `Idempotency-Key`, and the following [message fields](../internal/notification/domain/notification.go).

```json
{
  "recipient_id": "user-123",
  "type": "okr.assigned",
  "subject": "New objective assigned",
  "body": "You now own the onboarding objective.",
  "channels": ["push"],
  "metadata": { "objective_id": "obj-42" }
}
```

Use `[]` for inbox only. Select `push`, `email` or both for external delivery. The `email` field is required for email delivery and forbidden otherwise. Optional metadata is limited to [allowed link IDs](../internal/notification/domain/metadata.go).

The [inbox](../internal/notification/application/inbox.go) returns newest items first, 20 by default and up to 100. Signed cursors bind the user, unread filter and cutoff. Bulk reads include all eligible items through that cutoff, even beyond the current page. Missing and foreign items both return 404.

## Storage and reliability

| [PostgreSQL tables](../migrations/) | Purpose |
| --- | --- |
| `receipts`, `notifications` | One receipt per sender and key, with inbox content and read state |
| `deliveries`, `outbox_events` | One delivery per channel, a shared initial job and channel-specific retries |
| `delivery_attempts`, `provider_limits` | Attempt history and rate limits shared across replicas |
| `quarantine`, `replay_audit` | Quarantined job digests and operator replay history |

- **[Acceptance](../internal/postgres/accept.go).** Retry timeouts with the same sender, key and payload. Matching requests return the original ID. Changed content returns 409.
- **Delivery.** Publishers lease due events. Workers check current state before sending and acknowledge after resolution or quarantine. Each channel gets six attempts by default with backoff and jitter. A lost provider reply can cause duplicate email.
- **Privacy.** The service encrypts email destinations. Push uses a generic preview. Subject, body and metadata remain readable in PostgreSQL.

## Failures and operations

The API defaults to 64 concurrent handlers, 64 KiB per request body and a five-second deadline. Invalid JSON returns 400, oversized bodies 413, unsupported media types 415 and invalid fields 422. Overload returns 503.

`/health/live` checks the process. `/health/ready` returns 503 when draining, when PostgreSQL cannot accept writes or when schema usage reaches 90% of its configured budget. A broker outage alone leaves readiness at 200. Pending work stays in PostgreSQL.

Monitor overdue events, held or exhausted deliveries, quarantine and the dead-letter queue. Use `X-Request-ID` to trace an HTTP attempt. [Recovery](implementation/stages/11-recovery.md) reconciles expired leases and idle publications. Valid dead letters and missing jobs share a durable budget. An operator can grant additional attempts to one eligible channel through the replay CLI.

## Deployment and verification

Apply [schema version 8](../README.md#notification-migrations) before starting replicas. Share cursor and mailbox keys across replicas. Keep simulated and real consumers on separate queues. Review pending jobs before enabling [development providers](../README.md#onesignal-and-mailtrap-sandbox).

[Isolated tests](testing.md) cover permissions, duplicate requests, inbox ownership, worker recovery and provider limits. See [test results](../test.md) and the [request walkthrough](request-walkthrough.md).
