#!/bin/bash
# 重启 Zoekt webserver（带 -rpc 启用 /api/ JSON 端点）
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
if [ -f /tmp/zoekt.pid ]; then
    kill $(cat /tmp/zoekt.pid) 2>/dev/null
    sleep 2
fi
cd "$GP"
setsid ./zoekt-bin/zoekt-webserver -index "$GP/data/zoekt-index" -listen :6070 -rpc > /tmp/zoekt.log 2>&1 < /dev/null &
echo $! > /tmp/zoekt.pid
echo "Zoekt started with -rpc, PID: $(cat /tmp/zoekt.pid)"
