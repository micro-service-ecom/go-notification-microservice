package httpapi

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"

	"golang.org/x/net/netutil"

	"notification-service/internal/config"
)

// Listen verifies the bind and TLS configuration before any worker can claim work.
func Listen(cfg config.Config) (net.Listener, error) {
	ln, err := net.Listen("tcp", cfg.HTTP.Addr)
	if err != nil {
		return nil, errors.New("cannot bind HTTP_ADDR, check the address and port availability")
	}
	tc, err := serverTLS(cfg.TLS)
	if err != nil {
		ln.Close()
		return nil, err
	}

	slog.Info("notification API listening", "address", ln.Addr().String(), "development", cfg.Development)
	ln = netutil.LimitListener(ln, cfg.HTTP.MaxConnections)
	return tls.NewListener(ln, tc), nil
}

func Run(ctx context.Context, cfg config.Config, router *Router) error {
	ln, err := Listen(cfg)
	if err != nil {
		return err
	}
	return ServeUntil(ctx, context.Background(), ln, cfg.HTTP, router, router.Drain)
}

// Serve owns the listener and drains the handler when ctx is canceled.
func Serve(ctx context.Context, ln net.Listener, h config.HTTP, handler http.Handler, drain func()) error {
	return ServeUntil(ctx, context.Background(), netutil.LimitListener(ln, h.MaxConnections), h, handler, drain)
}

// ServeUntil stops listening on stop and forcibly closes sockets on force.
func ServeUntil(stop, force context.Context, ln net.Listener, h config.HTTP, handler http.Handler, drain func()) error {
	server := &http.Server{
		ErrorLog:          log.New(io.Discard, "", 0),
		Handler:           handler,
		ReadHeaderTimeout: h.ReadHeaderTimeout,
		ReadTimeout:       h.ReadTimeout,
		WriteTimeout:      h.WriteTimeout,
		IdleTimeout:       h.IdleTimeout,
		MaxHeaderBytes:    h.MaxHeaderBytes,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		drain()
		server.Close()
		return err
	case <-stop.Done():
		drain()
		shutdown, cancel := context.WithTimeout(force, h.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
			return err
		}
		err := <-done
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
