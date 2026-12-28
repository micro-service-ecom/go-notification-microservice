package config

import (
	"errors"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

type SMTP struct {
	Quit, Cooldown, Timeout        time.Duration // Cleanup, recovery and total deadlines
	Host, Username, Password, From string        // Server, credentials and sender
	Port                           int           // SMTP port
	Interval                       time.Duration // Minimum submission spacing
}

func configureSMTP(p Providers) (Providers, error) {
	var err error
	s := &p.SMTP
	s.Host = setting("SMTP_HOST", "sandbox.smtp.mailtrap.io")
	if s.Host != "sandbox.smtp.mailtrap.io" {
		return Providers{}, errors.New("SMTP_HOST must be sandbox.smtp.mailtrap.io")
	}
	s.Port, err = strconv.Atoi(setting("SMTP_PORT", "2525"))
	if err != nil || (s.Port != 2525 && s.Port != 587 && s.Port != 25) {
		return Providers{}, errors.New("invalid SMTP_PORT for STARTTLS")
	}
	if setting("SMTP_TLS_MODE", "starttls") != "starttls" {
		return Providers{}, errors.New("SMTP_TLS_MODE must be starttls")
	}
	s.From = setting("SMTP_FROM", "no-reply@example.com")
	from, err := mail.ParseAddress(s.From)
	if err != nil || from.Address != s.From || !strings.HasPrefix(s.From, "no-reply@") || strings.ContainsAny(s.From, "\r\n\x00") {
		return Providers{}, errors.New("SMTP_FROM must be a single no-reply address")
	}
	s.Interval, err = time.ParseDuration(setting("SMTP_MIN_INTERVAL", "10s"))
	if err != nil || s.Interval < time.Millisecond || s.Interval > 24*time.Hour {
		return Providers{}, errors.New("invalid SMTP_MIN_INTERVAL")
	}
	p.Enabled = true
	return p, nil
}
