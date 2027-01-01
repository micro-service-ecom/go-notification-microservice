package config

import "testing"

func TestTelemetryExplicitOptIn(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "")
	if c, err := ReadTelemetry(); err != nil || c.Enabled {
		t.Fatal("default must be disabled")
	}
	for k, v := range map[string]string{"OTEL_SDK_DISABLED": "false", "OTEL_SERVICE_NAME": "notification-service", "OTEL_EXPORTER_OTLP_PROTOCOL": "grpc", "OTEL_EXPORTER_OTLP_ENDPOINT": "https://otel-agent:4317", "OTEL_EXPORTER_OTLP_CERTIFICATE": "ca", "OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE": "cert", "OTEL_EXPORTER_OTLP_CLIENT_KEY": "key", "OTEL_RESOURCE_ATTRIBUTES": "service.version=v1,pmf.role=combined", "OTEL_TRACES_SAMPLER": "parentbased_traceidratio", "OTEL_TRACES_SAMPLER_ARG": "0.2"} {
		t.Setenv(k, v)
	}
	if c, err := ReadTelemetry(); err != nil || !c.Enabled || c.Ratio != .2 || c.Endpoint != "otel-agent:4317" || c.Version != "v1" {
		t.Fatal(c, err)
	}
	for k, v := range map[string]string{"OTEL_SDK_DISABLED": "nope", "OTEL_SERVICE_NAME": "other", "OTEL_EXPORTER_OTLP_PROTOCOL": "http", "OTEL_EXPORTER_OTLP_ENDPOINT": "http://localhost:4317", "OTEL_EXPORTER_OTLP_CLIENT_KEY": "", "OTEL_RESOURCE_ATTRIBUTES": "service.instance.id=forged", "OTEL_TRACES_SAMPLER": "unknown", "OTEL_TRACES_SAMPLER_ARG": "NaN"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if c, err := ReadTelemetry(); err == nil || c.Enabled {
				t.Fatal("invalid configuration enabled")
			}
		})
	}
}
