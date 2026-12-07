#!/bin/bash
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
cid=$(docker create zoekt-mcp:latest)
docker cp "$cid:/usr/local/bin/zoekt-mcp" "$GP/services/zoekt-mcp/zoekt-mcp"
docker rm "$cid" >/dev/null
pkill -f './zoekt-mcp'
sleep 2
cd "$GP/services/zoekt-mcp"
setsid env ZOEKT_URL=http://localhost:6070 ZOEKT_MCP_HTTP_ADDR=:6080 GRAPH_URL=http://localhost:6110 \
    PROJECTS_INDEX="$GP/data/projects.json" \
    ./zoekt-mcp > /tmp/zoekt-mcp-http.log 2>&1 < /dev/null &
sleep 3
echo "version: $(curl -s -m 5 http://localhost:6080/metrics | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])')"
