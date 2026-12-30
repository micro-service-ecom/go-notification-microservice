package httpapi

import (
	"io"
	"net/http"
	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/application"
	"sync/atomic"
)

type Router struct {
	http.Handler
	draining atomic.Bool
	probes   *health.Cache
}

func (r *Router) Drain() {
	r.draining.Store(true)
	if r.probes != nil {
		r.probes.Drain()
	}
}

// NewRouterWithChecks lets callers supply independent dependency probes.
func NewRouterWithChecks(cfg config.Config, checks health.Checks) *Router {
	return NewRouter(cfg, checks, application.Acceptor{}, application.Inbox{})
}

func NewRouter(cfg config.Config, checks health.Checks, service acceptor, reader application.Inbox) *Router {
	router := &Router{probes: health.NewCache(checks)}
	mux := http.NewServeMux()
	// Explicit fallbacks keep routing errors in the same JSON format as handler errors.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404) })
	methods := map[string]string{}
	register := func(method, path string, handler http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, handler)
		if methods[path] != "" {
			methods[path] += ", "
		}
		methods[path] += method
		if method == "GET" {
			methods[path] += ", HEAD"
		}
	}
	register("GET", "/health/live", text(200, "Alive"))
	register("GET", "/health/ready", router.readiness(router.probes))
	slots := make(chan struct{}, cfg.HTTP.MaxInFlight)
	const inbox = "/api/v1/notifications"
	create := Deadline(cfg.HTTP.RequestTimeout, router.create(service))
	register("POST", inbox, Guard(slots, int64(cfg.HTTP.MaxBodyBytes), requirePrincipal(cfg.AllowedSenders, application.Send, create)))
	if cfg.Development {
		register("GET", "/{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"message":"Hello, world!"}`)
		})
	}
	route := func(method, path, permission string, handler http.HandlerFunc) {
		protected := Guard(slots, int64(cfg.HTTP.MaxBodyBytes), requirePrincipal(cfg.AllowedSenders, permission, Deadline(cfg.HTTP.RequestTimeout, handler)))
		register(method, inbox+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if router.draining.Load() {
				fail(w, 503)
				return
			}
			protected(w, r)
		})
	}
	api := inboxAPI{reader}
	route("GET", "", application.Read, api.list)
	route("GET", "/unread-count", application.Read, api.count)
	route("PATCH", "/{id}/read", application.Update, api.read)
	route("PATCH", "/read-all", application.Update, api.readAll)
	for path, allow := range methods {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", allow)
			fail(w, 405)
		})
	}
	router.Handler = Observe(mux)
	return router
}
