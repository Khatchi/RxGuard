ifneq (,$(wildcard .env))
include .env
export PORT LOG_LEVEL ENV DATABASE_URL REDIS_URL AUTH_DISABLED CORS_ALLOWED_ORIGINS RATE_LIMIT_FREE RATE_LIMIT_DEVELOPER RATE_LIMIT_ENTERPRISE RATE_LIMIT_WINDOW_SECONDS OPENFDA_API_KEY
endif

DATABASE_URL ?= postgres://rxguard:rxguard_dev@localhost:5439/rxguard?sslmode=disable
REDIS_URL ?= redis://localhost:6380/0

.PHONY: up down sqlc migrate seed ingest-us ingest-us-sample refresh-us verify prune create-key list-keys revoke-key run-api build-cli install-cli test test-clinical test-integration bench vet

up:
	docker compose -f deployments/docker-compose.yml up -d

down:
	docker compose -f deployments/docker-compose.yml down

sqlc:
	sqlc generate

migrate:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl migrate

seed:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl seed --verify --publish

ingest-us-sample:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl ingest-us --download-ndc --limit "$${LIMIT:-1000}" --verify --publish

ingest-us:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl ingest-us --download-ndc --verify --publish

refresh-us: ingest-us prune

verify:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl verify

prune:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl prune --keep "$${KEEP:-2}"

create-key:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl create-key --owner "$${OWNER:-local-dev}" --tier "$${TIER:-developer}"

list-keys:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl list-keys

revoke-key:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/etl revoke-key --prefix "$(PREFIX)"

run-api:
	DATABASE_URL="$(DATABASE_URL)" REDIS_URL="$(REDIS_URL)" go run ./cmd/api

build-cli:
	go build -trimpath -o bin/rxguard ./cmd/rxguard

install-cli:
	go install ./cmd/rxguard

test:
	go test -race -v ./...

test-clinical:
	go test -race -v ./internal/domain/cds/...

test-integration:
	DATABASE_URL="$(DATABASE_URL)" REDIS_URL="$(REDIS_URL)" go test -tags=integration -race -count=1 -v ./tests/integration/...

bench:
	go test -bench=. -benchmem ./internal/domain/cds/...

vet:
	go vet ./...
	sqlc vet
