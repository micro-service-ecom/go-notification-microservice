package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/application"
	httpapi "notification-service/internal/transport/http"
)

const itemID = "6c173703-10bf-47ed-87f1-334ecbaf31bd"
const markBody = `{"cutoff":"2026-12-18T10:01:00Z"}`

type inboxStub struct{ limit int }

func (s *inboxStub) ListInbox(_ context.Context, owner string, unread bool, _ application.Position, limit int) ([]application.InboxItem, time.Time, error) {
	s.limit = limit
	if owner != "user-123" {
		return nil, time.Time{}, application.ErrUnavailable
	}
	return nil, time.Unix(1, 0).UTC(), nil
}
func (*inboxStub) UnreadCount(context.Context, string) (int64, error) { return 4, nil }
func (*inboxStub) MarkRead(context.Context, string, string) (time.Time, error) {
	return time.Unix(3, 0).UTC(), nil
}
func (*inboxStub) MarkAllRead(context.Context, string, time.Time) (int64, error) { return 1, nil }

func TestInboxHTTP(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	stub := &inboxStub{}
	router := httpapi.NewRouter(config.Config{HTTP: config.DefaultHTTP()}, health.Checks{}, application.Acceptor{}, application.Inbox{Store: stub, CursorKey: key})
	const one = "/" + itemID + "/read"
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		contains                 string
	}{
		{"list", "GET", "", "", 200, `"items":[]`},
		{"maximum", "GET", "?limit=100&unread_only=true", "", 200, `"next_cursor":null`},
		{"count", "GET", "/unread-count", "", 200, `"unread_count":4`},
		{"read", "PATCH", one, "", 200, itemID},
		{"read all", "PATCH", "/read-all", markBody, 200, `"updated_count":1`},
		{"zero limit", "GET", "?limit=0", "", 400, ""},
		{"large limit", "GET", "?limit=101", "", 400, ""},
		{"repeated", "GET", "?limit=1&limit=1", "", 400, ""},
		{"invalid boolean", "GET", "?unread_only=no", "", 400, ""},
		{"unsupported", "GET", "?offset=0", "", 400, ""},
		{"empty cursor", "GET", "?cursor=", "", 400, ""},
		{"invalid cursor", "GET", "?cursor=broken", "", 400, ""},
		{"bad UUID", "PATCH", "/123/read", "", 400, ""},
		{"list override", "GET", "?recipient_id=other", "", 400, ""},
		{"count override", "GET", "/unread-count?recipient_id=other", "", 400, ""},
		{"read override", "PATCH", one + "?recipient_id=other", "", 400, ""},
		{"bulk override", "PATCH", "/read-all?recipient_id=other", markBody, 400, ""},
		{"read body override", "PATCH", one, `{"recipient_id":"other"}`, 400, ""},
		{"bulk body override", "PATCH", "/read-all", `{"cutoff":"2026-12-18T10:01:00Z","recipient_id":"other"}`, 400, ""},
		{"missing cutoff", "PATCH", "/read-all", "{}", 400, ""},
		{"invalid cutoff", "PATCH", "/read-all", `{"cutoff":"invalidZ"}`, 400, ""},
		{"duplicate cutoff", "PATCH", "/read-all", `{"cutoff":"2026-12-18T10:01:00Z","cutoff":"2026-12-18T10:01:00Z"}`, 400, ""},
		{"oversized", "PATCH", "/read-all", strings.Repeat("x", 65537), 413, ""},
		{"read permission only", "PATCH", one, "", 403, ""},
		{"update permission only", "GET", "", "", 403, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api/v1/notifications"+tc.path, strings.NewReader(tc.body))
			req.ContentLength = -1
			setPrincipal(req, "user")
			req.Header.Set("Content-Type", "application/json")
			if tc.name == "read permission only" {
				req.Header.Set("X-PMF-Scopes", application.Read)
			}
			if tc.name == "update permission only" {
				req.Header.Set("X-PMF-Scopes", application.Update)
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tc.status || !json.Valid(res.Body.Bytes()) || res.Header().Get("Cache-Control") != "no-store" || !strings.Contains(res.Body.String(), tc.contains) {
				t.Fatal(res.Code, res.Body.String())
			}
			if tc.name == "list" && stub.limit != 21 || tc.name == "maximum" && stub.limit != 101 {
				t.Fatal("fetch limit", stub.limit)
			}
		})
	}
	router.Drain()
	req := httptest.NewRequest("GET", "/api/v1/notifications", nil)
	setPrincipal(req, "user")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 503 {
		t.Fatal("inbox available during drain")
	}
}
