package main

import (
	"context"
	"log"
	"os"

	"notification-service/internal/replay"
)

func main() {
	if err := replay.Run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}
