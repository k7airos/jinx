GO ?= go
VERSION ?= $(shell tr -d '[:space:]' < VERSION 2>/dev/null || echo 0.0.0-dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

LDFLAGS_BACKEND = -ldflags="-linkmode=external -X jinx/internal/version.Version=$(VERSION) -X jinx/internal/version.Commit=$(COMMIT) -X jinx/internal/version.BuildTime=$(BUILD_TIME)"
LDFLAGS_DESKTOP = -ldflags="-X jinx-desktop/version.Version=$(VERSION) -X jinx-desktop/version.Commit=$(COMMIT) -X jinx-desktop/version.BuildTime=$(BUILD_TIME)"
GOFLAGS_MAC = -ldflags=-linkmode=external

.PHONY: test race vet check build-check version

version:
	@echo "version=$(VERSION) commit=$(COMMIT) build_time=$(BUILD_TIME)"

test:
	$(GO) test $(GOFLAGS_MAC) ./... -count=1 -timeout=180s

race:
	$(GO) test -race $(GOFLAGS_MAC) ./... -count=1 -timeout=240s

vet:
	$(GO) vet ./...

# Multiple package targets check compilation without leaving executable files.
build-check:
	$(GO) build $(LDFLAGS_BACKEND) ./cmd/...

check: test vet build-check
