package smtp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"notification-service/internal/config"
	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

func sample() app.SendRequest {
	return app.SendRequest{Email: "test@example.org", Subject: "سلام 🌐", Body: "Hello\n.\n..test\n你好", Key: "stable", FirstAttempt: time.Unix(1798000000, 0)}
}

func TestMessageStabilityAndBoundaries(t *testing.T) {
	r := sample()
	r.Body = strings.Repeat("文", 8000)
	r.Subject = strings.Repeat("🌐", 200)
	first, err := message("no-reply@example.com", r)
	if err != nil {
		t.Fatal(err)
	}
	second, err := message("no-reply@example.com", r)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatal("unstable MIME message")
	}
	for _, line := range bytes.Split(first, []byte("\r\n")) {
		if len(line) > 998 {
			t.Fatal("oversized line")
		}
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(first))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || decoded != r.Subject {
		t.Fatal("long subject changed")
	}
	for _, addr := range []string{"a@test.example,b@test.example", "a@test.example\r\nCc: b@test.example", "Name <a@test.example>"} {
		r.Email = addr
		if _, err = message("no-reply@example.com", r); err == nil {
			t.Fatal("unsafe address")
		}
	}
	r = sample()
	r.Subject += "\nBcc: b@test.example"
	if _, err = message("no-reply@example.com", r); err == nil {
		t.Fatal("unsafe subject")
	}
}

func TestSandboxSMTP(t *testing.T) {
	// Reuse an ephemeral local test certificate, never the machine trust store.
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	for _, tc := range []struct {
		scenario string
		want     domain.Outcome
		hold     bool
	}{
		{"accepted", domain.Accepted, false}, {"lost final reply", domain.Uncertain, false},
		{"untrusted", domain.Rejected, true}, {"no TLS", domain.Rejected, true},
		{"auth", domain.Rejected, true}, {"busy", domain.Temporary, false},
		{"bad recipient", domain.Rejected, false}, {"timeout", domain.Temporary, false},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			c := New(config.SMTP{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Username: "user", Password: "pass", From: "no-reply@example.com"})
			c.roots = x509.NewCertPool()
			if tc.scenario != "untrusted" {
				c.roots.AddCert(fixture.Certificate())
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				raw, err := ln.Accept()
				if err != nil {
					t.Error(err)
					return
				}
				defer raw.Close()
				raw.SetDeadline(time.Now().Add(5 * time.Second))
				var conn net.Conn = raw
				reader := textproto.NewReader(bufio.NewReader(conn))
				send := func(s string) { fmt.Fprint(conn, s+"\r\n") }
				expect := func(prefix string) bool {
					line, err := reader.ReadLine()
					if err != nil || !strings.HasPrefix(line, prefix) {
						t.Errorf("expected %s, error %v", prefix, err)
						return false
					}
					return true
				}
				if tc.scenario == "timeout" {
					reader.ReadLine()
					return
				}
				send("220 test ESMTP")
				if !expect("EHLO ") {
					return
				}
				if tc.scenario == "no TLS" {
					send("250 test")
					if _, err = reader.ReadLine(); err == nil {
						t.Error("command without TLS")
					}
					return
				}
				send("250-test\r\n250 STARTTLS")
				if !expect("STARTTLS") {
					return
				}
				send("220 begin")
				secure := tls.Server(raw, fixture.TLS)
				err = secure.Handshake()
				if tc.scenario == "untrusted" {
					if err == nil {
						t.Error("unverified TLS")
					}
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				conn = secure
				reader = textproto.NewReader(bufio.NewReader(conn))
				if !expect("EHLO ") {
					return
				}
				send("250-test\r\n250 AUTH PLAIN")
				if !expect("AUTH PLAIN ") {
					return
				}
				if tc.scenario == "auth" {
					send("535 invalid private credentials")
					return
				}
				send("235 OK")
				if !expect("MAIL FROM:<no-reply@example.com>") {
					return
				}
				send("250 sender")
				if !expect("RCPT TO:<test@example.org>") {
					return
				}
				switch tc.scenario {
				case "busy":
					send("450 busy")
					return
				case "bad recipient":
					send("550 private mailbox")
					return
				}
				send("250 recipient")
				if !expect("DATA") {
					return
				}
				send("354 send data")
				data, err := reader.ReadDotBytes()
				if err != nil {
					t.Error(err)
					return
				}
				parsed, err := mail.ReadMessage(bytes.NewReader(data))
				if err != nil {
					t.Error(err)
					return
				}
				subject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
				if err != nil || subject != sample().Subject || parsed.Header.Get("Message-ID") != "<stable@example.com>" || parsed.Header.Get("To") != sample().Email || parsed.Header.Get("From") != "no-reply@example.com" {
					t.Error("wrong MIME headers")
				}
				body, err := io.ReadAll(quotedprintable.NewReader(parsed.Body))
				if err != nil || strings.TrimSuffix(string(body), "\n") != sample().Body {
					t.Error("incorrect body or dot stuffing")
				}
				if tc.scenario == "accepted" {
					send("250 queued")
				} // disconnect before QUIT
			}()
			timeout := 4 * time.Second
			if tc.scenario == "timeout" {
				timeout = 250 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			x := c.Send(ctx, sample())
			ln.Close()
			<-done
			if x.Outcome != tc.want || x.Hold != tc.hold || strings.Contains(x.Code, "private") {
				t.Fatal(x)
			}
		})
	}
}
