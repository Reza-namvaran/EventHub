package config

import (
	"fmt"
	"os"
	"time"
)

type Config struct {
	Env             string
	Port            string
	ShutdownTimeout time.Duration
}

func Load() (Config, error) {
	timeout, err := time.ParseDuration(getenv("SHUTDOWN_TIMEOUT", "10s"))
	if err != nil {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT: %w", err)
	}
	if timeout <= 0 {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT: must be greater than zero, got %s", timeout)
	}
	return Config{
		Env:             getenv("APP_ENV", "development"),
		Port:            getenv("PORT", "8080"),
		ShutdownTimeout: timeout,
	}, nil
}

func getenv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
