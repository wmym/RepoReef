#!/bin/bash
# update_repo.sh — 更新指定仓库并重建其索引
# 用法: bash scripts/update_repo.sh owner__name1 [owner__name2 ...]
# （仓库目录名即 repos/ 下的名字，如 gin-gonic__gin）
set -e
cd "$(dirname "$0")/.."

[ $# -ge 1 ] || { echo "用法: bash scripts/update_repo.sh owner__name1 [owner__name2 ...]"; exit 1; }

echo "== 1. 拉取新代码（浅克隆 pull） =="
for name in "$@"; do
    if [ -d "repos/$name/.git" ]; then
        echo "  pull: $name"
        git -C "repos/$name" pull --depth 1 || echo "  WARN: $name pull 失败（可手动 rm -rf 后重克隆）"
    else
        echo "  SKIP: repos/$name 不存在"
    fi
done

echo "== 2. 删除这些仓库的旧索引分片（强制重索引） =="
for name in "$@"; do
    rm -f data/zoekt-index/"${name}"_v16.*.zoekt
done

echo "== 3. 增量索引（只补缺失的） =="
bash scripts/incremental_index.sh

echo
echo "完成。别忘了重建图谱和项目摘要："
echo "  bash scripts/build_graph.sh && python3 scripts/build_project_index.py && docker compose -f deploy/docker-compose.yml restart graph"
