FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w \
    -X github.com/jenvan/puretun/cmd/puretun/cmd.Version=$(git describe --tags --always --dirty 2>/dev/null || echo dev) \
    -X github.com/jenvan/puretun/cmd/puretun/cmd.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    -o /puretun ./cmd/puretun

FROM scratch
COPY --from=builder /puretun /puretun
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
EXPOSE 22 80 443
ENTRYPOINT ["/puretun", "serve", "-c", "/etc/puretun/config.yaml"]
