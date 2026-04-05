APP_NAME := grinex-rate-service
BIN_DIR  := bin
BIN      := $(BIN_DIR)/app

GO       ?= go
GOFLAGS  ?=
LDFLAGS  := -s -w

DB_DSN   ?= postgres://app:app@localhost:5432/rates?sslmode=disable

.PHONY: build
build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/app

.PHONY: run
run:
	$(GO) run ./cmd/app

.PHONY: test
test:
	$(GO) test -race -cover -count=1 ./...

.PHONY: test-integration
test-integration:
	$(GO) test -race -count=1 -tags=integration ./...

.PHONY: lint
lint:
	golangci-lint run ./...

.PHONY: proto
proto:
	buf generate

.PHONY: mocks
mocks:
	mockery

.PHONY: migrate-up
migrate-up:
	goose -dir migrations postgres "$(DB_DSN)" up

.PHONY: migrate-down
migrate-down:
	goose -dir migrations postgres "$(DB_DSN)" down

.PHONY: docker-build
docker-build:
	docker build -t $(APP_NAME):latest .

.PHONY: clean
clean:
	rm -rf $(BIN_DIR)
