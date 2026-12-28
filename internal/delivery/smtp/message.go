package smtp

import (
	"bytes"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"

	app "notification-service/internal/notification/application"
)

func message(from string, r app.SendRequest) ([]byte, error) {
	for _, addr := range []string{from, r.Email} {
		a, err := mail.ParseAddress(addr)
		if err != nil || a.Address != addr || a.Name != "" || len(addr) > 254 || strings.ContainsAny(addr, "\r\n\x00") {
			return nil, fmt.Errorf("invalid mailbox")
		}
	}
	if strings.ContainsAny(r.Subject+r.Key, "\r\n\x00") || r.FirstAttempt.IsZero() {
		return nil, fmt.Errorf("invalid header")
	}
	_, host, _ := strings.Cut(from, "@")
	var b bytes.Buffer
	subject := mime.BEncoding.Encode("UTF-8", r.Subject)
	// A 200-character Unicode subject can exceed the SMTP line limit.
	// Fold only between encoded words, leaving literal ASCII text intact.
	if subject != r.Subject {
		subject = strings.ReplaceAll(subject, "?= =?", "?=\r\n =?")
	}
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\n", from, r.Email, subject)
	fmt.Fprintf(&b, "Message-ID: <%s@%s>\r\nDate: %s\r\n", r.Key, host, r.FirstAttempt.UTC().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	w := quotedprintable.NewWriter(&b)
	if _, err := w.Write([]byte(r.Body)); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
