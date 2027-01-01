# Send one email and inspect it in Grafana

This manual walkthrough uses Windows PowerShell, Docker Desktop with Linux containers, Go and the three sibling checkouts. It sends one email to Mailtrap Sandbox, which captures it without delivering it to a real mailbox. The provider call transfers the message to Mailtrap. Use synthetic data and dedicated development credentials.

Use one fresh PowerShell session from the workspace root with no Compose or provider overrides. Run the blocks in order. Stop on any command error. The demo gets fresh database, queue and monitoring projects. Your existing Grafana on port 3000 remains separate. Leave the default host ports 8001, 5433, 5673 and 15673 free. The demo publishes Grafana on 3001 and Envoy on 8001. The local telemetry certificates expire in three hours.

## 1. Prepare credentials

* In `monitoring/.env`, set `GRAFANA_ADMIN_PASSWORD` if missing. Keep your existing password.
* In `notification-service`, copy `.env.example` to `.env.email` once. Supply the four distinct dependency passwords. Replace the placeholders in the following settings in that ignored file. The current real-provider startup validates both providers even for an email-only request. Use a dedicated OneSignal app. No push channel is requested.

```dotenv
APP_ENV=development
FAKE_PROVIDERS=false
REAL_PROVIDERS_ENABLED=true
SMTP_USERNAME=<Mailtrap sandbox username>
SMTP_PASSWORD=<Mailtrap sandbox password>
ONESIGNAL_APP_ID=<development app UUID>
ONESIGNAL_API_KEY=<development app API key>
```

For a local simulation without provider credentials, set `FAKE_PROVIDERS=true` and `REAL_PROVIDERS_ENABLED=false`. In that mode an accepted provider span is simulated and no email reaches Mailtrap.

## 2. Start the private gateway and host agent

These commands use the same temporary certificate layout as the isolated monitoring fixture. Use `monitoring/runbooks/agents.md` for a permanent deployment.

```powershell
Set-Location monitoring
$demo = 'mail-' + [guid]::NewGuid().ToString('N').Substring(0,12)
$dir = Join-Path $env:TEMP $demo
New-Item -ItemType Directory -Path $dir | Out-Null
go run ./tests/agent_certs.go $dir
Rename-Item -LiteralPath "$dir/gateway/cert-key.pem" -NewName key.pem
foreach ($name in 'logs','state','inventory','disk','keys') {
    New-Item -ItemType Directory -Path "$dir/a/$name" | Out-Null
}
$env:GRAFANA_PORT = '3001'
$env:COLLECTOR_MODE = 'gateway'
$env:GATEWAY_PRIVATE_IP = '127.0.0.1'
$env:GATEWAY_TLS_DIR = "$dir/gateway"
$central = @('-p',$demo,'-f','compose.yaml','-f','compose.gateway.yaml','-f','tests/private-gateway.yaml')
docker compose @central up -d --wait --wait-timeout 180

$env:AGENT_DIR = "$dir/a"
$env:DISK_PROBE_DIR = "$dir/a/disk"
$env:HOST_ID = $demo
$env:HOST_NAME = 'mail-demo'
$env:DEPLOYMENT_ENV = 'development'
$env:GATEWAY_ENDPOINT = 'collector:4317'
$env:WORKLOAD_NETWORK = "$demo-workloads"
docker network create --internal $env:WORKLOAD_NETWORK
"services: {}`nnetworks:`n  uplink:`n    external: true`n    name: ${demo}_ingest" |
    Set-Content -Encoding ascii "$dir/uplink.yaml"
$agent = @('-p',"$demo-agent",'-f','compose.agent.yaml','-f',"$dir/uplink.yaml")
docker compose @agent up -d --wait
```

## 3. Start the notification service

Keep the same PowerShell session. The API uses its regular network for SMTP and the private workload network for OTLP. The demo uses fresh keys and a separate database to avoid processing old deliveries.

```powershell
Set-Location ../notification-service
$env:OTEL_TLS_DIR = "$dir/a/app"
$env:OTEL_TRACES_SAMPLER_ARG = '1'
$env:PMF_KEY_DIR = "$dir/a/keys"
$app = @('--env-file','.env.email','-p',"$demo-app",'-f','compose.yaml','-f','compose.telemetry.yaml')
docker build -t pmf-auth-sidecar:1.2.0 ../auth-sidecar
docker compose @app --profile tools build
docker compose @app run --rm devkeys
docker compose @app up -d --wait postgres rabbitmq
docker compose @app run --rm bootstrap
docker compose @app run --rm migrate up
docker compose @app up -d --wait notification-service envoy
Invoke-RestMethod 'http://127.0.0.1:8001/health/ready'
```

## 4. Submit one email

```powershell
$token = docker compose @app run --rm -T devtoken service okr-service
$headers = @{ Authorization = "Bearer $token"; 'Idempotency-Key' = [guid]::NewGuid().ToString() }
$body = @{
    recipient_id = 'demo-user'
    type = 'okr.assigned'
    subject = "Grafana demo $demo"
    body = 'Check the email provider span in Tempo.'
    channels = @('email')
    email = 'demo@example.org'
} | ConvertTo-Json
$api = 'http://127.0.0.1:8001/api/v1/notifications'
$receipt = Invoke-RestMethod -Method Post -Uri $api -Headers $headers -ContentType 'application/json' -Body $body
$receipt.notification_id
```

HTTP 202 confirms storage. Check the matching subject in Mailtrap Sandbox for SMTP acceptance. Retry an ambiguous POST with the same headers and body. Generate a fresh idempotency key only for another notification.

## 5. Inspect the result

Sign in as `admin` at [Grafana Explore](http://127.0.0.1:3001/explore) with the monitoring password. Select the last 15 minutes. Allow 30–60 seconds for export and refresh. Select **Tempo** and run each TraceQL query separately.

```traceql
{ resource.service.name = "notification-service" && name = "notification.http" && span.http.request.method = "POST" }
```

```traceql
{ resource.service.name = "notification-service" && name = "notification.publish" }
```

```traceql
{ resource.service.name = "notification-service" && name = "notification.provider" && span.channel = "email" }
```

Open the provider span and inspect `outcome` and duration. The worker trace includes `notification.consume`. Stage 12C records separate HTTP, publisher and consumer traces. Use the isolated time window for this single request. Cross-queue trace propagation belongs to Stage 12D. Receipt IDs and email addresses are intentionally excluded from telemetry.

Select **Prometheus**. Use these instant queries for cumulative counts in the fresh project. The first counts provider calls and the second counts saved transitions. A retry can produce multiple attempts.

```promql
sum by (outcome) (notification_provider_attempts_total{service_name="notification-service",channel="email"})
```

```promql
sum by (outcome) (notification_channel_transitions_total{service_name="notification-service",channel="email"})
```

For a dashboard, create a new dashboard under **Dashboards**, add a Prometheus panel for each query and a Tempo table panel using the provider query. Save it as **Email delivery**. The provisioned dashboards cover monitoring and hosts. This walkthrough sends metrics and traces only. Loki also requires `monitoring/agent/route_logs.py` as described in `monitoring/runbooks/agents.md`.

## 6. Stop this demo

Run from `notification-service` in the same session. These commands retain the named volumes. Keep the temporary keys private while retaining the database. Close the shell when finished.

```powershell
docker compose @app down
Set-Location ../monitoring
docker compose @agent down
docker compose @central down
docker network rm $env:WORKLOAD_NETWORK
```
