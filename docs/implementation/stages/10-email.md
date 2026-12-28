# 10 · SMTP email

[All stages](../README.md) · [Previous](09-push.md) · [Next](11-recovery.md)

**Goal** — Submit one plain-text message to a configured SMTP relay for each requested email delivery. Requires the validated address from stage 05 and the worker outcome contract from stage 07.

## Message and trust contract

The trusted sending service supplies the address, subject and finished body. It is responsible for matching the address to the recipient and having permission to send. Restrict email creation to approved services. Each delivery has one envelope recipient. The notification service controls the sender, reply policy, relay host and credentials.

| Field | Sandbox handling |
| --- | --- |
| Envelope recipient and `To` | Parse one mailbox. Reject extra addresses and CR/LF injection. |
| `From` | Fixed configured sender, default `no-reply@example.com` |
| `Subject` and body | Encode headers correctly and send UTF-8 plain text with MIME headers |
| `Message-ID` | Stable value derived from the stored provider UUID and sender domain |
| `Date` | Persist the original message date for repeat submissions |

Never accept arbitrary relay URLs, attachment paths, additional headers, CC or BCC. Keep addresses and content out of queue payloads and logs.

## Implementation

Follow the [development setup](../../../README.md#onesignal-and-mailtrap-sandbox) to use Mailtrap Sandbox. The [SMTP adapter](../../../internal/delivery/smtp/client.go) requires STARTTLS and authenticates only after verifying the server certificate. Schema 6 spaces email attempts by `SMTP_MIN_INTERVAL` across replicas, defaulting to 10 seconds.

1. `internal/config/` validates host, port, TLS mode, sender, credentials and timeouts when email is enabled. Use [Mailtrap Email Sandbox](https://docs.mailtrap.io/email-sandbox/overview) for development and manual SMTP verification. Keep automated tests on an isolated local mail sink.
2. `internal/delivery/smtp/message.go` builds a deterministic message from the stored notification and stable delivery identity. Test Unicode, newlines, dot-stuffing and size boundaries.
3. `internal/delivery/smtp/client.go` establishes authenticated transport with certificate verification and mandatory TLS in production. Apply connection, command and overall deadlines within the worker lease. Abort on TLS downgrade or authentication errors.
4. Submit the envelope, recipient and data. Capture the final reply after the message data and record the SMTP phase reached. Classify the result before closing the connection. A later failure during QUIT does not erase an observed acceptance.
5. `internal/notification/application/` passes the typed outcome to the same delivery transaction and ACK rules used by push. Record a safe reply category and provider reference when available.

## Handling uncertainty

| Observation | Action |
| --- | --- |
| Final success reply after message data | Mark relay acceptance. Mailbox delivery remains unknown. |
| Temporary 4xx reply or connection error before submission | Retry with backoff within the attempt budget |
| Permanent recipient rejection | Record terminal rejection for email alone |
| Missing STARTTLS, untrusted certificate or permanent authentication or sender failure | Hold the delivery, log a safe error and pause new email attempts for one minute across replicas |
| Disconnect after data or crash before persisting the final reply | Record uncertainty and apply the approved duplicate policy |

[SMTP timeout guidance in RFC 5321](https://www.rfc-editor.org/rfc/rfc5321#section-4.5.3.2) describes the duplicate risk. The worker retries uncertain submissions within the attempt budget. A stable Message-ID aids investigation but cannot guarantee deduplication.

## Scale and acceptance checks

Start with bounded sends and no shared concurrent SMTP session. Respect relay quotas across replicas. Reuse healthy connections only after measuring handshake overhead. Set provider deadlines and defer retry waits to PostgreSQL so a slow relay cannot occupy the worker indefinitely.

- [x] A local mail sink receives one message with the approved sender, exact recipient, stable Message-ID and correct Unicode text.
- [ ] For a manual check, send a test message and verify its recipient, subject and body in the Mailtrap Sandbox inbox or API. This confirms sandbox capture only. The sandbox does not deliver the message to the intended recipient.
- [x] Reject header injection, multiple recipients, untrusted certificates and missing credentials before transmitting sensitive data.
- [x] Simulate 4xx, 5xx, lost final reply and post-acceptance disconnect. Exercise crash recovery with simulated senders.
- [x] Verify that a failed channel leaves the successful channel and inbox entry intact.

## Decisions for review

Choose a production relay, sender domain, TLS mode, quota and duplicate policy before live traffic. Agree who handles bounces, suppression and sender-domain setup. Inbound bounce processing is outside the first release.

**Next stage** [11 · Retries, backoff and recovery](11-recovery.md)
