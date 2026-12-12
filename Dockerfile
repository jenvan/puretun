FROM golang:1.26-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /puretun ./cmd/puretun

FROM scratch
COPY --from=builder /puretun /puretun
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
WORKDIR /data
EXPOSE 42222 8080
ENTRYPOINT ["/puretun"]
CMD ["serve"]
