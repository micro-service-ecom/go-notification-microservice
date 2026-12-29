// Package replay is the operator CLI. It never opens a service or migration connection.
package replay

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"notification-service/internal/config"
	"notification-service/internal/postgres"
	"regexp"
	"strings"
)

type command struct {
	op, id, action, event, reason, key string
	confirm                            bool
}

var usage = errors.New("usage: replay preview|execute --delivery-id UUID | inspect|resolve|remove --key DIGEST")
var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var digest = regexp.MustCompile("^[0-9a-f]{64}$")

func parse(args []string) (command, error) {
	var c command
	if len(args) == 0 {
		return c, usage
	}
	c.op = args[0]
	f := flag.NewFlagSet(c.op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	switch c.op {
	case "preview", "execute":
		f.StringVar(&c.id, "delivery-id", "", "delivery UUID")
	case "inspect", "resolve", "remove":
		f.StringVar(&c.key, "key", "", "quarantine digest")
	default:
		return c, usage
	}
	if c.op == "execute" {
		f.StringVar(&c.action, "action-id", "", "unique action UUID")
		f.StringVar(&c.event, "preview-event", "", "event from preview")
	}
	if c.op == "execute" || c.op == "resolve" || c.op == "remove" {
		f.BoolVar(&c.confirm, "confirm", false, "confirm change")
		f.StringVar(&c.reason, "reason", "", "reason for action")
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return c, usage
	}
	if c.op == "preview" || c.op == "execute" {
		if !uuid.MatchString(c.id) {
			return c, usage
		}
	} else if !digest.MatchString(c.key) {
		return c, usage
	}
	if c.op == "execute" && (!uuid.MatchString(c.action) || !uuid.MatchString(c.event)) {
		return c, errors.New("supply --preview-event and --action-id from preview")
	}
	c.reason = strings.TrimSpace(c.reason)
	if c.op != "preview" && c.op != "inspect" && (!c.confirm || c.reason == "") {
		return c, errors.New("require --reason and --confirm")
	}
	return c, nil
}

func Run(ctx context.Context, args []string, out io.Writer) error {
	c, err := parse(args)
	if err != nil {
		return err
	}
	url, p, timeout, err := config.LoadReplay()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	db, err := postgres.OpenOperator(ctx, url)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	switch c.op {
	case "preview":
		item, err := db.Preview(ctx, c.id, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "delivery=%s channel=%s status=%s publication=%s attempts=%d last_error=%s deadline=%s eligible=%t additional=%d\n", c.id, item.Channel, item.Status, item.Publication, item.Attempts, item.Code, item.Deadline.UTC().Format("2006-01-02T15:04:05Z"), item.Eligible, p.Additional)
		if item.Eligible {
			fmt.Fprintf(out, "--preview-event %s --action-id %s\n", item.Event, item.Action)
		}
	case "execute":
		event, err := db.Replay(ctx, c.id, c.event, c.action, c.reason, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "action=%s event=%s\n", c.action, event)
	case "inspect":
		record, err := db.Inspect(ctx, c.key)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, record)
	default:
		if err := db.Review(ctx, c.key, c.reason, c.op == "remove"); err != nil {
			return err
		}
		fmt.Fprintf(out, "quarantine=%s action=%s\n", c.key, c.op)
	}
	return nil
}
