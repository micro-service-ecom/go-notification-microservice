package rabbitmq

import (
	"context"
	amqp "github.com/rabbitmq/amqp091-go"
	"net"
	"notification-service/internal/config"
	"time"
)

// Ping checks connectivity using the supplied deadline.
func Ping(ctx context.Context, brokerURL string) bool {
	return Probe(ctx, brokerURL, config.DefaultProbeTimeout)
}
func Probe(ctx context.Context, brokerURL string, timeout time.Duration) bool {
	if brokerURL == "" {
		return false
	}
	// Bound both TCP setup and the authenticated AMQP handshake.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	var stop func() bool
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	conn, err := amqp.DialConfig(brokerURL, amqp.Config{Dial: func(network, addr string) (net.Conn, error) {
		socket, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if err := socket.SetDeadline(deadline); err != nil {
			socket.Close()
			return nil, err
		}
		stop = context.AfterFunc(ctx, func() { socket.Close() })
		return socket, nil
	}})
	if err != nil {
		return false
	}
	return conn.CloseDeadline(deadline) == nil
}
