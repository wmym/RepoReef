# SPEC v1.4.0 — 技术设计

> 前置：本地环境恢复（docker load 镜像 → top10 仓库建索引/图谱/项目摘要）

## F1 Watchlist 哨兵采集

### 数据格式（watchlist.json，与 exe 同目录）

```json
{
  "entries": [
    {
      "id": "rate-limiting",
      "name": "限流",
      "keywords": ["rate limit", "rate limiter", "token bucket"],
      "language": "",          // 可选，空=不限
      "min_stars": 1000,
      "added_at": "2026-09-18"
    }
  ]
}
```

### zoekt-downloader 变更（main.go + index.html）

新增 API（均挂现有 :6120）：

| 端点 | 方法 | 行为 |
|---|---|---|
| `/api/watchlist` | GET | 读取 watchlist.json（不存在返回空 entries） |
| `/api/watchlist` | POST | 添加条目（id 唯一） |
| `/api/watchlist/delete` | POST | 按 id 删除 |
| `/api/scan/watch` | POST | 哨兵扫描：逐条目调 GitHub Search API（`q=keyword+language+stars>=N`），限速复用现有 6s 节流；返回合并去重的候选队列 |

哨兵评分（无 LLM，纯结构化）：

```
score = 3×(关键词命中 name) + 2×(命中 description) + 1×(命中 topics)
        + min(stars/10000, 3)          // 热度上限 3
        + (language 匹配 ? 1 : 0)
已收项目（manifest 有 name）直接过滤，不入队列。
```

前端：页签新增"关注清单"——左列条目管理（增删），右列"待审队列"表格（评分/命中原因/star/语言/是否已收），支持勾选 → 复用现有下载管线。扫描日志走现有 SSE/轮询通道。

## F2 read_topic（zoekt-mcp）

### 工具定义

```
read_topic(topic: string, repo?: string, max_docs?: int = 20)
```

### 实现（复用现有 zoekt HTTP 客户端）

1. 构造查询：`file:\.(md|markdown|rst|adoc)$ (topic关键词 OR拼接)`（repo 给定则加 `repo:^name$`）
2. 取回文档命中，按文件去重（同文件多行命中合并为一条，记录命中行号）
3. 排序组织：
   - 仓库优先级：manifest star 降序（projects.json 查询）
   - 文档类型权重：ARCHITECTURE/DESIGN(3) > docs/目录(2) > README(1) > 其他(0.5)
   - 同仓库内按权重、同权重按路径
4. 输出结构：

```json
{
  "topic": "rate limiting",
  "total_docs": 7,
  "reading_list": [
    {"seq":1, "repo":"...", "stars":89200, "doc":"ARCHITECTURE.md",
     "type":"architecture", "path":"...", "match_lines":[12,340], "snippet":"..."}
  ],
  "note": "按清单顺序用 get_file 读全文；同一方案演进看多仓库各自 ARCHITECTURE.md"
}
```

5. **零命中分支**：total_docs=0 时再查代码命中（去掉文件过滤），若代码有命中返回
   `"gaps": {"docs": 0, "code_hits": 12, "repos": [...], "message": "有代码无文档，改用 search_code"}`；
   代码也无命中返回 `"679 个项目中无此主题"`（repo 总数从 /api/list 现取）。

版本号 1.3.0 → 1.4.0。

## F3 update_worker.sh

```
用法: bash scripts/update_worker.sh [--pull]     # --pull 时先对所有已有仓库 git pull --depth 1
步骤: pull(可选) → scripts/incremental_index.sh → scripts/build_graph.sh → scripts/build_project_index.py
     → docker compose -f deploy/docker-compose.yml restart graph ui mcp(任一在跑才重启)
轨道化: 每步 (bash xx.sh) > logs/update_$(date +%Y%m%d_%H%M)/NN-步骤.log 2>&1
     记录 START/END/EXIT/$SECONDS；单步失败记录后继续下一步
结束: printf 汇总表（步骤/OK-FAIL/耗时秒），任一 FAIL 退出码 1
```

`scripts/update_repo.sh`（已写好）同步进交付集。

## 交付清单

- services/zoekt-downloader/{main.go, static/index.html} 更新 → 重新编译 exe（golang:1.26-bookworm 镜像）
- services/zoekt-mcp/main.go v1.4.0 → 重编译部署 + 验证 find_callers/read_topic
- scripts/update_worker.sh / scripts/update_repo.sh → WSL + Windows 备份
- README.md / DEVELOPMENT.md 更新（新工具表、watchlist 用法、worker 说明）
- seed.tar.gz 重新打包（脚本+watchlist 示例）；images.tar.gz 若 mcp/ui 镜像更新则同步重打

## 测试计划

1. 单元冒烟：watchlist API 增删读、哨兵评分纯函数
2. F1 端到端：加关注"rate limiting" → 哨兵扫描（真调 GitHub API，限速下约 1-2 分钟）→ 队列无已收项 → 勾选下载
3. F2 端到端：read_topic("rate limiting")、("CRDT")、("不存在的主题xyz") 三种分支
4. F3 故意断开 graph 依赖验证失败隔离
5. 回归：search_code/find_projects/find_callers 正常
