# syntax=docker/dockerfile:1
# 多阶段：前端构建（Vite + postbuild）→ Go 单二进制（内嵌 dist）→ 最小运行镜像。

FROM node:26-alpine AS web
RUN corepack enable
WORKDIR /src
COPY frontend/package.json frontend/pnpm-lock.yaml ./frontend/
RUN cd frontend && pnpm install --frozen-lockfile
COPY frontend ./frontend
RUN mkdir -p internal/web && cd frontend && pnpm run build

FROM golang:1.26.12-alpine AS build
ARG VERSION=dev
ARG BUILD_TIME=unknown
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X github.com/jenvan/puretun/cmd/puretun/cmd.Version=${VERSION} -X github.com/jenvan/puretun/cmd/puretun/cmd.BuildTime=${BUILD_TIME}" \
    -o /puretun ./cmd/puretun

FROM scratch
COPY --from=build /puretun /puretun
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
WORKDIR /data
EXPOSE 42222 8080
ENTRYPOINT ["/puretun"]
CMD ["serve"]
