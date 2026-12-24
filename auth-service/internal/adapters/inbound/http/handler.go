package http

import (
	"encoding/json"
	"log/slog"
	nethttp "net/http"

	"github.com/Reza-namvaran/EventHub/auth-service/internal/application/usecases"
)

type Handler struct {
	authenticate *usecases.AuthenticateUser
	validate     *usecases.ValidateToken
	log          *slog.Logger
}

func NewHandler(a *usecases.AuthenticateUser, v *usecases.ValidateToken, log *slog.Logger) *Handler {
	return &Handler{authenticate: a, validate: v, log: log}
}

func (h *Handler) Routes() nethttp.Handler {
	mux := nethttp.NewServeMux()
	mux.HandleFunc("GET /health", h.health)
	return mux
}

func writeJSON(w nethttp.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
