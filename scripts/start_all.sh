#!/bin/bash
# 统一启动脚本：Zoekt webserver (:6070) + zoekt-mcp (:6080) + zoekt-ui (:6090) + zoekt-graph (:6110)
# 用法: bash start_all.sh

# 数据根目录：默认取脚本自身所在目录（可在任意位置调用），GP_ROOT 环境变量可覆盖
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"

# --- 1. Zoekt webserver (带 -rpc 启用 /api/ JSON 端点) ---
pkill -f zoekt-webserver 2>/dev/null
sleep 2
cd $GP
setsid ./zoekt-bin/zoekt-webserver \
    -index $GP/data/zoekt-index \
    -listen :6070 -rpc > /tmp/zoekt.log 2>&1 < /dev/null &
echo "zoekt-webserver 启动中 (PID: $(pgrep -f zoekt-webserver | head -1))..."

# --- 2. zoekt-mcp HTTP 服务 (:6080/mcp + /metrics) ---
pkill -f './zoekt-mcp' 2>/dev/null
cd $GP/services/zoekt-mcp
setsid env ZOEKT_URL=http://localhost:6070 ZOEKT_MCP_HTTP_ADDR=:6080 GRAPH_URL=http://localhost:6110 \
    PROJECTS_INDEX=$GP/data/projects.json \
    ./zoekt-mcp > /tmp/zoekt-mcp-http.log 2>&1 < /dev/null &
echo "zoekt-mcp HTTP 启动中 (PID: $(pgrep -f 'zoekt-mcp$' | head -1))..."

# --- 3. zoekt-ui 前端 + 监控 (:6090) ---
pkill -f './zoekt-ui' 2>/dev/null
if [ -x $GP/services/zoekt-ui/zoekt-ui ]; then
    cd $GP/services/zoekt-ui
    setsid env ZOEKT_URL=http://localhost:6070 MCP_URL=http://localhost:6080 GRAPH_URL=http://localhost:6110 UI_ADDR=:6090 \
        ./zoekt-ui > /tmp/zoekt-ui.log 2>&1 < /dev/null &
    echo "zoekt-ui 启动中 (PID: $(pgrep -f 'zoekt-ui$' | head -1))..."
else
    echo "警告: zoekt-ui 二进制不存在，跳过"
fi

# --- 4. zoekt-graph 代码图谱服务 (:6110) ---
pkill -f "$GP/services/zoekt-graph/zoekt-graph serve" 2>/dev/null
if [ -x $GP/services/zoekt-graph/zoekt-graph ] && [ -f $GP/data/graph.db ]; then
    cd $GP/services/zoekt-graph
    setsid $GP/services/zoekt-graph/zoekt-graph serve \
        -db $GP/data/graph.db -addr :6110 > /tmp/zoekt-graph.log 2>&1 < /dev/null &
    echo "zoekt-graph 启动中 (PID: $(pgrep -f 'zoekt-graph serve' | head -1))..."
else
    echo "警告: zoekt-graph 二进制或 graph.db 不存在，跳过"
fi

# --- 5. 等待索引加载完成 ---
echo "等待索引加载..."
for i in $(seq 1 24); do
    if curl -s -m 3 http://localhost:6070/healthz > /dev/null 2>&1; then
        echo ""
        echo "=== 全部就绪 ==="
        echo "Web UI : http://localhost:6090  (新前端 + 监控 + 图谱)"
        echo "旧 UI  : http://localhost:6070  (Zoekt 自带)"
        echo "MCP    : http://localhost:6080/mcp"
        echo "Metrics: http://localhost:6080/metrics"
        echo "Graph  : http://localhost:6110/graph/api/stats"
        exit 0
    fi
    sleep 5
done
echo "警告: webserver 2 分钟内未就绪，查看日志: /tmp/zoekt.log"
exit 1
