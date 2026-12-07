#!/bin/bash
# read_topic 零命中分支验证
curl -s -m 60 -X POST http://localhost:6080/mcp \
  -H 'Content-Type: application/json' -H 'Mcp-Method: tools/call' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_topic","arguments":{"topic":"zzzqxwv nonexisttopic"}}}' \
  | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['result']['content'][0]['text'][:500])"
