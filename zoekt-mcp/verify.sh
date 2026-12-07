#!/bin/bash
# 提取 zoekt-mcp 二进制并用 JSON-RPC 验证三个工具
set -e
cd "$(dirname "$0")"

docker create --name mcp-extract zoekt-mcp:latest >/dev/null
docker cp mcp-extract:/usr/local/bin/zoekt-mcp ./zoekt-mcp
docker rm mcp-extract >/dev/null
chmod +x ./zoekt-mcp
echo "=== 二进制提取完成 ==="
ls -la ./zoekt-mcp

# 验证 1: stdio 模式 - initialize + tools/list + search_code
echo ""
echo "=== 测试 1: initialize + tools/list (stdio) ==="
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
  sleep 2
} | ZOEKT_URL=http://localhost:6070 ./zoekt-mcp 2>/dev/null > /tmp/mcp_test1.out

python3 - <<'EOF'
import json
lines = open('/tmp/mcp_test1.out').read().strip().split('\n')
for line in lines:
    if not line.strip():
        continue
    d = json.loads(line)
    if d.get('id') == 1:
        print('initialize OK, server:', d['result']['serverInfo'])
    elif d.get('id') == 2:
        tools = [t['name'] for t in d['result']['tools']]
        print('tools:', tools)
EOF

# 验证 2: search_code
echo ""
echo "=== 测试 2: search_code sym: 语法 ==="
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_code","arguments":{"query":"sym:ParseConfig","max_results":3}}}'
  sleep 3
} | ZOEKT_URL=http://localhost:6070 ./zoekt-mcp 2>/dev/null > /tmp/mcp_test2.out

python3 - <<'EOF'
import json
for line in open('/tmp/mcp_test2.out'):
    if not line.strip():
        continue
    d = json.loads(line)
    if d.get('id') == 2:
        r = d['result']['content'][0]['text']
        print(r[:800])
EOF

# 验证 3: list_repos
echo ""
echo "=== 测试 3: list_repos (filter: gin) ==="
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_repos","arguments":{"query":"gin"}}}'
  sleep 3
} | ZOEKT_URL=http://localhost:6070 ./zoekt-mcp 2>/dev/null > /tmp/mcp_test3.out

python3 - <<'EOF'
import json
for line in open('/tmp/mcp_test3.out'):
    if not line.strip():
        continue
    d = json.loads(line)
    if d.get('id') == 2:
        print(d['result']['content'][0]['text'][:600])
EOF

# 验证 4: get_file
echo ""
echo "=== 测试 4: get_file ==="
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_file","arguments":{"repo":"gin-gonic__gin","path":"gin.go"}}}'
  sleep 3
} | ZOEKT_URL=http://localhost:6070 ./zoekt-mcp 2>/dev/null > /tmp/mcp_test4.out

python3 - <<'EOF'
import json
for line in open('/tmp/mcp_test4.out'):
    if not line.strip():
        continue
    d = json.loads(line)
    if d.get('id') == 2:
        print(d['result']['content'][0]['text'][:500])
EOF
