#!/bin/bash
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
cd "$GP"
# 停掉 Docker 容器
docker compose down 2>/dev/null
echo "Docker 容器已停止"

# 直接运行 Zoekt
./zoekt-bin/zoekt-webserver -index "$GP/data/zoekt-index" -listen :6070 > /tmp/zoekt.log 2>&1 &
ZOEKT_PID=$!
echo "Zoekt PID: $ZOEKT_PID"
echo $ZOEKT_PID > /tmp/zoekt.pid

sleep 30
echo "=== 日志 ==="
tail -5 /tmp/zoekt.log
echo "=== HTTP ==="
curl -sI -m 10 http://localhost:6070 | head -2
