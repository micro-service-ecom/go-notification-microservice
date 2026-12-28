package config

import (
	"notification-service/internal/notification/domain"
	"strings"
	"time"
)

func (e *env) retry(prefix string, p domain.Retry) domain.Retry {
	p.Initial = e.duration(prefix+"_INITIAL", p.Initial)
	p.Max = e.duration(prefix+"_MAX", p.Max)
	p.Factor = e.factor(prefix+"_MULTIPLIER", p.Factor)
	p.Jitter = e.integer(strings.TrimSuffix(prefix, "_BACKOFF")+"_JITTER_PERCENT", p.Jitter, 0, 100)
	if p.Initial > p.Max {
		e.invalid(prefix + "_INITIAL exceeds maximum")
	}
	return p
}
func (e *env) delivery(j *Jobs) {
	j.Delivery = e.duration("DELIVERY_LEASE", time.Minute)
	base := e.retry("DELIVERY_BACKOFF", domain.Retry{Initial: 5 * time.Second, Max: time.Minute, Factor: 2, Jitter: 20})
	base.Attempts = e.integer("DELIVERY_MAX_ATTEMPTS", 6, 1, 1000)

	channel := func(prefix string) domain.Retry {
		p := e.retry(prefix+"_BACKOFF", base)
		p.Attempts = e.integer(prefix+"_MAX_ATTEMPTS", base.Attempts, 1, 1000)
		return p
	}
	j.PushPolicy = channel("PUSH")
	j.EmailPolicy = channel("EMAIL")
	j.Push = e.duration("PUSH_TIMEOUT", 10*time.Second)
	j.Email = e.duration("EMAIL_TIMEOUT", 30*time.Second)
}
