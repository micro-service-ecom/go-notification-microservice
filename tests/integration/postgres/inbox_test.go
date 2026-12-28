//go:build integration

package postgres_test

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	"notification-service/internal/postgres"
	httpapi "notification-service/internal/transport/http"
)

func TestStage08Inbox(t *testing.T) {
	c, _, pool, keys := acceptanceFixture(t)
	c.migrate(t, "version 5", "up")
	admin := c.connect(t, "postgres", "postgres")
	accept := application.Acceptor{Store: postgres.NewAcceptance(pool, keys, 1<<30)}
	key := make([]byte, 32)
	rand.Read(key)
	reader := application.Inbox{Store: pool, CursorKey: key}
	router := httpapi.NewRouter(config.Config{HTTP: config.DefaultHTTP()}, health.Checks{}, accept, reader)
	request := func(user, method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/notifications"+path, strings.NewReader(body))
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
		r.Header.Set("X-PMF-Principal-Type", "user")
		r.Header.Set("X-PMF-Principal-ID", user)
		r.Header.Set("X-PMF-Scopes", "notifications:read notifications:update")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	page := func(query string) application.Page {
		t.Helper()
		raw := request("001", "GET", query, "", 200)
		var p application.Page
		if json.Unmarshal([]byte(raw), &p) != nil || p.Cutoff.IsZero() || p.Items == nil || strings.Contains(raw, "private") || strings.Contains(raw, "recipient_id") || strings.Contains(raw, "source_service") {
			t.Fatal(raw)
		}
		return p
	}
	create := func(user string) string {
		t.Helper()
		id, err := accept.Accept(t.Context(), application.Request{Source: "okr", Key: rand.Text(), Notification: domain.Notification{
			RecipientID: user, Type: "okr.assigned", Subject: "title", Body: "body", Metadata: map[string]string{"objective_id": "7"}, Channels: []string{"push"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if p := page(""); len(p.Items) != 0 || p.Next != nil {
		t.Fatal(p)
	}
	foreign := create("1")
	for range 3 {
		create("001")
	}
	sql(t, admin, `UPDATE notification.notifications SET created_at=now()-interval '1 minute',
 metadata=metadata || '{"hidden":"private"}'::jsonb WHERE recipient_id='001'`)
	first := page("?limit=1")
	if first.Next == nil || len(first.Items) != 1 || first.Items[0].Metadata["objective_id"] != "7" {
		t.Fatal(first)
	}
	id := first.Items[0].ID
	request("1", "GET", "?cursor="+*first.Next, "", 400)
	request("001", "PATCH", "/"+foreign+"/read", "", 404)
	request("001", "PATCH", "/00000000-0000-0000-0000-000000000000/read", "", 404)
	newID := create("001")
	last := page("?cursor=" + *first.Next)
	if last.Next != nil || len(last.Items) != 2 || !last.Cutoff.Equal(first.Cutoff) || !(id > last.Items[0].ID && last.Items[0].ID > last.Items[1].ID) {
		t.Fatal(last)
	}
	if !strings.Contains(request("001", "GET", "/unread-count", "", 200), `"unread_count":4`) {
		t.Fatal("wrong count")
	}
	t.Run("concurrent read preserves first timestamp", func(t *testing.T) {
		type result struct {
			at  time.Time
			err error
		}
		ch := make(chan result, 8)
		for range cap(ch) {
			go func() { at, err := reader.Read(t.Context(), "001", id); ch <- result{at, err} }()
		}
		var firstRead time.Time
		for range cap(ch) {
			r := <-ch
			if r.err != nil || r.at.IsZero() || !firstRead.IsZero() && !firstRead.Equal(r.at) {
				t.Fatal(r)
			}
			firstRead = r.at
		}
		raw := request("001", "PATCH", "/"+id+"/read", "", 200)
		if !strings.Contains(raw, id) || !strings.Contains(raw, firstRead.Format(time.RFC3339Nano)) {
			t.Fatal(raw)
		}
	})
	body := fmt.Sprintf(`{"cutoff":%q}`, first.Cutoff.Format(time.RFC3339Nano))
	request("001", "PATCH", "/read-all", `{"cutoff":"9999-01-01T00:00:00Z"}`, 400)
	t.Run("failed bulk update rolls back", func(t *testing.T) {
		sql(t, admin, `CREATE FUNCTION notification.abort_bulk() RETURNS trigger LANGUAGE plpgsql AS $$
    BEGIN RAISE EXCEPTION 'private'; END $$;
    CREATE TRIGGER abort_bulk AFTER UPDATE ON notification.notifications FOR EACH STATEMENT EXECUTE FUNCTION notification.abort_bulk()`)
		defer sql(t, admin, "DROP TRIGGER abort_bulk ON notification.notifications")
		if strings.Contains(request("001", "PATCH", "/read-all", body, 503), "private") {
			t.Fatal("leaked database error")
		}
		check(t, admin, `SELECT count(*)=3 FROM notification.notifications WHERE recipient_id='001' AND read_at IS NULL`)
	})
	for _, want := range []int{2, 0} {
		raw := request("001", "PATCH", "/read-all", body, 200)
		if !strings.Contains(raw, fmt.Sprintf(`"updated_count":%d`, want)) || !strings.Contains(raw, first.Cutoff.Format(time.RFC3339Nano)) {
			t.Fatal(raw)
		}
	}
	if p := page("?unread_only=true"); len(p.Items) != 1 || p.Items[0].ID != newID {
		t.Fatal(p)
	}
	if !strings.Contains(request("1", "GET", "/unread-count", "", 200), `"unread_count":1`) {
		t.Fatal("changed foreign inbox")
	}
	check(t, admin, `SELECT count(*)=4 FROM notification.deliveries d JOIN notification.notifications n ON n.id=d.notification_id WHERE n.recipient_id='001' AND d.status='pending'`)
	t.Run("invalid metadata never reserves a key", func(t *testing.T) {
		req := application.Request{Source: "okr", Key: "invalid", Notification: domain.Notification{Type: "other", RecipientID: "001", Subject: "title", Body: "body", Channels: []string{}, Metadata: map[string]string{"hidden": "private"}}}
		if _, err := accept.Accept(t.Context(), req); err == nil {
			t.Fatal("accepted invalid metadata")
		}
		check(t, admin, "SELECT NOT EXISTS(SELECT FROM notification.receipts WHERE idempotency_key='invalid')")
	})
	pool.Close()
	request("001", "GET", "", "", 503)
	request("001", "GET", "/unread-count", "", 503)
	request("001", "PATCH", "/"+id+"/read", "", 503)
	request("001", "PATCH", "/read-all", body, 503)
}
