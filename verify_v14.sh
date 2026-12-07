#!/bin/bash
# v1.4.0 端到端验证
echo "== 服务健康 =="
for p in "6070/healthz:zoekt" "6080/metrics:mcp" "6090:ui" "6110/graph/api/stats:graph"; do
  url="${p%%:*}"; name="${p##*:}"
  code=$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://localhost:$url")
  echo "  $name ($url): $code"
done

echo "== tools/list (2026-07-28 无握手协议) =="
curl -s -m 10 -X POST http://localhost:6080/mcp \
  -H 'Content-Type: application/json' -H 'Mcp-Method: tools/list' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print('  tools:', [t['name'] for t in d['result']['tools']])"

call() {  # call <name> <args-json>
  curl -s -m 60 -X POST http://localhost:6080/mcp \
    -H 'Content-Type: application/json' -H 'Mcp-Method: tools/call' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"name\":\"$1\",\"arguments\":$2}}"
}

echo "== read_topic 正常分支: 'design patterns' =="
call read_topic '{"topic":"design patterns","max_docs":5}' \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['result']['content'][0]['text'][:800])"

echo; echo "== read_topic 无文档分支: 'useState' (代码主题) =="
call read_topic '{"topic":"useState"}' \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['result']['content'][0]['text'][:400])"

echo; echo "== read_topic 零命中分支: 'quantum blockchain xyzzy' =="
call read_topic '{"topic":"quantum blockchain xyzzy"}' \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['result']['content'][0]['text'][:400])"
