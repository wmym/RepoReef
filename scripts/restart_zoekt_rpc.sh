#!/bin/bash
# 杀掉所有 zoekt-webserver 进程，重启带 -rpc
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
pkill -f zoekt-webserver
sleep 3
pkill -9 -f zoekt-webserver 2>/dev/null
sleep 1
cd "$GP"
setsid ./zoekt-bin/zoekt-webserver -index "$GP/data/zoekt-index" -listen :6070 -rpc > /tmp/zoekt.log 2>&1 < /dev/null &
echo $! > /tmp/zoekt.pid
echo "New PID: $(cat /tmp/zoekt.pid)"
sleep 40
echo "=== cmdline ==="
cat /proc/$(cat /tmp/zoekt.pid)/cmdline | tr '\0' ' '
echo ""
echo "=== healthz ==="
curl -sI -m 5 http://localhost:6070/healthz | head -1
