package config

import (
	"errors"
	"math"
	"os"
	"strconv"
	"time"
)

// env records the first parse error without exposing the supplied value.
type env struct{ err error }

func (e *env) invalid(k string) {
	if e.err == nil {
		e.err = errors.New("invalid " + k)
	}
}
func (e *env) duration(k string, d time.Duration) time.Duration {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	n, err := time.ParseDuration(v)
	if err != nil || n < time.Millisecond || n > 24*time.Hour {
		e.invalid(k)
		return d
	}
	return n
}
func (e *env) integer(k string, d, low, high int) int {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < low || n > high {
		e.invalid(k)
		return d
	}
	return n
}
func (e *env) factor(k string, d float64) float64 {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n < 1 || math.IsNaN(n) || math.IsInf(n, 0) {
		e.invalid(k)
		return d
	}
	return n
}
func (e *env) boolean(k string, d bool) bool {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	n, err := strconv.ParseBool(v)
	if err != nil {
		e.invalid(k)
	}
	return n
}
