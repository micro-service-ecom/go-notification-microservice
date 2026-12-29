package domain

import "time"

type ReplayPolicy struct {
	PushAge, EmailAge, PushWindow time.Duration
	Additional                    int
	HoldUncertainEmail            bool
}

func (p ReplayPolicy) Deadline(channel string, accepted, first time.Time) time.Time {
	age := p.EmailAge
	if channel == "push" {
		age = p.PushAge
	}
	var end time.Time
	if age > 0 {
		end = accepted.Add(age)
	}
	if channel == "push" && !first.IsZero() && p.PushWindow > 0 {
		if safe := first.Add(p.PushWindow); end.IsZero() || safe.Before(end) {
			end = safe
		}
	}
	return end
}

type Recovery struct {
	Enabled, DLQ             bool
	Interval, Idle, Cooldown time.Duration
	Batch, Limit             int
}
