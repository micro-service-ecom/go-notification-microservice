//go:build integration && resilience

package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"notification-service/internal/testkit"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Arm all replicas, then identify which replica actually owns this operation.
func (r *rig) armAll(t *testing.T, point string) {
	for _, dir := range r.probes {
		write(t, filepath.Join(dir, "hit"), "")
		write(t, filepath.Join(dir, "arm"), point)
	}
}

func (r *rig) owner(t *testing.T, point string) int {
	index := -1
	eventually(t, 30*time.Second, point, func() bool {
		for i, dir := range r.probes {
			hit, _ := os.ReadFile(filepath.Join(dir, "hit"))
			if string(hit) == point {
				index = i
				return true
			}
		}
		return false
	})
	return index
}

func (r *rig) readyCode(i int) int {
	res, err := client.Get(r.addresses[i] + "/health/ready")
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	return res.StatusCode
}

func TestGracefulReplicaReplacement(t *testing.T) {
	r := newRig(t, 2, "operations")
	r.send(t, 0, "warmup")
	n := 1
	r.done(t, n)
	for _, point := range []string{"before_commit", "sent", "confirmed", "before_provider", "accepted", "between", "resolved", "received"} {
		if !t.Run(point, func(t *testing.T) {
			r.armAll(t, point)
			response := make(chan int, 1)
			go func() { code, _ := r.post(0, "drain-"+point); response <- code }()
			i := r.owner(t, point)
			app := r.apps[i]
			eventually(t, 5*time.Second, "ready before signal", func() bool { return r.readyCode(i) == 200 })
			r.lab.Check(t, app)
			start := time.Now()
			testkit.Run(t, nil, nil, "docker", "kill", "--signal=TERM", app)
			eventually(t, 2*time.Second, "failed readiness", func() bool { return r.readyCode(i) == 503 })
			res, err := client.Get(r.addresses[i] + "/health/live")
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatal("liveness failed during propagation")
			}
			if status, _ := r.post(i, "after-drain"); status != 503 {
				t.Fatalf("accepted traffic during drain: %d", status)
			}
			forced := point == "received"
			// Leave only the selected replica hung for the forced deadline case.
			for j, dir := range r.probes {
				if j != i || !forced {
					write(t, filepath.Join(dir, "arm"), "")
				}
			}
			if status := <-response; status != 202 {
				t.Fatalf("in-flight request: %d", status)
			}
			r.send(t, 1-i, "replacement-"+point)
			n += 2
			r.lab.Check(t, app)
			deadline, cancel := context.WithDeadline(t.Context(), start.Add(12*time.Second))
			defer cancel()
			out, err := testkit.Command(deadline, nil, nil, "docker", "wait", app)
			if err != nil {
				t.Fatal("replica failed to exit within budget", err)
			}
			status := strings.TrimSpace(string(out))
			elapsed := time.Since(start)
			t.Logf("replica %d exited in %v with status %s", i, elapsed, status)
			if elapsed > 12*time.Second || (!forced && status != "0") || (forced && (status != "1" || elapsed < 6*time.Second)) {
				t.Fatalf("unexpected exit after %v: %s", elapsed, status)
			}
			r.armAll(t, "")
			r.done(t, n)
			r.calls(t, 0)
			r.action(t, app, "start")
			r.live(t, i)
		}) {
			break
		}
	}
}

// Match bounded lifecycle fields without printing container logs or credentials.
func (r *rig) hasLog(t *testing.T, component string, fields ...string) bool {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "docker", "logs", r.apps[0])
	cmd.Env = testkit.Env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	for _, line := range bytes.Split(out, []byte{10}) {
		var record map[string]any
		if json.Unmarshal(line, &record) != nil || record["component"] != component {
			continue
		}
		match := true
		for _, field := range fields {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				key, value = "event", "worker.start"
			}
			match = match && fmt.Sprint(record[key]) == value
		}
		if match {
			return true
		}
	}
	return false
}

func TestComponentRestart(t *testing.T) {
	r := newRig(t, 1, "supervision")
	r.send(t, 0, "warmup")
	r.done(t, 1)
	r.lab.Check(t, r.apps[0])
	n := 1
	for _, scenario := range []struct{ point, component string }{
		{"received", "worker-1"}, {"claimed", "publisher"},
	} {
		for _, mode := range []string{"panic", "stall"} {
			if !t.Run(scenario.component+"-"+mode, func(t *testing.T) {
				point := scenario.point
				reason, generation := "operation_timeout", "generation=3"
				if mode == "panic" {
					point = "panic:" + point
					reason, generation = "panic", "generation=2"
				}
				r.armAll(t, point)
				n++
				r.send(t, 0, fmt.Sprintf("component-%d", n))
				r.owner(t, scenario.point)
				if mode == "stall" {
					eventually(t, 15*time.Second, "stuck after cancellation", func() bool {
						return r.hasLog(t, scenario.component, "state=stuck", "reason=cancel_timeout")
					})
					if !r.hasLog(t, scenario.component, "state=stalled") || r.hasLog(t, scenario.component, "component started", generation) {
						t.Fatal("missing stall or overlapping replacement")
					}
					if r.readyCode(0) != 200 {
						t.Fatal("stuck component took down API")
					}
				}
				r.armAll(t, "")
				eventually(t, 15*time.Second, "replacement generation", func() bool {
					return r.hasLog(t, scenario.component, "component started", generation)
				})
				if !r.hasLog(t, scenario.component, "state=restarting", "reason="+reason) {
					t.Fatal("missing restart reason")
				}
				r.done(t, n)
				r.calls(t, 0)
				if r.readyCode(0) != 200 {
					t.Fatal("component failure took down API")
				}
			}) {
				return
			}
		}
	}
}
