BINARY := dialhard
PREFIX ?= $(HOME)/.local
VERSION ?= 1.0.0
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
DATE := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/dialhard/dialhard-cli/internal/version.Version=$(VERSION) \
	-X github.com/dialhard/dialhard-cli/internal/version.Commit=$(COMMIT) \
	-X github.com/dialhard/dialhard-cli/internal/version.Date=$(DATE)

.PHONY: build test check install uninstall clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/dialhard

test:
	go test -race -count=1 ./...

check:
	go vet ./...
	go test -count=1 -run TestMarketplace ./...

install: build
	install -d "$(PREFIX)/bin"
	install -m 755 $(BINARY) "$(PREFIX)/bin/$(BINARY)"

uninstall:
	rm -f "$(PREFIX)/bin/$(BINARY)"

clean:
	rm -f $(BINARY) coverage.out
