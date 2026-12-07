# 编译 zoekt-mcp（纯 Go 静态二进制）
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct
WORKDIR /src
COPY go.mod ./
COPY main.go ./
RUN go mod tidy && CGO_ENABLED=0 go build -ldflags="-s -w" -o /zoekt-mcp .

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /zoekt-mcp /usr/local/bin/zoekt-mcp
ENTRYPOINT ["zoekt-mcp"]
