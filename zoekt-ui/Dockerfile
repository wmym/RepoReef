# 编译 zoekt-ui（纯 Go 静态二进制，前端文件嵌入）
FROM golang:1.26-alpine AS builder
ENV GOPROXY=https://goproxy.cn,direct
WORKDIR /src
COPY go.mod ./
COPY main.go ./
COPY static ./static
RUN go mod tidy && CGO_ENABLED=0 go build -ldflags="-s -w" -o /zoekt-ui .

# 运行阶段：基于索引镜像（自带 zoekt-git-index + git），容器内可直接建索引，
# 无需嵌套 docker。前置：本地已有 good_project-indexer:latest 与 zoekt-graph:latest
# 镜像（先构建/加载它们）。另内置 zoekt-graph 二进制（同为 debian bookworm，glibc 兼容），
# 供管理页「重建图谱」在容器内直接执行。
FROM good_project-indexer:latest
COPY --from=builder /zoekt-ui /usr/local/bin/zoekt-ui
COPY --from=zoekt-graph:latest /usr/local/bin/zoekt-graph /usr/local/bin/zoekt-graph
ENV GP_ROOT=/gp
EXPOSE 6090
ENTRYPOINT ["zoekt-ui"]
