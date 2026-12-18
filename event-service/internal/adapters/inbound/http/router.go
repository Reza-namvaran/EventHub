// Package httpadapter is the inbound HTTP adapter.
package httpadapter

import "net/http"

func NewRouter() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	return mux
}
