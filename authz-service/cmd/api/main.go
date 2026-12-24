package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	httpAdapter "github.com/Reza-namvaran/EventHub/authz-service/internal/adapters/inbound/http"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/infrastructure/config"
	"github.com/Reza-namvaran/EventHub/authz-service/internal/infrastructure/server"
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

	log := slog.Default()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(":"+cfg.HTTPPort, httpAdapter.NewHandler().Routes(), cfg.ShutdownTimeout, log)

	return srv.Run(ctx)
}
