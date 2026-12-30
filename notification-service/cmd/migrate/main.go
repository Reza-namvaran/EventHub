// Command migrate applies notification-service's SQL migrations to its own database.
//
//	DATABASE_URL='postgres://postgres:pw@localhost:55432/notification_db?sslmode=disable' go run ./cmd/migrate
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"notification-service/internal/infrastructure/database"
)

func main() {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)

	applied, err := database.Migrate(ctx, conn)
	if err != nil {
		log.Fatalf("migrate: %v", err)
	}
	if len(applied) == 0 {
		fmt.Println("notification-service: database is up to date")
		return
	}
	fmt.Printf("notification-service: applied %v\n", applied)
}
