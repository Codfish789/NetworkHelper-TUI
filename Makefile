VERSION ?= 1.10.0
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo unknown)
UPDATE_PUBKEY      ?= $(NH_UPDATE_PUBKEY)
CORE_UPDATE_PUBKEY ?= $(NH_CORE_UPDATE_PUBKEY)
LDFLAGS  = -s -w -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.Version=$(VERSION) -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.Commit=$(COMMIT) -X github.com/Codfish789/NetworkHelper-TUI/internal/buildinfo.BuildDate=$(DATE)
ifneq ($(strip $(UPDATE_PUBKEY)),)
LDFLAGS += -X github.com/Codfish789/NetworkHelper-TUI/internal/updater.PinnedPublicKey=$(strip $(UPDATE_PUBKEY))
endif
ifneq ($(strip $(CORE_UPDATE_PUBKEY)),)
LDFLAGS += -X github.com/Codfish789/NetworkHelper-TUI/internal/updater.CorePinnedPublicKey=$(strip $(CORE_UPDATE_PUBKEY))
endif

.PHONY: build test race vet fmt dist clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/nhctl ./cmd/nhctl

fmt:
	gofmt -s -w .

vet:
	go vet ./...

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

dist:
	@rm -rf dist && mkdir -p dist
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nhctl-linux-amd64 ./cmd/nhctl
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nhctl-linux-arm64 ./cmd/nhctl
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nhctl-windows-amd64.exe ./cmd/nhctl
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nhctl-windows-arm64.exe ./cmd/nhctl
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nhctl-darwin-amd64 ./cmd/nhctl
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nhctl-darwin-arm64 ./cmd/nhctl

clean:
	rm -rf bin/nhctl bin/nhctl.exe dist/
