#!/bin/bash
# 增量索引：只索引尚无分片的新仓库
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
cd "$GP"
count=0
for repo in repos/*/; do
    name=$(basename "$repo")
    if ls data/zoekt-index/"${name}"_v*.zoekt >/dev/null 2>&1; then
        continue
    fi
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
done
echo "增量索引完成，本次处理 $count 个仓库，总分片: $(ls data/zoekt-index/*.zoekt 2>/dev/null | wc -l)"
