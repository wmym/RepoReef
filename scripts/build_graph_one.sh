#!/bin/bash
# 按仓库增量构建图谱：只 upsert 指定仓库，其余仓库不动（秒级~分钟级，无需 47 分钟全量）
# 用法: bash build_graph_one.sh owner__repo
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
[ $# -ge 1 ] || { echo "用法: bash scripts/build_graph_one.sh owner__repo"; exit 1; }
name=$(basename "$1" /)   # 允许传结尾带 / 的路径形式
exec "$GP/services/zoekt-graph/zoekt-graph" build -repos "$GP/repos" -db "$GP/data/graph.db" -repo "$name"
