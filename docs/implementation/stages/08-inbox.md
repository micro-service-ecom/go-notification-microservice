# 08 · Persistent inbox and read state

[All stages](../README.md) · [Previous](07-worker.md) · [Next](09-push.md)

**Implemented** — A notification is visible to its owner as soon as the creation transaction commits. All four routes work independently of delivery providers and RabbitMQ. See the [test report](../../../test.md).

## Agreed decisions

| Area | Decision |
| --- | --- |
| Metadata (1B) | The notification service approves keys per notification type. All senders use the same string-to-string object format. |
| Read-all (2A, 3B) | Cover the entire inbox through the server's UTC cutoff. Reuse that cutoff on retries. |
| Retention (4A) | Keep inbox entries indefinitely. No automatic deletion. |
| Pagination (5A) | Use a cursor with 20 items by default and a maximum of 100. |
| Ownership (6A, 7B) | Match the verified user ID exactly to `recipient_id`. Use one identity namespace per deployment. Reject identity overrides with 400. |
| Read state (8A) | Support marking one item or all items as read. Exclude marking unread and deleting items. |

## Metadata approval

Sending teams propose keys and explain how the client uses each value. Notification service maintainers review and approve the allowlist in code.

### Approved metadata fields

The [metadata policy](../../../internal/notification/domain/metadata.go) enforces these mappings on creation and retrieval.

| Notification type | Allowed keys when linking to an item | What the client opens |
| --- | --- | --- |
| `okr.assigned` | `objective_id` | The assigned objective |
| `okr.updated` | `objective_id` | The updated objective |
| `key_result.assigned` | `objective_id`, `key_result_id` | The assigned key result within its objective |
| `comment.added` | `objective_id`, `comment_id` | The specific comment on the objective |
| `review.requested` | `review_id` | The requested review |

Metadata remains optional. Omit it or send `{}` for an inbox item without a link. For a link, send the complete set of keys in the matching row. Each value is a nonblank string ID. Match type and key names exactly. Reject partial sets, extra keys or blank IDs with 422 on new requests.

The client is expected to open an objective by ID alone. The allowlist omits `cycle_id`. The client builds the route from the IDs. The destination service checks the user's current access when the link opens.

### Enforcement

- On creation, enforce the [Stage 05 structure and size limits](05-acceptance.md#request-and-response-contract) and reject unapproved keys with 422 before storing a new notification. A type without an allowlist accepts omitted or empty metadata only. Preserve matching replays of existing receipts.
- On reads, return only keys on the current allowlist, including for older rows. Return `{}` if the remaining fields do not form a complete, valid link.
- Senders must keep sensitive and internal data out of values, even under approved keys. Keep email addresses, delivery attempts, provider references and internal routing information private.

## HTTP contract

All paths below use `/api/v1/notifications` as the base. Every route requires a user JWT. Derive ownership from the verified subject only. Return private responses with `Cache-Control: no-store`.

| Request | Result |
| --- | --- |
| `GET` with optional `limit`, `cursor` and `unread_only` | 200 with `items`, nullable `next_cursor` and `cutoff` |
| `GET /unread-count` | 200 with integer `unread_count` |
| `PATCH /{id}/read` | 200 with the item ID and the original `read_at` timestamp |
| `PATCH /read-all` with required JSON field `cutoff` | 200 with `updated_count` and the applied `cutoff` |

One list response might look like this.

```json
{
  "items": [{
    "id": "6c173703-10bf-47ed-87f1-334ecbaf31bd",
    "type": "okr.assigned",
    "subject": "You have a new objective",
    "body": "Review the quarterly retention objective.",
    "metadata": {"objective_id": "obj-17"},
    "created_at": "2026-12-18T10:00:00Z",
    "read_at": null
  }],
  "next_cursor": null,
  "cutoff": "2026-12-18T10:01:00Z"
}
```

To fetch another page, pass the returned `next_cursor` as `cursor` and keep the same `unread_only` value. A null cursor means the list has ended. Invalid cursors return 400. Restart from the first page if the signing key changes.

### Mark all as read

On the first page, the server uses PostgreSQL time to issue an RFC 3339 UTC timestamp, even for an empty inbox. Carry the same cutoff in the protected cursor across pages. A refresh starts a new list with a fresh cutoff.

For `PATCH /read-all`, the client copies the list cutoff unchanged into the request body and reuses it on retries.

```json
{"cutoff":"2026-12-18T10:01:00Z"}
```

Update every unread row owned by the user with `created_at <= cutoff`, including rows outside the current page or filter. Preserve existing read times. Return the number of rows changed by this request, which can be zero on retry. The cutoff applies to creation time. A transaction that commits later with an earlier creation time may qualify. Read state is independent of email opens and push delivery.

## Implementation and configuration

Enable the protected inbox routes in both environments through `deploy/routes.json`. Mount `INBOX_CURSOR_KEY_FILE` with the same 32 random bytes on each replica. For existing development keys, use `docker compose run --rm devkeys --cursor-only` once after rebuilding the tools. See [setup](../../../README.md#run-locally).

1. `internal/transport/http/inbox.go` accepts only the documented query fields and requires a UTC cutoff ending in `Z` for read-all. Send no body on the other inbox routes. Return 400 for an invalid cursor or ID, or a missing, malformed or future cutoff.
2. `internal/notification/application/inbox.go` validates UUIDs and page bounds. `cursor.go` authenticates the position and cutoff with HMAC-SHA256 bound to the owner and unread filter. Pass the owner explicitly to all repository methods. Reject user overrides, including query fields like `recipient_id`.
3. `internal/postgres/inbox.go` filters by recipient and orders newest first by `created_at` and `id`. Fetch one extra row to detect the next page. The application encodes the last returned pair and filters metadata before responding.
4. Count unread rows with the owner’s partial index. Read from the primary for read-after-write consistency. The count and list can reflect different instants when updates race.
5. Mark one item read only when `read_at` is null. If already read, return its original timestamp. Return the same 404 for missing and foreign items.
6. Apply read-all in one bounded operation using the verified owner and the supplied cutoff. Compare the cutoff with database time.

## Scale and failure behavior

Avoid deep offsets and a separate count query on every page. Measure large inboxes and the cost of marking many rows. If write durations exceed the request budget, design a separate resumable bulk operation with explicit completion semantics before changing this endpoint. Use a database timeout and return a retryable 503 on unavailable storage. Partial writes must roll back.

## Acceptance checks

- [x] User A cannot list, count or mutate user B’s entries, including through a copied cursor or guessed UUID.
- [x] Identity overrides such as `?recipient_id=other` return 400 on every inbox route.
- [x] For each approved type, accept empty metadata or the complete set of IDs. Reject partial sets, blank IDs, extra keys and keys from another type. Unknown types accept only omitted or empty metadata.
- [x] Filter legacy rows and verify previously accepted identical requests still return the original receipt.
- [x] All pages share one cutoff. Read-all covers unseen pages and rejects missing, malformed and future cutoffs.
- [x] Equal timestamps, intervening inserts and the final empty page do not duplicate results in a stable data set. New items appear on refresh.
- [x] Concurrent read operations preserve the first read time. A retry of read-all with the original cutoff leaves newer rows alone.
- [x] Verify unread-only filtering, empty inbox, counts before and after mutations, invalid inputs and provider downtime.
- [x] Inspect list, count and mark-all plans for a heavily used account and confirm no provider data leaks.

**Next stage** [09 · OneSignal push notifications](09-push.md)
