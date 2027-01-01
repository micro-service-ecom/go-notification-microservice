package config

import (
	"errors"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Telemetry struct {
	Enabled                                bool
	Endpoint, CA, Cert, Key, Version, Role string
	Ratio                                  float64
}

// Telemetry configuration is independent of application readiness. Only the
// deployment supplies the destination. Never forward ambient request metadata.
func ReadTelemetry() (Telemetry, error) {
	var c Telemetry
	invalid := errors.New("invalid telemetry configuration")
	disabled, err := strconv.ParseBool(setting("OTEL_SDK_DISABLED", "true"))
	if err != nil {
		return c, invalid
	}
	if disabled {
		return c, nil
	}
	u, err := url.Parse(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		setting("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc") != "grpc" ||
		setting("OTEL_SERVICE_NAME", "notification-service") != "notification-service" {
		return c, invalid
	}
	if port, e := strconv.ParseUint(u.Port(), 10, 16); e != nil || port == 0 {
		return c, invalid
	}
	c.Endpoint = u.Host
	c.CA = os.Getenv("OTEL_EXPORTER_OTLP_CERTIFICATE")
	c.Cert = os.Getenv("OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE")
	c.Key = os.Getenv("OTEL_EXPORTER_OTLP_CLIENT_KEY")
	if c.CA == "" || c.Cert == "" || c.Key == "" {
		return Telemetry{}, invalid
	}
	c.Role = "combined"
	c.Version = "unknown"
	for _, field := range strings.Split(os.Getenv("OTEL_RESOURCE_ATTRIBUTES"), ",") {
		if field == "" {
			continue
		}
		k, v, _ := strings.Cut(field, "=")
		switch k {
		case "service.version":
			if len(v) == 0 || len(v) > 64 || strings.Trim(v, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._+-") != "" {
				return Telemetry{}, invalid
			}
			c.Version = v
		case "pmf.role":
			if v != "combined" && v != "publisher" && v != "worker" && v != "api" {
				return Telemetry{}, invalid
			}
			c.Role = v
		default:
			return Telemetry{}, invalid
		}
	}
	switch setting("OTEL_TRACES_SAMPLER", "parentbased_traceidratio") {
	case "always_on", "parentbased_always_on":
		c.Ratio = 1
	case "always_off", "parentbased_always_off":
		c.Ratio = 0
	case "traceidratio", "parentbased_traceidratio":
		c.Ratio, err = strconv.ParseFloat(setting("OTEL_TRACES_SAMPLER_ARG", "1"), 64)
		if err != nil || math.IsNaN(c.Ratio) || c.Ratio < 0 || c.Ratio > 1 {
			return Telemetry{}, invalid
		}
	default:
		return Telemetry{}, invalid
	}
	c.Enabled = true
	return c, nil
}
