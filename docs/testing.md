# Running the checks

## Database safety

Automated tests must never target existing infrastructure. Unit tests use fakes and temporary configuration. Database integration tests start new local Docker containers with random loopback ports, per-run networks and generated credentials. The shared [fixture](../internal/testkit/isolation.go) filters inherited environment settings, verifies resource ownership, checks database identity and removes only its own resources. If Docker is unavailable, the integration run fails. Never substitute a developer URL.

Use `go test -count=1 -tags=integration -run TestDatabaseIsolation ./tests/integration/postgres` to verify the decoy, foreign-resource rejection and migration isolation. This works independently of the test runner. The sibling sidecar integration uses `python tests/run.py` in its own checkout and requires a matching temporary project marker.

[Stage 07A](implementation/stages/07a-resilience.md) adds optional failure and workload tests. Use a dedicated Docker host for high load. Test isolation protects database contents, but concurrent suites can compete for host resources. A hard kill of the coordinator can leave resources behind. Check the exact pmf.test.run label and full Docker IDs before removing leftovers. Do not use global cleanup commands.

Manual development walkthroughs, including POST examples, can write to the configured development database. They are separate from these automated tests.

## Commands

From this checkout, run the following in PowerShell. The package parallelism limit also works on memory-constrained hosts.

```powershell
go mod verify
go test -p 1 -count=1 -json -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
go tool cover -html=coverage.out -o coverage.html
go vet ./...
go build ./...
go test -p 1 -race -count=1 ./...
```

Race checks require a supported Go and C toolchain. Each row in [test.md](../test.md) identifies an executable test or subtest and its source. Run a single unit case with the package and test name in the row.

Run the database suite with Docker available using `go test -count=1 -tags=integration ./tests/integration/postgres/...`. See the [database case descriptions](../tests/integration/postgres/tests.md) and [manual HTTP checks](../docs/verify-offline.md).

### Stage 08 inbox

After the isolation check, use `go test -count=1 -tags=integration -run '^TestStage08Inbox$' ./tests/integration/postgres` to test pagination, ownership, read races, rollback, legacy filtering and unavailable storage. Run `./scripts/test-resilience.ps1 -Profile smoke` to exercise all four inbox routes through Envoy with an isolated user token. Use the full database suite to verify query plans.

### Stages 09 and 10

Run `go test -count=1 ./internal/config ./internal/delivery/... ./internal/notification/application` to check mode validation, generic push payloads, lost replies, SMTP over STARTTLS and MIME encoding. The tests use loopback servers and disposable credentials.

After the isolation check, run `go test -count=1 -tags=integration -run '^TestProviderPacingAndRetryIdentity$' ./tests/integration/postgres` for shared rate limits and retry identity. The [manual provider check](../README.md#onesignal-and-mailtrap-sandbox) is separate and can send a real push.

### Stage 12 replica operations

Run `go test -count=1 ./internal/bootstrap ./internal/health ./internal/supervisor ./internal/worker ./internal/notification/application ./internal/transport/http/...` for cache, cancellation, restart, watchdog and shutdown checks. The clock-driven tests simulate the long deadlines.

After the isolation check, run `./scripts/test-resilience.ps1 -Profile operations`. Two disposable replicas exercise termination during HTTP acceptance, publication, delivery and ACK. A blocked consumer exercises the forced deadline. A separate test injects publisher and worker panics and stalls in a test-only binary and checks replacement generations and the simulated provider ledger. The `all` profile includes both tests.

### Walkthrough

Run `node tests/notification-flow.mjs` with Node 22+ and Chrome or Edge to verify the offline walkthrough simulator. Set `CHROME_BIN` if the executable is outside the default locations. The [browser results](../test.md#interactive-flow-simulator) include simulated Stage 05 behavior. For the running Stage 05 code, follow the [request walkthrough](request-walkthrough.md).

### Stage 12C instrumentation

Run the unit suite and the database isolation decoy first. With the sibling monitoring project available, run the following from notification-service. The telemetry profile starts two independent API/Envoy pairs, a private agent, a Python HTTP probe, a gateway and stores. It uses disposable credentials, fake providers and verified per-run Docker resources.

```powershell
./scripts/test-resilience.ps1 -Profile telemetry
foreach ($mode in 'off','offline','on') {
    ./scripts/test-resilience.ps1 -Profile load -Workload smoke -Telemetry $mode
    ./scripts/test-resilience.ps1 -Profile load -Workload baseline -Telemetry $mode
}
docker build -f tests/race.Dockerfile --build-arg "RUN_ID=$([guid]::NewGuid())" .
```

Run profiles serially. The offline mode enables export with no agent. Compare acceptance, replay, delivery, throughput, CPU, memory and drain times across modes. Scale up only with stable backlog and reconciled outcomes. For a 30-minute soak, pass `-Workload soak -SustainableRate N` with the measured stable rate. The fixture offers 80% of that rate. Keep high-capacity profiles on a dedicated runner.
