.PHONY: build build-linux test vet run clean web-install web-build web-dev release release-check

BIN := bin/puretun
BIN_LINUX := bin/puretun-linux-amd64
PKG := ./...
LDFLAGS := -X github.com/jenvan/puretun/cmd/puretun/cmd.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
           -X github.com/jenvan/puretun/cmd/puretun/cmd.BuildTime=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)

build:
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/puretun

build-linux:
	@mkdir -p bin
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "$(LDFLAGS) -s -w" -o $(BIN_LINUX) ./cmd/puretun

test:
	go test -race $(PKG)

vet:
	go vet $(PKG)

run: build
	./$(BIN) serve

clean:
	rm -rf bin

web-install:
	cd frontend && pnpm install --frozen-lockfile

web-build:
	cd frontend && pnpm run build

web-dev:
	cd frontend && pnpm run dev

release: web-build build-linux

release-check: build
	./scripts/release-check.sh
