// Command checkdeps tests authenticated connections without sending notifications.
package main

import (
	"context"
	"log"

	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"notification-service/internal/config"
	"notification-service/internal/postgres"
)

func main() {
	cfg, broker, err := config.Dependencies()
	if err != nil {
		log.Fatal(err)
	}
	pool, err := postgres.Open(context.Background(), cfg)
	if err != nil {
		log.Fatal(err)
	}
	pool.Close()
	log.Print("PostgreSQL connected")

	conn, err := amqp.DialConfig(broker.URL, amqp.Config{Heartbeat: broker.Heartbeat, Dial: amqp.DefaultDial(broker.Connect)})
	if err != nil {
		log.Fatal("RabbitMQ connection failed, check the connection and credentials")
	}
	if err := conn.CloseDeadline(time.Now().Add(broker.Close)); err != nil {
		log.Fatal("RabbitMQ close failed")
	}
	log.Print("RabbitMQ connected")
}
