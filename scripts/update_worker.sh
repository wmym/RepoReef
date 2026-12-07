#!/bin/bash
# update_worker.sh — 一键更新轨道：拉取(可选) → 增量索引 → 图谱 → 项目摘要
# 用法: bash update_worker.sh [--pull]
#   --pull   先对所有已有仓库 git pull --depth 1（更新到新版本）
# 轨道化设计（借鉴 Opyt rails）:
#   - 每步独立日志 + 退出码，单步失败不阻塞后续独立步骤
#   - 结束输出汇总表；任一步失败则整体退出码 1
set -u
cd "$(dirname "$0")/.."

STAMP=$(date +%Y%m%d_%H%M)
LOGDIR="logs/update_$STAMP"
mkdir -p "$LOGDIR"

declare -a NAMES=()
declare -a RESULTS=()
declare -a SECS=()

run_step() {  # run_step <序号> <名称> <命令...>
    local seq="$1" name="$2"; shift 2
    local logf="$LOGDIR/${seq}-${name// /_}.log"
    echo "== [$seq] $name 开始 $(date +%H:%M:%S) ==" | tee -a "$LOGDIR/summary.log"
    local t0=$SECONDS
    if "$@" >"$logf" 2>&1; then
        RESULTS+=("OK"); NAMES+=("$name")
    else
        RESULTS+=("FAIL(${?})"); NAMES+=("$name")
        echo "   !! $name 失败，退出码 $?，日志: $logf" | tee -a "$LOGDIR/summary.log"
    fi
    SECS+=("$((SECONDS - t0))")
    echo "   -- $name 结束，耗时 $((SECONDS - t0))s" | tee -a "$LOGDIR/summary.log"
}

# ---- 步骤 0（可选）: 拉取更新已有仓库 ----
if [ "${1:-}" = "--pull" ]; then
    run_step 00 "pull-repos" bash -c '
        fail=0
        for d in repos/*/.git; do
            r=$(dirname "$d")
            git -C "$r" pull --depth 1 || { echo "PULL FAIL: $r"; fail=1; }
        done
        exit $fail'
fi

# ---- 步骤 1: 增量索引（新增仓库；更新过的仓库请先用 update_repo.sh 删分片） ----
run_step 01 "incremental-index" bash scripts/incremental_index.sh

# ---- 步骤 2: 代码图谱（全量重建） ----
run_step 02 "build-graph" bash scripts/build_graph.sh

# ---- 步骤 3: 项目摘要 ----
run_step 03 "project-index" python3 scripts/build_project_index.py

# ---- 步骤 4: 重启相关服务（独立脚本避免 pkill 自匹配，仅在跑才重启） ----
run_step 04 "restart-services" bash scripts/restart_services.sh

# ---- 汇总 ----
echo
echo "======== 更新汇总 $STAMP ========"
overall=0
for i in "${!NAMES[@]}"; do
    printf "  %-18s %-10s %ss\n" "${NAMES[$i]}" "${RESULTS[$i]}" "${SECS[$i]}"
    [[ "${RESULTS[$i]}" == OK ]] || overall=1
done
echo "日志目录: $LOGDIR"
exit $overall
