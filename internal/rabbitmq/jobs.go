package rabbitmq

import (
	"context"
	"encoding/json"
	"errors"
	amqp "github.com/rabbitmq/amqp091-go"
	"net"
	"notification-service/internal/config"
	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	"time"
)

const Queue = "notification.delivery.v1"
const DeadQueue = Queue + ".dlq"
const exchange = Queue + ".dlx"

type Session struct {
	closeTimeout time.Duration
	conn         *amqp.Connection
	ch           *amqp.Channel
	socket       net.Conn
	closed       chan *amqp.Error
	returns      chan amqp.Return
	confirms     chan amqp.Confirmation
}

func (s *Session) Close() { s.conn.CloseDeadline(time.Now().Add(s.closeTimeout)); s.socket.Close() }
func Open(parent context.Context, j config.Jobs, publisher bool) (*Session, error) {
	ctx, cancel := context.WithTimeout(parent, j.Connect)
	defer cancel()
	s := &Session{closeTimeout: j.Close}
	var stop func() bool
	conn, err := amqp.DialConfig(j.URL, amqp.Config{Heartbeat: j.Heartbeat, Dial: func(network, addr string) (net.Conn, error) {
		socket, e := (&net.Dialer{}).DialContext(ctx, network, addr)
		if e == nil {
			s.socket = socket
			stop = context.AfterFunc(ctx, func() { socket.Close() })
		}
		return socket, e
	}})
	if err != nil {
		return nil, err
	}
	s.conn = conn
	ch, err := conn.Channel()
	if err == nil {
		s.ch = ch
		s.closed = ch.NotifyClose(make(chan *amqp.Error, 1))
		err = declare(ch, j)
	}
	if err == nil && publisher {
		s.returns = ch.NotifyReturn(make(chan amqp.Return, 1))
		s.confirms = ch.NotifyPublish(make(chan amqp.Confirmation, 1))
		err = ch.Confirm(false)
	} else if err == nil {
		err = ch.Qos(j.Prefetch, 0, false)
	}
	if !stop() || err != nil {
		s.Close()
		return nil, errors.New("broker setup failed")
	}
	return s, nil
}
func declare(ch *amqp.Channel, j config.Jobs) error {
	if err := ch.ExchangeDeclare(exchange, "direct", true, false, false, false, nil); err != nil {
		return err
	}
	args := amqp.Table{"x-queue-type": "quorum", "x-quorum-initial-group-size": int32(j.Replicas)}
	if _, err := ch.QueueDeclare(DeadQueue, true, false, false, false, args); err != nil {
		return err
	}
	if err := ch.QueueBind(DeadQueue, DeadQueue, exchange, false, nil); err != nil {
		return err
	}
	args["x-max-length"] = int32(j.Capacity)
	args["x-overflow"] = "reject-publish"
	args["x-delivery-limit"] = int32(j.Limit)
	args["x-dead-letter-strategy"] = "at-least-once"
	args["x-dead-letter-exchange"] = exchange
	args["x-dead-letter-routing-key"] = DeadQueue
	_, err := ch.QueueDeclare(Queue, true, false, false, false, args)
	return err
}

// Abort blocked AMQP writes when the worker is stopped.
func (s *Session) InterruptOnCancel(ctx context.Context) func() bool {
	return context.AfterFunc(ctx, func() { s.socket.Close() })
}
func (s *Session) Closed() <-chan *amqp.Error { return s.closed }
func (s *Session) Consume(ctx context.Context) (<-chan amqp.Delivery, error) {
	return s.ConsumeQueue(ctx, Queue)
}
func (s *Session) ConsumeQueue(ctx context.Context, queue string) (<-chan amqp.Delivery, error) {
	stop := context.AfterFunc(ctx, func() { s.socket.Close() })
	defer stop()
	return s.ch.ConsumeWithContext(ctx, queue, "", false, false, false, false, nil)
}

// Only one publication may be outstanding. Discard the session on any failure.
func (s *Session) Publish(ctx context.Context, e app.Event) string {
	body, err := json.Marshal(e)
	if err != nil {
		return "encoding"
	}
	stop := context.AfterFunc(ctx, func() { s.socket.Close() })
	defer stop()
	seq := s.ch.GetNextPublishSeqNo()
	err = s.ch.PublishWithContext(ctx, "", Queue, true, false, amqp.Publishing{ContentType: "application/json", DeliveryMode: amqp.Persistent, MessageId: e.ID, Body: body})
	if err != nil {
		return "publish_failed"
	}
	fault.Point("sent")
	return s.confirm(ctx, seq, e.ID)
}
func (s *Session) confirm(ctx context.Context, seq uint64, id string) string {
	returned := func(r amqp.Return) string {
		if r.MessageId != id {
			return "unexpected_return"
		}
		return "unroutable"
	}
	select {
	case <-ctx.Done():
		return "timeout"
	case <-s.closed:
		return "closed"
	case r := <-s.returns:
		return returned(r)
	case c, ok := <-s.confirms:
		if !ok || c.DeliveryTag != seq {
			return "unexpected_confirm"
		}
		if !c.Ack {
			return "nack"
		}
		// A return precedes its confirm on the wire but both can already be buffered.
		select {
		case r := <-s.returns:
			return returned(r)
		default:
			return ""
		}
	}
}

func QueueQuiet(ctx context.Context, j config.Jobs) bool {
	ctx, cancel := context.WithTimeout(ctx, j.Connect)
	defer cancel()
	s, err := Open(ctx, j, false)
	if err != nil {
		return false
	}
	defer s.Close()
	stop := s.InterruptOnCancel(ctx)
	defer stop()
	q, err := s.ch.QueueInspect(Queue)
	return err == nil && q.Messages == 0 && q.Consumers > 0
}
