# 编译阶段
FROM golang:1.26-alpine AS builder
RUN apk add --no-cache git
ENV GOPROXY=https://goproxy.cn,direct
WORKDIR /build
RUN go install github.com/sourcegraph/zoekt/cmd/zoekt-git-index@latest && \
    go install github.com/sourcegraph/zoekt/cmd/zoekt-webserver@latest

# 运行阶段
FROM alpine:3.19
RUN apk add --no-cache git ca-certificates
COPY --from=builder /go/bin/zoekt-git-index /usr/local/bin/
COPY --from=builder /go/bin/zoekt-webserver /usr/local/bin/
WORKDIR /data
EXPOSE 6070
