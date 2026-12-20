package main

import (
	"log"
	"net/http"

	httpAdapter "github.com/Reza-namvaran/EventHub/authz-service/authz-service/internal/adapters/inbound/http"
)

func main() {
	handler := httpAdapter.NewHandler()

	server := &http.Server{
		Addr:    ":8080",
		Handler: handler.Routes(),
	}

	log.Println("Authorization service is running on :8080")

	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
