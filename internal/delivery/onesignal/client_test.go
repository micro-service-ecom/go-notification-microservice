package onesignal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"notification-service/internal/config"
	"strings"
	"sync"
	"testing"
	"time"

	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrivatePushAndLostReply(t *testing.T) {
	const key = "00112233-4455-4677-8899-aabbccddeeff"
	r := app.SendRequest{FirstAttempt: time.Now(), Key: key, Recipient: "001", Notification: "item", Subject: "private", Body: "private", Email: "private"}
	seen := map[string]int{}
	var mu sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		var got struct {
			App            string              `json:"app_id"`
			Key            string              `json:"idempotency_key"`
			Aliases        map[string][]string `json:"include_aliases"`
			Target         string              `json:"target_channel"`
			Contents, Data map[string]string
		}
		if json.Unmarshal(raw, &got) != nil || got.App != "test" || got.Key != key || got.Target != "push" || len(got.Aliases) != 1 || strings.Join(got.Aliases["external_id"], ",") != "001" || got.Contents["en"] != "You have a new notification" || got.Data["notification_id"] != "item" || len(got.Data) != 1 || strings.Contains(string(raw), "private") || req.Header.Get("Authorization") != "Key test-key" || req.Method != "POST" {
			t.Error("unexpected push request")
		}
		mu.Lock()
		defer mu.Unlock()
		seen[got.Key]++
		if seen[got.Key] == 1 {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `{"id":"eac0240f-699b-4f09-bc94-c5f1a993e22d"}`)
	}))
	defer server.Close()
	c := New("test", "test-key", config.PushOptions{Window: 29 * 24 * time.Hour})
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != endpoint {
			t.Error("wrong endpoint")
		}
		req.URL, _ = url.Parse(server.URL)
		return server.Client().Transport.RoundTrip(req)
	})
	if x := c.Send(t.Context(), r); x.Outcome != domain.Uncertain {
		t.Fatal(x)
	}
	if x := c.Send(t.Context(), r); x.Outcome != domain.Accepted || x.Reference != "eac0240f-699b-4f09-bc94-c5f1a993e22d" {
		t.Fatal(x)
	}
	r.FirstAttempt = time.Now().Add(-29 * 24 * time.Hour)
	if x := c.Send(t.Context(), r); !x.Hold {
		t.Fatal("expired key replayed")
	}
	server.CloseClientConnections()
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[key] != 2 {
		t.Fatal("unexpected key or request count")
	}
}

func TestPushOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		reply   string
		outcome domain.Outcome
		hold    bool
	}{
		{"unsubscribed", 200, `{"id":"","errors":["All included players are not subscribed"]}`, domain.Rejected, false},
		{"unknown alias", 200, `{"errors":{"invalid_aliases":{"external_id":["missing"]}}}`, domain.Rejected, false},
		{"auth", 401, "secret", domain.Rejected, true}, {"app", 403, "", domain.Rejected, true},
		{"rate", 429, "", domain.Temporary, false}, {"server", 503, "", domain.Temporary, false},
		{"bad request", 400, "", domain.Rejected, false}, {"redirect", 307, "", domain.Rejected, true},
		{"malformed", 200, "{}", domain.Uncertain, false}, {"limit", 200, strings.Repeat("x", maxReply+1), domain.Uncertain, false},
		{"invalid message id", 200, `{"id":"unexpected"}`, domain.Uncertain, false},
		{"incomplete reply", 200, `{"errors":null}`, domain.Uncertain, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New("test", "test", config.PushOptions{Window: 29 * 24 * time.Hour})
			calls := 0
			c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {"120"}, "Location": {"https://invalid.test"}}, Body: io.NopCloser(strings.NewReader(tc.reply)), Request: req}, nil
			})
			x := c.Send(t.Context(), app.SendRequest{FirstAttempt: time.Now()})
			if x.Outcome != tc.outcome || x.Hold != tc.hold || calls != 1 || strings.Contains(x.Code, "secret") || tc.status == 429 && x.RetryAfter != 120*time.Second {
				t.Fatal(x, calls)
			}
		})
	}
	if d := retryDelay(time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)); d < 58*time.Second || d > time.Minute {
		t.Fatal(d)
	}
}

func TestPushTimeoutIsUncertain(t *testing.T) {
	c := New("test", "test", config.PushOptions{Window: 29 * 24 * time.Hour})
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	r := c.Send(ctx, app.SendRequest{FirstAttempt: time.Now()})
	if r.Outcome != domain.Uncertain || r.Status(1, 6) != "retry_wait" {
		t.Fatal(r)
	}
}
