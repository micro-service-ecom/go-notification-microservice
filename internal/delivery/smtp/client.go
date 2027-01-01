// Package smtp sends single-recipient mail over authenticated STARTTLS.
package smtp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/delivery"
	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

type Client struct {
	settings config.SMTP
	roots    *x509.CertPool
}

func New(settings config.SMTP) *Client { return &Client{settings: settings} }

func (c *Client) Send(ctx context.Context, r app.SendRequest) (outcome domain.Result) {
	s := c.settings
	msg, err := message(s.From, r)
	if err != nil {
		return domain.Result{Outcome: domain.Rejected, Code: "smtp_invalid_message"}
	}
	ctx, finish := delivery.ObserveCall(ctx, "email")
	defer func() { finish(outcome) }()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return c.failure("connect", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(s.Timeout)
	}
	if err = conn.SetDeadline(deadline); err != nil {
		return c.failure("connect", err)
	}
	client, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return c.failure("greeting", err)
	}
	if err = client.Hello("localhost"); err != nil {
		return c.failure("hello", err)
	}
	if supported, _ := client.Extension("STARTTLS"); !supported {
		return c.hold("tls_required")
	}
	if err = client.StartTLS(&tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12, RootCAs: c.roots}); err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return c.hold("certificate")
		}
		return c.failure("tls", err)
	}
	if supported, _ := client.Extension("AUTH"); !supported {
		return c.hold("auth_required")
	}
	if err = client.Auth(smtp.PlainAuth("", s.Username, s.Password, s.Host)); err != nil {
		return c.failure("auth", err)
	}
	if err = client.Mail(s.From); err != nil {
		return c.failure("sender", err)
	}
	if err = client.Rcpt(r.Email); err != nil {
		return c.failure("recipient", err)
	}
	data, err := client.Data()
	if err != nil {
		return c.failure("data", err)
	}
	if _, err = data.Write(msg); err != nil {
		return c.failure("body", err)
	}
	// Close sends the SMTP terminator and waits for the relay's final 250.
	if err = data.Close(); err != nil {
		return c.failure("final", err)
	}
	if end := time.Now().Add(s.Quit); end.Before(deadline) {
		_ = conn.SetDeadline(end)
	}
	_ = client.Quit()
	return domain.Result{Outcome: domain.Accepted}
}

func (c *Client) hold(reason string) domain.Result {
	return domain.Result{Outcome: domain.Rejected, Hold: true, Code: "smtp_" + reason, RetryAfter: c.settings.Cooldown}
}

func (c *Client) failure(phase string, err error) domain.Result {
	result := domain.Result{Outcome: domain.Temporary, Code: "smtp_" + phase}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		result.Code += "_" + strconv.Itoa(reply.Code)
		switch reply.Code / 100 {
		case 4:
			return result
		case 5:
			if phase == "recipient" || phase == "data" || phase == "final" {
				result.Outcome = domain.Rejected
				return result
			}
			return c.hold(phase + "_" + strconv.Itoa(reply.Code))
		}
	}
	if phase == "final" {
		result.Outcome = domain.Uncertain
	}
	return result
}
