#!/bin/bash
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
cd "$GP/services/zoekt-graph"
cid=$(docker create zoekt-graph:latest)
docker cp "$cid:/usr/local/bin/zoekt-graph" ./zoekt-graph
docker rm "$cid" >/dev/null
chmod +x zoekt-graph
pkill -f 'zoekt-graph serve'
sleep 2
cd "$GP"
setsid ./services/zoekt-graph/zoekt-graph serve -db data/graph.db -addr :6110 \
    > /tmp/zoekt-graph.log 2>&1 < /dev/null &
sleep 3
echo "healthz: $(curl -s -m 5 http://localhost:6110/healthz)"
echo "stats (预热中，等待后台完成): $(curl -s -m 8 http://localhost:6110/graph/api/stats | head -c 120)"
