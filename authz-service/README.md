# Authorization Service

The Authorization Service is a component of the EventHub platform responsible for checking user permissions.

## Architecture

The service follows Hexagonal Architecture (Ports and Adapters).

```text
authz-service/
├── cmd/
│   └── api/
│       └── main.go
├── internal/
│   ├── adapters/
│   │   ├── inbound/
│   │   │   └── http/
│   │   │       ├── handler.go
│   │   │       └── health.go
│   │   └── outbound/
│   │       └── memory_authorization_repository.go
│   ├── application/
│   │   ├── ports/
│   │   │   └── outbound/
│   │   │       └── authorization_repository.go
│   │   └── usecases/
│   │       └── check_permission.go
│   ├── domain/
│   │   ├── entities/
│   │   │   ├── permission.go
│   │   │   └── role.go
│   │   ├── errors/
│   │   └── valueobjects/
│   └── infrastructure/
│       ├── config/
│       └── server/
├── README.md
├── go.mod
└── tests/
    └── check_permission_test.go
```

## Requirements

- Go 1.27.5 or later

## Setup

Clone the repository:

```bash
git clone https://github.com/Reza-namvaran/EventHub.git
cd EventHub/authz-service
```

Download dependencies:

```bash
go mod download
```

## Run

Start the Authorization Service:

```bash
go run ./cmd/api
```

The service starts on port `8080`.

## Health Check

To check whether the service is running:

```bash
curl http://localhost:8080/health
```

Expected response:

```json
{
  "status": "ok"
}
```

## Run Tests

Run all tests:

```bash
go test ./...
```