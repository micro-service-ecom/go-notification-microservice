package domain

import (
	"math"
	"math/rand/v2"
	"time"
)

type Retry struct {
	Initial  time.Duration // First delay
	Max      time.Duration // Local delay ceiling
	Factor   float64       // Growth per failure
	Jitter   int           // Maximum additional percentage
	Attempts int           // Total submissions including the first
}

func (p Retry) Delay(n int) time.Duration {
	return p.delay(n, rand.N[time.Duration])
}

func (p Retry) delay(n int, jitter func(time.Duration) time.Duration) time.Duration {
	base := float64(p.Initial) * math.Pow(p.Factor, float64(max(n-1, 0)))
	if base >= float64(p.Max) {
		return p.Max
	}
	d := time.Duration(base)
	return min(p.Max, d+jitter(d*time.Duration(p.Jitter)/100+1))
}
