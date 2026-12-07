#!/bin/bash
# 全量重建索引：清空分片重来（索引损坏或大版本变更时用）
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
cd "$GP"
rm -f data/zoekt-index/*.zoekt
total=$(ls -d repos/*/ 2>/dev/null | wc -l)
echo "开始批量索引 $total 个仓库..."
count=0
for repo in repos/*/; do
    name=$(basename "$repo")
    if docker run --rm \
        -v "$GP/data/zoekt-index":/data/index \
        -v "$GP/repos":/repos:ro \
        good_project-indexer \
        zoekt-git-index -index /data/index -branches HEAD -allow_missing_branches "/repos/$name" \
        >/dev/null 2>&1; then
        echo "OK: $name"
    else
        echo "FAIL: $name"
    fi
    count=$((count + 1))
    if [ $((count % 20)) -eq 0 ]; then
        echo "--- 进度: $count/$total ---"
    fi
done
echo "索引完成！共处理 $count 个仓库"
echo "成功索引: $(ls data/zoekt-index/*.zoekt 2>/dev/null | wc -l) 个"
