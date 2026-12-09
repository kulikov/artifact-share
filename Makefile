GO = CGO_ENABLED=0 go

VERSION ?= dev
GIT_COMMIT = $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE = $(shell date -u +%Y%m%d%H%M%S)
LDFLAGS = -s -w -X main.version=$(VERSION) -X main.gitCommit=$(GIT_COMMIT) -X main.buildDate=$(BUILD_DATE)

DEV_ENV = BASE_URL=http://localhost:8080 \
	DATABASE_URL='postgres://postgres:postgres@localhost:5432/artifact_share?sslmode=disable' \
	MEMBER_DOMAIN=example.com \
	SESSION_KEY=local-dev-session-key-not-a-secret \
	DEV_LOGIN=true \
	MAIL_TRANSPORT=log \
	LOG_FORMAT=text \
	LOG_LEVEL=debug

.PHONY: all build lint lint-fix db run clean

all: build

build:
	mkdir -p bin
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/artifact-share ./cmd/artifact-share

lint:
	golangci-lint run

lint-fix:
	golangci-lint run --fix

db:
	docker compose up -d --wait postgres

run: db
	$(DEV_ENV) $(GO) run ./cmd/artifact-share

clean:
	rm -rf bin
