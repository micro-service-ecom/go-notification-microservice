package config

import (
	"errors"
	"time"
)

// A lease must leave time to commit after the remote call.
func (j Jobs) validate(dbTimeout time.Duration) error {
	if j.Lease-j.Confirm <= dbTimeout {
		return errors.New("PUBLISH_LEASE must exceed PUBLISH_TIMEOUT plus DB_OPERATION_TIMEOUT")
	}
	if j.Delivery-max(j.Email, j.Push) <= dbTimeout {
		return errors.New("DELIVERY_LEASE must cover both channel deadlines plus DB_OPERATION_TIMEOUT")
	}
	return nil
}
