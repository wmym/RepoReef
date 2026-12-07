#!/bin/bash
# restart_services.sh — 更新后重启相关服务（update_worker.sh 步骤 4 调用）
# 独立成脚本是为了避免 pkill -f 自匹配（bash -c 内联字符串会包含目标模式）
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if docker compose -f deploy/docker-compose.yml ps -q 2>/dev/null | grep -q .; then
    docker compose -f deploy/docker-compose.yml restart zoekt graph mcp ui
    echo "docker compose 服务已重启"
elif pgrep -f "zoekt-graph serve" >/dev/null; then
    pkill -f "zoekt-graph serve"
    sleep 1
    nohup ./services/zoekt-graph/zoekt-graph serve -db data/graph.db >/dev/null 2>&1 &
    echo "zoekt-graph 已重启（二进制模式，其余服务热加载）"
else
    echo "无运行中服务，跳过"
fi
