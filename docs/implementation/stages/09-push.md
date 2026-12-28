# 09 · OneSignal push notifications

[All stages](../README.md) · [Previous](08-inbox.md) · [Next](10-email.md)

**Goal** — Submit a push notification to the intended recipient through OneSignal while keeping the inbox as the durable record. Requires stage 07 delivery claims and an agreed mapping from internal user ID to OneSignal identity.

## Contract and dependencies

The frontend requests push permission, links the device to the authenticated user's `recipient_id` as the OneSignal external ID at login and unlinks it at logout. Use the [same identity namespace per deployment as the inbox](08-inbox.md#agreed-decisions). The notification service owns message submission. It never stores a device token supplied by a sending service.

| Application value | OneSignal request |
| --- | --- |
| Recipient ID | One entry in `include_aliases.external_id` with `target_channel` set to `push` |
| Lock-screen preview | Use generic, non-sensitive text in `headings` and `contents` with English as the fallback. Keep the full subject and body in the inbox. |
| Notification ID | Small data field for opening the inbox item |
| Stored delivery UUID | `idempotency_key` reused across submissions |

Use the [OneSignal push API contract](https://documentation.onesignal.com/reference/push-notification). Never fall back to a broad segment when a user has no subscription. Limit lock-screen text to approved content and omit sensitive metadata. Keep credentials and application IDs separate across environments.

## Implementation

Enable both development providers using the [setup guide](../../../README.md#onesignal-and-mailtrap-sandbox). The [OneSignal adapter](../../../internal/delivery/onesignal/client.go) targets the free plan. Schema 6 stores shared per-channel limits. Workers reserve a later outbox event when throttled and leave the attempt count untouched.

1. Define the channel sender contract in `internal/notification/application/`. Add `internal/delivery/onesignal/client.go`, payload mapping, response classification and fixture tests. Supply credentials through `internal/config/`.
2. Require the configured application ID and secret when enabling push. Set a fixed trusted endpoint, authenticated TLS, bounded response reads, reusable HTTP connections and a total deadline below the delivery lease.
3. Before the first call, persist a UUID and first-attempt time in PostgreSQL. Map the stored notification into a deterministic request. Never regenerate the key on timeout, process restart or broker redelivery.
4. Send exactly one HTTP submission per worker attempt. Parse the provider response into an acceptance reference or safe error. Avoid automatic client retries that bypass the attempt ledger.
5. Return a typed outcome to the worker. The worker owns the result transaction, retries and ACK. Record acceptance separately from user receipt or read status.

## Failure policy

| Provider result | Decision |
| --- | --- |
| Valid creation response with message ID | Persist `accepted` and provider ID |
| No eligible subscription or invalid target | Record a terminal push failure without retrying and leave the inbox accessible |
| Authentication or certificate failure | Hold the delivery, log a safe error and pause new push attempts for one minute across replicas |
| Rate limit, temporary server error or network uncertainty | Schedule delayed retry with the same key, respecting any provider minimum delay |
| Unclear response after submission | Record uncertainty and retry only within the safe key window |

OneSignal retains notification idempotency keys for [30 days](https://documentation.onesignal.com/reference/idempotent-notification-requests). The adapter holds attempts from day 29 onward, allowing one day of margin. PostgreSQL supplies the original attempt time and the immutable provider key.

## Acceptance checks

- [x] A mock server receives the intended alias, approved fields and a stable UUID. The adapter returns safe error codes.
- [x] Simulate acceptance followed by a lost reply. Retrying uses the original key for the same logical push.
- [x] Verify unknown alias, missing subscription, invalid credentials, 429, 5xx, timeout and expiry of the retry window.
- [ ] In a dedicated test application, verify a consenting test device opens the right inbox item and a signed-out user receives no cross-account data.

## Rate limits and verification

The default is 10 requests per second across replicas sharing PostgreSQL. Set `ONESIGNAL_RATE_LIMIT_PER_SECOND` to an integer from 1 to 150. A provider message ID records acceptance. Device receipts and click tracking are outside this release. Only inbox operations update `read_at`.

**Next stage** [10 · SMTP email](10-email.md)
