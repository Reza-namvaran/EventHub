package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	httpadapter "event-service/internal/adapters/inbound/http"
	"event-service/internal/infrastructure/config"
	"event-service/internal/infrastructure/logger"
	"event-service/internal/infrastructure/server"
)

func main() {
	if err := run(); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log := logger.New(cfg.LogLevel)

	// ctx is cancelled on Ctrl+C or SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(":"+cfg.HTTPPort, httpadapter.NewRouter(), cfg.ShutdownTimeout, log)
	return srv.Run(ctx)
}
