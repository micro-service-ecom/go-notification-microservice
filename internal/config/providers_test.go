package config

import (
	"notification-service/internal/testkit"
	"strings"
	"testing"
	"time"
)

func TestProviderModesAndValidation(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	for _, fake := range []bool{true, false} {
		p, err := LoadProviders(true, fake)
		if err != nil || p.Enabled {
			t.Fatal("unexpected real provider mode", err)
		}
	}
	t.Setenv("REAL_PROVIDERS_ENABLED", "true")
	t.Setenv("ONESIGNAL_APP_ID", "00000000-0000-4000-8000-000000000001")
	t.Setenv("ONESIGNAL_API_KEY", "test-secret")
	t.Setenv("SMTP_USERNAME", "test-user")
	t.Setenv("SMTP_PASSWORD", "test-secret")
	if _, err := LoadProviders(true, true); err == nil {
		t.Fatal("mixed mode")
	}
	if _, err := LoadProviders(false, false); err == nil {
		t.Fatal("production sandbox")
	}
	p, err := LoadProviders(true, false)
	if err != nil || !p.Enabled || p.SMTP.Port != 2525 || p.PushInterval != 100*time.Millisecond || p.SMTP.Interval != 10*time.Second {
		t.Fatal("bad defaults", err)
	}
	for key, value := range map[string]string{"REAL_PROVIDERS_ENABLED": "invalid", "SMTP_HOST": "other.test", "SMTP_PORT": "465", "SMTP_TLS_MODE": "none", "SMTP_FROM": "no-reply@test.example\r\nBcc: secret", "SMTP_MIN_INTERVAL": "0", "ONESIGNAL_RATE_LIMIT_PER_SECOND": "151", "SMTP_USERNAME": "", "SMTP_PASSWORD": "test-secret\n", "ONESIGNAL_APP_ID": "invalid", "ONESIGNAL_API_KEY": ""} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := LoadProviders(true, false); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("expected safe validation error")
			}
		})
	}
}
