package httpapi

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"notification-service/internal/notification/application"
)

type inboxAPI struct{ inbox application.Inbox }

func inboxResult(w http.ResponseWriter, value any, err error) {
	switch {
	case errors.Is(err, application.ErrInboxInput):
		fail(w, 400)
	case errors.Is(err, application.ErrItemMissing):
		fail(w, 404)
	case err != nil:
		fail(w, 503)
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(value)
	}
}

func inboxOwner(r *http.Request) string {
	p, _ := PrincipalFromContext(r.Context())
	return p.ID
}

func emptyBody(w http.ResponseWriter, r *http.Request) bool {
	body, ok := readBody(w, r)
	if !ok {
		return false
	}
	if len(body) > 0 {
		fail(w, 400)
		return false
	}
	return true
}

func listQuery(raw string) (url.Values, int, bool) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, 0, false
	}
	limit := 20
	for name, values := range q {
		if len(values) != 1 || values[0] == "" {
			return nil, 0, false
		}
		switch name {
		case "limit":
			limit, err = strconv.Atoi(values[0])
			if err != nil || limit < 1 || limit > 100 {
				return nil, 0, false
			}
		case "unread_only":
			if values[0] != "true" && values[0] != "false" {
				return nil, 0, false
			}
		case "cursor":
		default:
			return nil, 0, false
		}
	}
	return q, limit, true
}

func (a inboxAPI) list(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	q, limit, ok := listQuery(r.URL.RawQuery)
	if !ok {
		fail(w, 400)
		return
	}
	page, err := a.inbox.List(r.Context(), inboxOwner(r), q.Get("unread_only") == "true", q.Get("cursor"), limit)
	inboxResult(w, page, err)
}

func (a inboxAPI) count(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		fail(w, 400)
		return
	}
	if !emptyBody(w, r) {
		return
	}
	count, err := a.inbox.Count(r.Context(), inboxOwner(r))
	inboxResult(w, map[string]int64{"unread_count": count}, err)
}

func (a inboxAPI) read(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		fail(w, 400)
		return
	}
	if !emptyBody(w, r) {
		return
	}
	id := strings.ToLower(r.PathValue("id"))
	read, err := a.inbox.Read(r.Context(), inboxOwner(r), id)
	inboxResult(w, map[string]any{"id": id, "read_at": read.UTC()}, err)
}

func (a inboxAPI) readAll(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		fail(w, 400)
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var data struct {
		Cutoff string `json:"cutoff"`
	}
	if jsonv2.Unmarshal(body, &data, jsonv2.RejectUnknownMembers(true)) != nil || !strings.HasSuffix(data.Cutoff, "Z") {
		fail(w, 400)
		return
	}
	cutoff, err := time.Parse(time.RFC3339Nano, data.Cutoff)
	if err != nil {
		fail(w, 400)
		return
	}
	count, err := a.inbox.ReadAll(r.Context(), inboxOwner(r), cutoff)
	inboxResult(w, map[string]any{"updated_count": count, "cutoff": cutoff}, err)
}
