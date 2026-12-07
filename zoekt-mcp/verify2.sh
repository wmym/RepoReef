#!/bin/bash
cd "$(dirname "$0")"

echo "=== 普通 text 搜索测试 ==="
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_code","arguments":{"query":"context.WithTimeout","max_results":3}}}'
  sleep 4
} | ZOEKT_URL=http://localhost:6070 ./zoekt-mcp 2>/dev/null | python3 -c "
import json,sys
for line in sys.stdin:
    if not line.strip(): continue
    d = json.loads(line)
    if d.get('id') == 2:
        print(d['result']['content'][0]['text'][:900])
"

echo ""
echo "=== HTTP (Streamable) 模式测试 ==="
setsid env ZOEKT_URL=http://localhost:6070 ZOEKT_MCP_HTTP_ADDR=:6080 ./zoekt-mcp > /tmp/zoekt-mcp-http.log 2>&1 < /dev/null &
sleep 2
MCP_PID=$(pgrep -f 'zoekt-mcp' | head -1)
echo "HTTP server PID: $MCP_PID"

# MCP Streamable HTTP: POST initialize
curl -s -m 10 -X POST http://localhost:6080/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}' | head -c 400
echo ""
