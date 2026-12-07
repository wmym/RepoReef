# zoekt-graph: tree-sitter 代码图谱构建器 + 查询服务
# 注意: tree-sitter 语法库需要 cgo，必须用 Debian 基础镜像（glibc）编译，
# 编译出的二进制才能在 Ubuntu WSL 上运行
FROM golang:1.26-bookworm AS builder
ENV GOPROXY=https://goproxy.cn,direct
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN go mod tidy && CGO_ENABLED=1 go build -o /zoekt-graph .

FROM debian:bookworm-slim
COPY --from=builder /zoekt-graph /usr/local/bin/zoekt-graph
ENTRYPOINT ["zoekt-graph"]
