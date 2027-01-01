package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"notification-service/internal/notification/domain"
	"slices"
)

var (
	ErrConflict    = errors.New("idempotency conflict")
	ErrKey         = errors.New("invalid idempotency key")
	ErrUnavailable = errors.New("acceptance unavailable")
)

type Request struct {
	Source, Key  string
	Notification domain.Notification
}

type Receipt struct {
	// Created is transient and true only for the transaction that inserted the receipt.
	Created     bool
	ID          string
	Version     int16
	Fingerprint [sha256.Size]byte
}

type Repository interface {
	ReserveOrLoad(context.Context, Request, Receipt) (Receipt, error)
	LookupReceipt(context.Context, Request) (Receipt, bool, error)
}

type Acceptor struct {
	Store   Repository
	Observe func(context.Context) (context.Context, func(string))
}

func (a Acceptor) Accept(ctx context.Context, req Request) (string, error) {
	outcome := "rejected"
	if a.Observe != nil {
		var finish func(string)
		ctx, finish = a.Observe(ctx)
		defer func() { finish(outcome) }()
	}
	if req.Source == "" {
		outcome = "failure"
		return "", ErrUnavailable
	}
	if len(req.Key) == 0 || len(req.Key) > 128 {
		return "", ErrKey
	}
	for _, c := range []byte(req.Key) {
		if c < 33 || c > 126 || c == ',' {
			return "", ErrKey
		}
	}
	if err := req.Notification.Validate(); err != nil {
		return "", err
	}
	if a.Store == nil {
		outcome = "failure"
		return "", ErrUnavailable
	}
	if req.Notification.Metadata == nil {
		req.Notification.Metadata = map[string]string{}
	}
	digest, err := fingerprint(req.Notification, 1)
	if err != nil {
		return "", err
	}
	outcome = "failure"
	var stored Receipt
	if invalid := req.Notification.ValidateLink(); invalid != nil {
		// Older receipts may predate the allowlist. Never reserve a new key here.
		var found bool
		stored, found, err = a.Store.LookupReceipt(ctx, req)
		if err == nil && !found {
			outcome = "rejected"
			return "", invalid
		}
	} else {
		stored, err = a.Store.ReserveOrLoad(ctx, req, Receipt{Version: 1, Fingerprint: digest})
	}
	if err != nil {
		return "", err
	}
	if stored.Version != 1 {
		digest, err = fingerprint(req.Notification, stored.Version)
		if err != nil {
			return "", err
		}
	}
	if stored.Fingerprint != digest {
		outcome = "conflict"
		return "", ErrConflict
	}
	if stored.ID == "" {
		return "", ErrUnavailable
	}
	outcome = "replay"
	if stored.Created {
		outcome = "new"
	}
	return stored.ID, nil
}

// Freeze the v1 layout across changes to the domain model. encoding/json sorts map keys.
func fingerprint(n domain.Notification, version int16) ([32]byte, error) {
	if version != 1 {
		return [32]byte{}, ErrUnavailable
	}
	channels := slices.Clone(n.Channels)
	slices.Sort(channels)
	data, err := json.Marshal(struct {
		RecipientID, Type, Subject, Body string
		Channels                         []string
		Email                            *string
		Metadata                         map[string]string
	}{n.RecipientID, n.Type, n.Subject, n.Body, channels, n.Email, n.Metadata})
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(data), nil
}
