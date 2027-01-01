package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"notification-service/internal/bootstrap"
	"notification-service/internal/config"
)

func main() {
	cfg, err := config.LoadRuntime()
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stdout, nil)).Error("service.config_failed", "event", "service.config_failed")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := bootstrap.Run(ctx, cfg); err != nil {
		slog.New(slog.NewJSONHandler(os.Stdout, nil)).Error("service.failed", "event", "service.failed")
		os.Exit(1)
	}
}
