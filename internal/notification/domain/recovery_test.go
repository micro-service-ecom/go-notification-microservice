package domain

import (
	"testing"
	"time"
)

func TestRetryJitterBounds(t *testing.T) {
	p := Retry{Initial: 5 * time.Second, Factor: 2, Jitter: 20, Max: time.Minute}
	for i, pair := range [][2]time.Duration{{5, 6}, {10, 12}, {20, 24}, {40, 48}, {60, 60}} {
		low := p.delay(i+1, func(time.Duration) time.Duration { return 0 })
		high := p.delay(i+1, func(n time.Duration) time.Duration { return n - 1 })
		if low != pair[0]*time.Second || high != pair[1]*time.Second {
			t.Fatal(i, low, high)
		}
	}
}

func TestEarlierPushDeadlineWins(t *testing.T) {
	p := ReplayPolicy{PushWindow: time.Hour, PushAge: 24 * time.Hour, EmailAge: 48 * time.Hour}
	accepted := time.Unix(1000, 0)
	first := accepted.Add(2 * time.Hour)
	if p.Deadline("push", accepted, first) != first.Add(time.Hour) || p.Deadline("email", accepted, first) != accepted.Add(48*time.Hour) {
		t.Fatal("wrong channel deadline")
	}
	p.PushWindow = 696 * time.Hour
	if p.Deadline("push", accepted, first) != accepted.Add(24*time.Hour) {
		t.Fatal("ignored replay age")
	}
}
