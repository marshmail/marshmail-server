VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/marshmail/marshmail-server/internal/version.Version=$(VERSION)

SQLC := github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1

.PHONY: build test lint run sqlc openapi

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/marshmail-server ./cmd/marshmail-server

test:
	go test -race ./...

lint:
	golangci-lint run ./...

run:
	MARSHMAIL_LOG_FORMAT=text go run ./cmd/marshmail-server serve

# Regenerate internal/store/sqlcgen from migrations/ and internal/store/queries/.
sqlc:
	go run $(SQLC) generate

# Regenerate api/openapi.yaml from the huma operations (no database needed).
openapi:
	go run ./cmd/marshmail-openapi
