#!/bin/bash
# 重建代码图谱（全量；按仓库事务性 upsert，可重复执行）
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
"$GP/services/zoekt-graph/zoekt-graph" build \
    -repos "$GP/repos" \
    -db "$GP/data/graph.db"
