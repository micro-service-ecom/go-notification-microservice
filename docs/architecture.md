# Notification Service

Startup constructs the readiness service with PostgreSQL and RabbitMQ probes. HTTP handlers translate requests and call application policy for sender authorization. The verified principal carries the caller identity. Stage 05 introduces an acceptance repository with one transaction for receipt, inbox, delivery and outbox writes.

## Follow a request

1. [Bootstrap](../internal/bootstrap/application.go) supplies the database and broker probes.
2. [The router](../internal/transport/http/router.go) selects the method and path. The private listener verifies the peer certificate before serving the request.
3. [HTTP authentication](../internal/transport/http/auth.go) reads the verified principal and calls [application authorization](../internal/notification/application/authorization.go). The application uses plain Go values.
4. The handler writes the result. [Readiness](../internal/health/service.go) runs injected probes under one deadline.

The [create handler](../internal/transport/http/create.go) passes a validated command to [Accept](../internal/notification/application/accept.go). The [PostgreSQL adapter](../internal/postgres/accept.go) reserves or loads a receipt, commits new work and stores only encrypted email destinations. The application defines the operation, PostgreSQL owns its transaction, and bootstrap supplies the concrete adapter. See [Stage 05](implementation/stages/05-acceptance.md).


## Inbox

The [inbox service](../internal/notification/application/inbox.go) binds pagination to the verified user, filter and database cutoff. The [database adapter](../internal/postgres/inbox.go) scopes every operation by recipient and uses the primary database. No queue or provider call is required. [Metadata rules](../internal/notification/domain/metadata.go) restrict new requests and filter historical records. Existing receipts remain replayable using the original fingerprint.

## Background jobs

In development, [provider configuration](../internal/config/providers.go) selects explicit real delivery or the existing simulation. [Channel routing](../internal/delivery/channels.go) sends the stored external ID and generic preview to OneSignal, or the decrypted address and full plain text to Mailtrap Sandbox. The same provider UUID and original attempt time survive retries. Neither adapter writes inbox state.

[Shared limits](../internal/postgres/limits.go) use one PostgreSQL row per channel. A worker that cannot send yet moves just that delivery to a timed outbox event before claiming an attempt. Each worker checks the shared limit again on wakeup. Retry delays from the provider apply to all replicas sharing the database.

[Publisher](../internal/worker/publisher.go) claims due, unresolved events using short PostgreSQL transactions. The [RabbitMQ adapter](../internal/rabbitmq/jobs.go) sends references only. Routed confirms complete a publication under its lease. A consumer can resolve the event before confirmation is recorded.

[Consumers](../internal/worker/consumer.go) call the [delivery service](../internal/notification/application/deliver.go) with manual acknowledgements. The [store](../internal/postgres/deliveries.go) locks the event and claims one current delivery at a time. Provider calls run outside transactions. An expired attempt is recorded as uncertain on redelivery. Retry creation and the current event change commit together. Acknowledgement follows resolution or deduplicated quarantine. A disconnected worker leaves unfinished work for redelivery. Stage 11 covers missing broker messages and operator replay.
