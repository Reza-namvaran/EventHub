package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	httpadapter "github.com/Reza-namvaran/EventHub/auth-service/internal/adapters/inbound/http"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/adapters/outbound"
	port "github.com/Reza-namvaran/EventHub/auth-service/internal/application/ports/outbound"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/application/usecases"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/infrastructure/config"
	"github.com/Reza-namvaran/EventHub/auth-service/internal/infrastructure/server"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var idp port.IdentityProvider
	if cfg.Env == "development" {
		idp = outbound.NewMockIdentityProvider(nil)
	}
	authenticate := usecases.NewAuthenticateUser(idp)
	validate := usecases.NewValidateToken(idp)
	handler := httpadapter.NewHandler(authenticate, validate, log)
	srv := server.New(cfg, handler.Routes(), log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return srv.Run(ctx)
}
