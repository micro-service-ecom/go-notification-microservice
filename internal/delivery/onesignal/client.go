// Package onesignal submits one push for a single external ID per attempt.
package onesignal

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/delivery"
	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

const endpoint = "https://api.onesignal.com/notifications?c=push"
const maxReply = 64 << 10

var messageID = regexp.MustCompile("(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

type Client struct {
	options    config.PushOptions
	appID, key string
	http       *http.Client
}

func New(appID, key string, options config.PushOptions) *Client {
	return &Client{options: options, appID: appID, key: key, http: &http.Client{
		Transport:     &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: options.Idle, MaxResponseHeaderBytes: maxReply},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) Send(ctx context.Context, r app.SendRequest) (outcome domain.Result) {
	// Reserve one day for clock skew and in-flight requests before key expiration.
	if r.FirstAttempt.IsZero() || time.Since(r.FirstAttempt) >= c.options.Window {
		return domain.Result{Outcome: domain.Uncertain, Code: "push_key_expired", Hold: true}
	}
	payload, err := json.Marshal(map[string]any{
		"app_id": c.appID, "target_channel": "push",
		"include_aliases": map[string][]string{"external_id": {r.Recipient}},
		"headings":        map[string]string{"en": "Notification"},
		"contents":        map[string]string{"en": "You have a new notification"},
		"data":            map[string]string{"notification_id": r.Notification},
		"idempotency_key": r.Key,
	})
	if err != nil {
		return domain.Result{Outcome: domain.Rejected, Code: "push_payload"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return c.configurationFailure()
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Key "+c.key)
	req.Header.Set("Content-Type", "application/json")
	ctx, finish := delivery.ObserveCall(ctx, "push")
	defer func() { finish(outcome) }()
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return c.configurationFailure()
		}
		return domain.Result{Outcome: domain.Uncertain, Code: "push_network"}
	}
	defer resp.Body.Close()
	wait := retryDelay(resp.Header.Get("Retry-After"))
	switch {
	case resp.StatusCode == 429:
		return domain.Result{Outcome: domain.Temporary, Code: "push_rate_limit", RetryAfter: max(wait, c.options.RateDelay)}
	case resp.StatusCode >= 500 || resp.StatusCode == 408:
		return domain.Result{Outcome: domain.Temporary, Code: "push_server", RetryAfter: wait}
	case resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode/100 == 3:
		return c.configurationFailure()
	case resp.StatusCode >= 400:
		return domain.Result{Outcome: domain.Rejected, Code: "push_invalid_request"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	var result struct {
		ID     *string         `json:"id"`
		Errors json.RawMessage `json:"errors"`
	}
	if err == nil && len(body) <= maxReply && json.Unmarshal(body, &result) == nil {
		if result.ID != nil && messageID.MatchString(*result.ID) {
			return domain.Result{Outcome: domain.Accepted, Reference: *result.ID}
		}
		var targets struct {
			Aliases json.RawMessage `json:"invalid_aliases"`
		}
		if (result.ID != nil && *result.ID == "") || (result.ID == nil && json.Unmarshal(result.Errors, &targets) == nil && len(targets.Aliases) > 0) {
			return domain.Result{Outcome: domain.Rejected, Code: "push_no_subscription"}
		}
	}
	return domain.Result{Outcome: domain.Uncertain, Code: "push_invalid_reply", RetryAfter: wait}
}

func (c *Client) configurationFailure() domain.Result {
	return domain.Result{Outcome: domain.Rejected, Code: "push_configuration", Hold: true, RetryAfter: c.options.Cooldown}
}

func retryDelay(value string) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(date))
	}
	return 0
}
