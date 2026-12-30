GO ?= go
PNPM ?= pnpm
GOLANGCI_LINT ?= $(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS = -s -w -X main.version=$(VERSION)
GOFILES = cmd internal web/embed.go

.PHONY: web build test test-short test-race lint fmt check docker

# The Go binary embeds web/dist, so run web before build.
web:
	cd web && $(PNPM) install --frozen-lockfile && $(PNPM) build

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/piper$(shell $(GO) env GOEXE) ./cmd/piper

# Includes the tests that need Chrome or Chromium.
test:
	$(GO) test ./...

test-short:
	$(GO) test -short ./...

test-race:
	$(GO) test -race ./...

lint:
	$(GO) vet ./...
	$(GOLANGCI_LINT) run
	cd web && $(PNPM) lint && $(PNPM) format:check && $(PNPM) typecheck

fmt:
	gofmt -w $(GOFILES)
	cd web && $(PNPM) format

check:
	test -z "$$(gofmt -l $(GOFILES))"
	$(MAKE) web lint test test-race build
	cd web && $(PNPM) test

docker:
	docker build --build-arg VERSION=$(VERSION) -t piper .
