//go:build integration && resilience

package postgres_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"notification-service/internal/rabbitmq"
	"notification-service/internal/testkit"
)

type monitoring struct {
	root, router string
	commands     io.WriteCloser
	events       *bufio.Scanner
}

func (m *monitoring) expect(t *testing.T, command, expected string) {
	t.Helper()
	if command != "" {
		if _, err := io.WriteString(m.commands, command+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	for m.events.Scan() {
		if strings.TrimSpace(m.events.Text()) == expected {
			return
		}
	}
	t.Fatalf("monitoring fixture failed before %s: %v", expected, m.events.Err())
}

func (r *rig) startMonitoring(t *testing.T, offline bool) []string {
	dir, err := filepath.Abs("../../../../monitoring/tests")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	testkit.Run(t, nil, nil, "go", "run", filepath.Join(dir, "agent_certs.go"), root)
	if !offline {
		cmd := exec.Command("python", "-B", filepath.Join(dir, "service.py"), root, r.lab.Network)
		cmd.Env = testkit.Env()
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var diagnostics bytes.Buffer
		cmd.Stderr = &diagnostics
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			input.Close()
			if err := cmd.Wait(); err != nil {
				lines := strings.Split(diagnostics.String(), "\n")
				t.Errorf("monitoring fixture: %v\n%s", err, strings.Join(lines[max(len(lines)-38, 0):], "\n"))
			}
		})
		r.monitor = &monitoring{root, filepath.Join(dir, "..", "agent", "route_logs.py"), input, bufio.NewScanner(output)}
		r.monitor.expect(t, "", "ready")
	}
	return []string{"-v", filepath.Join(root, "a", "app") + ":/otel:ro", "-e", "OTEL_SDK_DISABLED=false",
		"-e", "OTEL_EXPORTER_OTLP_ENDPOINT=https://otel-agent:4317", "-e", "OTEL_EXPORTER_OTLP_CERTIFICATE=/otel/ca.pem",
		"-e", "OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE=/otel/cert.pem", "-e", "OTEL_EXPORTER_OTLP_CLIENT_KEY=/otel/cert-key.pem",
		"-e", "PUBLISH_STALE_CHECK_INTERVAL=2s"}
}

// Follow only the verified API container. The router has no Docker socket.
func (r *rig) followLogs(t *testing.T, id string) {
	t.Helper()
	r.lab.Check(t, id)
	ctx, stop := context.WithCancel(context.Background())
	logs := exec.CommandContext(ctx, "docker", "logs", "--follow", id)
	logs.Env = testkit.Env()
	stream, err := logs.StdoutPipe()
	if err != nil {
		stop()
		t.Fatal(err)
	}
	router := exec.Command("python", "-B", r.monitor.router, filepath.Join(r.monitor.root, "a", "logs"))
	router.Env = testkit.Env()
	router.Stdin = stream
	if err := logs.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	if err := router.Start(); err != nil {
		stop()
		logs.Wait()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop()
		logs.Wait()
		if err := router.Wait(); err != nil {
			t.Error("log router failed", err)
		}
	})
}

func TestServiceTelemetry(t *testing.T) {
	r := newRig(t, 2, "telemetry")
	for i := range r.apps {
		eventually(t, 45*time.Second, "ready", func() bool { return r.readyCode(i) == 200 })
	}
	r.send(t, 0, "discard-this-attribute")
	r.send(t, 1, "two")
	r.send(t, 1, "discard-this-attribute")
	r.done(t, 2)
	r.calls(t, 0)
	// Both processes observe the same single unresolved row, even though two
	// deliveries of a malformed job were durably quarantined and acknowledged.
	for range 2 {
		r.lab.Malformed(t, r.broker, r.pass, rabbitmq.Queue)
	}
	eventually(t, 30*time.Second, "one shared quarantine record", func() bool {
		var n int
		return r.db.QueryRow(t.Context(), "SELECT count(*) FROM notification.quarantine WHERE resolved_at IS NULL").Scan(&n) == nil && n == 1
	})
	for _, id := range r.apps {
		r.lab.Check(t, id)
		data := testkit.Run(t, nil, nil, "docker", "logs", id)
		if bytes.Contains(data, []byte("discard-this-attribute")) || bytes.Contains(data, []byte("test@example.org")) {
			t.Fatal("sensitive data in stdout")
		}
		var record map[string]any
		if err := json.Unmarshal(bytes.SplitN(data, []byte{10}, 2)[0], &record); err != nil {
			t.Fatal(err)
		}
		instance, _ := record["service.instance.id"].(string)
		if uuid.Validate(instance) != nil {
			t.Fatal("missing process identity")
		}
	}
	r.monitor.expect(t, "check", "verified")
	t.Log("verified Prometheus series, Loki logs and Tempo traces for both replicas and Python")
	r.monitor.expect(t, "outage", "offline")
	r.send(t, 0, "offline")
	r.done(t, 3)
	r.monitor.expect(t, "restore", "online")
	r.send(t, 1, "online")
	r.done(t, 4)
	r.calls(t, 0)
	r.monitor.expect(t, "recovered", "recovered")
}
