.PHONY: build test vet run clean

BIN := bin/puretun
PKG := ./...
LDFLAGS := -X github.com/jenvan/puretun/cmd/puretun/cmd.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
           -X github.com/jenvan/puretun/cmd/puretun/cmd.BuildTime=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)

build:
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/puretun

test:
	go test -race $(PKG)

vet:
	go vet $(PKG)

run: build
	./$(BIN) serve -c configs/puretun.yaml

clean:
	rm -rf bin
