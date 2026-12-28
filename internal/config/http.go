package config

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type HTTP struct {
	Addr              string        // API listener
	ReadHeaderTimeout time.Duration // Receive headers
	ReadTimeout       time.Duration // Read request
	WriteTimeout      time.Duration // Write response
	IdleTimeout       time.Duration // Idle connection lifetime
	RequestTimeout    time.Duration // Handler budget
	ShutdownTimeout   time.Duration // Graceful drain budget
	MaxHeaderBytes    int           // Header size limit
	MaxBodyBytes      int           // Payload size limit
	MaxConnections    int           // Open connection limit
	MaxInFlight       int           // Active request limit
}

func DefaultHTTP() HTTP {
	return HTTP{
		Addr:              ":8101",
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		RequestTimeout:    5 * time.Second,
		ShutdownTimeout:   10 * time.Second,
		MaxHeaderBytes:    16384,
		MaxBodyBytes:      65536,
		MaxConnections:    256,
		MaxInFlight:       64,
	}
}

func configureHTTP(h *HTTP) error {
	if addr := os.Getenv("HTTP_ADDR"); addr != "" {
		host, p, err := net.SplitHostPort(addr)
		if err != nil || !validPort(p) || strings.ContainsAny(host, " /@?#\t\r\n") {
			return errors.New("invalid HTTP_ADDR")
		}
		h.Addr = addr
	}
	for key, dst := range map[string]*time.Duration{
		"HTTP_READ_HEADER_TIMEOUT": &h.ReadHeaderTimeout,
		"HTTP_READ_TIMEOUT":        &h.ReadTimeout,
		"HTTP_WRITE_TIMEOUT":       &h.WriteTimeout,
		"HTTP_IDLE_TIMEOUT":        &h.IdleTimeout,
		"HTTP_REQUEST_TIMEOUT":     &h.RequestTimeout,
		"HTTP_SHUTDOWN_TIMEOUT":    &h.ShutdownTimeout,
	} {
		if raw := os.Getenv(key); raw != "" {
			d, err := time.ParseDuration(raw)
			if err != nil || d <= 0 {
				return errors.New("invalid " + key)
			}
			*dst = d
		}
	}
	var e env
	route := e.duration("ENVOY_ROUTE_TIMEOUT", 20*time.Second)
	connect := e.duration("ENVOY_CONNECT_TIMEOUT", 3*time.Second)
	if e.err != nil {
		return e.err
	}
	if h.RequestTimeout >= route-connect {
		return errors.New("HTTP_REQUEST_TIMEOUT and ENVOY_CONNECT_TIMEOUT must fit ENVOY_ROUTE_TIMEOUT")
	}
	if h.ReadHeaderTimeout > h.ReadTimeout || h.ReadTimeout >= h.WriteTimeout-h.RequestTimeout || h.WriteTimeout > route {
		return errors.New("inconsistent HTTP_READ_HEADER_TIMEOUT, HTTP_READ_TIMEOUT, HTTP_REQUEST_TIMEOUT HTTP_WRITE_TIMEOUT or ENVOY_ROUTE_TIMEOUT")
	}
	for key, dst := range map[string]*int{
		"HTTP_MAX_HEADER_BYTES": &h.MaxHeaderBytes,
		"HTTP_MAX_BODY_BYTES":   &h.MaxBodyBytes,
		"HTTP_MAX_CONNECTIONS":  &h.MaxConnections,
		"HTTP_MAX_IN_FLIGHT":    &h.MaxInFlight,
	} {
		if raw := os.Getenv(key); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 32)
			if err != nil || n <= 0 {
				return errors.New("invalid " + key)
			}
			*dst = int(n)
		}
	}
	return nil
}
func validPort(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n > 0
}
