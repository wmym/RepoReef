#!/bin/bash
echo '=== 1. UI 首页 ==='
curl -s -m 5 http://localhost:6090/ | grep -o '<title>[^<]*</title>'

echo '=== 2. /status 聚合数据 ==='
curl -s -m 10 http://localhost:6090/status | python3 -m json.tool

echo '=== 3. 搜索代理 (走 :6090) ==='
curl -s -m 15 -X POST http://localhost:6090/zoekt/api/search \
  -H 'Content-Type: application/json' \
  -d '{"q":"repo:gin-gonic__gin context.WithTimeout","opts":{"MaxDocDisplayCount":2}}' \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print('files matched:', len(d['Result']['Files']))"

echo '=== 4. 调一次 MCP 工具，验证指标采集 ==='
curl -s -m 15 -X POST http://localhost:6080/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_code","arguments":{"query":"lang:go func main","max_results":2}}}' \
  > /dev/null

echo '=== 5. MCP /metrics ==='
curl -s -m 5 http://localhost:6080/metrics | python3 -m json.tool
