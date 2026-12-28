package config

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Providers struct {
	PushOptions   PushOptions   // OneSignal transport and retry limits
	Enabled       bool          // Use real providers
	AppID, APIKey string        // OneSignal app and authorization key
	PushInterval  time.Duration // Spacing between push submissions
	SMTP          SMTP          // Sandbox transport settings
}

var appID = regexp.MustCompile("(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

// Keep secrets out of Jobs, which is also passed to the broker.
func LoadProviders(development, fake bool) (Providers, error) {
	var p Providers
	var e env
	p.PushOptions = e.pushOptions()
	p.SMTP.Quit = e.duration("SMTP_QUIT_TIMEOUT", time.Second)
	p.SMTP.Cooldown = e.duration("EMAIL_CONFIG_COOLDOWN", time.Minute)
	p.SMTP.Timeout = e.duration("EMAIL_TIMEOUT", 30*time.Second)
	if e.err != nil {
		return p, e.err
	}
	enabled, err := strconv.ParseBool(setting("REAL_PROVIDERS_ENABLED", "false"))
	if err != nil {
		return p, errors.New("invalid REAL_PROVIDERS_ENABLED")
	}
	if !enabled {
		return p, nil
	}
	if fake {
		return p, errors.New("set FAKE_PROVIDERS=false before enabling real providers")
	}
	if !development {
		return p, errors.New("Mailtrap Sandbox requires development mode")
	}
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"ONESIGNAL_APP_ID", &p.AppID}, {"ONESIGNAL_API_KEY", &p.APIKey},
		{"SMTP_USERNAME", &p.SMTP.Username}, {"SMTP_PASSWORD", &p.SMTP.Password},
	} {
		v := setting(field.name, "")
		if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\r\n\t\x00") || (field.name != "SMTP_PASSWORD" && strings.Contains(v, " ")) {
			return Providers{}, errors.New("invalid or missing " + field.name)
		}
		*field.value = v
	}
	if !appID.MatchString(p.AppID) {
		return Providers{}, errors.New("invalid ONESIGNAL_APP_ID")
	}
	rate, err := strconv.Atoi(setting("ONESIGNAL_RATE_LIMIT_PER_SECOND", "10"))
	if err != nil || rate < 1 || rate > 150 {
		return Providers{}, errors.New("ONESIGNAL_RATE_LIMIT_PER_SECOND must be between 1 and 150")
	}
	p.PushInterval = time.Duration((1000000+rate-1)/rate) * time.Microsecond
	return configureSMTP(p)
}
