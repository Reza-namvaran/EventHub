# Event Service

Event management microservice for EventHub (Go, Hexagonal Architecture).

## Requirements

- Go 1.22+

## Run

```bash
cp .env.example .env
set -a; source .env; set +a   # Go does not load .env by itself
go run ./cmd/api
```

Check it:

```bash
curl http://localhost:8080/health   # {"status":"ok"}
```

Press `Ctrl+C` to stop; active requests are finished first.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `HTTP_PORT` | `8080` | HTTP listen port |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `SHUTDOWN_TIMEOUT` | `10s` | Max wait during shutdown |

## Test

```bash
go test ./...
```

## Structure

| Path | Role |
|---|---|
| `cmd/api` | Entry point and wiring |
| `internal/domain` | Entities and business rules |
| `internal/application` | Use cases and ports |
| `internal/adapters` | HTTP and other adapters |
| `internal/infrastructure` | Config, logger, server |
