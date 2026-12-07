# SPEC v1.5 — P1 技术设计

> 对应 PLAN_v1.5 的 4 个特性，文件级改动清单见 PLAN。

## F1 sym: 符号搜索（zoekt + universal-ctags）

### 现状
`sym:` 语法零命中：deploy/Dockerfile.indexer 的运行层只装了 `git tini`，zoekt 建索引时找不到 `ctags`，
分片里没有符号元数据。查询端无需改动（sym: 匹配发生在 webserver 对分片元数据的过滤）。

### 改动
- `deploy/Dockerfile.indexer` 运行层 `apt-get install` 增加 `universal-ctags`（zoekt 按 PATH 中的
  `ctags` 自动启用，见 zoekt doc/ctags.md）
- 重建镜像后执行 `scripts/index_all.sh` 全量重建（10 仓种子约 1-2 分钟）；原生 webserver 不需重启，
  自动热加载新分片

### 验证
- `POST zoekt /api/search {"q":"sym:readContext"}` 返回定义行
- MCP `search_code("sym:readContext")` 同样命中

## F2 get_file 压缩与 file_outline（zoekt-mcp）

### get_file 行范围
- 新增可选参数 `start` / `end`（1-based、含端点；仅给 start 默认到文件尾）
- 返回头注明 `range: start-end / total lines`；未传参保持旧行为（全量 + 512KB 截断），向后兼容

### file_outline 新工具
```
file_outline(repo, path) →
  L<line> <kind> <name>  逐行列表（最多 200 条）
```
- **主路径**：调 `graph /graph/api/search?name=<token>` 不可行（按名字查），改调 graph 新增的
  按文件查符号端点：`GET /graph/api/file_symbols?repo=R&file=F`
  （`SELECT name,kind,line FROM symbols WHERE repo=? AND file=? ORDER BY line`，已有
  `idx_symbols_file(repo,file)` 索引，单查询毫秒级）
- **回退路径**：graph 无该 repo/file 符号或服务不可达 → 语言感知正则大纲
  （python/js/ts/rust/go/java/markdown 各一组模式，见 SPEC 附录 A）
- 输出建议追加：`用 get_file 的 start/end 参数读取对应区段`

### MCP 版本
1.5.0 → **1.6.0**（新增工具 + 可选参数）

## F3 图谱按仓库增量构建

### zoekt-graph：build 增加 `-repo` 过滤
```
zoekt-graph build -repos <dir> -db <db> [-repo <name>]
```
`build()` 中 `os.ReadDir(reposDir)` 后若 `-repo` 非空，仅处理 `e.Name()==repo` 的条目
（其余跳过），upsert 语义不变（DELETE WHERE repo + INSERT）。full pass 输出前缀改为
`[incremental]`（带 -repo 时），便于日志区分。

### build_graph_one.sh
```bash
GP="${GP_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
[ $# -ge 1 ] || { echo "用法: bash scripts/build_graph_one.sh owner__repo"; exit 1; }
exec "$GP/services/zoekt-graph/zoekt-graph" build -repos "$GP/repos" -db "$GP/data/graph.db" -repo "$1"
```

### zoekt-ui：页面触发
- 二进制定位（自动）：`GRAPH_BIN` 环境变量 > `$GP_ROOT/services/zoekt-graph/zoekt-graph` > PATH；
  找不到 → 409 JSON `{"error":"未找到 zoekt-graph 二进制（容器部署需 ui 镜像内置）"}`
- `POST /graph/rebuild` `{"name":...}`（需登录，参数校验同 /project/delete）→ 单飞后台执行，
  立即返回 `{"started":true}`
- `GET /graph/rebuild/status` → `{running, repo, started_at, finished_at, error, log_tail}`
  （log_tail 保留末 40 行，构建中每 2s 由前端轮询）
- 执行命令：`<graphBin> build -repos $GP/repos -db $GP/data/graph.db -repo <name>`

### zoekt-ui 镜像：内置 zoekt-graph
```dockerfile
FROM good_project-indexer:latest
COPY --from=zoekt-graph:latest /usr/local/bin/zoekt-graph /usr/local/bin/zoekt-graph
```
（两个镜像同为 debian:bookworm-slim，glibc 兼容；容器内 -db/-repos 经 GP_ROOT=/gp 卷映射生效）

### UI 管理页
项目列表每行在「删除」旁加「重建图谱」ghost 按钮；点击 → POST → 轮询 status →
结果写入 #repo-msg（成功：`✓ 图谱已更新 <name>` / 失败：错误原文）。

### 验证
- `bash scripts/build_graph_one.sh bytedance__deer-flow` → graph stats repos 9→10（或 11），
  `find_callers(x, repo=bytedance__deer-flow)` 有结果
- 重建前后其他仓库的符号数不变（增量只动目标 repo）

## F4 search_code 多信号融合排序（zoekt-mcp）

### 算法（RRF，k=60）
对 zoekt 返回的文件列表重排序，每个文件累计分数：
```
score(file) = Σ_s 1/(60 + rank_s(file))
```
信号（缺一个就少一项，不报错）：
1. **zoekt_rank**：原顺序（每个文件取首次出现位置）
2. **def_rank**：从 query 提取 ≤3 个 ≥3 字符的标识符 token（剥离 zoekt 操作符/引号/标点），
   逐个调 `graph /graph/api/search?name=<token>&limit=60`，文件在其定义位置列表中的最佳名次
3. **star_rank**：repo 按 projects.json stars 降序的名次（同一 repo 的文件同分）
稳定排序（同分保持 zoekt 原序），输出头部加 `ranked by: zoekt + symbol-definition + repo-stars (RRF)`。

### 不变量
- 结果集合不变（只重排，不增删）；max_results 语义不变
- graph / projects 不可用时退化为纯 zoekt 序（与旧版一致）
- 只影响 MCP search_code；UI 搜索保持 zoekt 原序（后续观察后再决定）

## 附录 A：file_outline 正则回退模式

| 语言 | 模式（简述） |
|---|---|
| python | `^(async\s+)?def\s+(\w+)` / `^class\s+(\w+)` |
| js/ts | `^(export\s+)?(async\s+)?function\s*\*?\s+(\w+)` / `class\s+(\w+)` / `^export\s+const\s+(\w+)\s*=` |
| rust | `^\s*(pub\s+)?(async\s+)?fn\s+(\w+)` / `struct|enum|trait|impl` |
| go | `^func\s+(\([^)]+\)\s*)?(\w+)` / `^type\s+(\w+)` |
| java | `class|interface\s+(\w+)` |
| markdown | `^#{1,3}\s+(.+)` |

按扩展名选择模式，命中行输出 `L<line> <kind> <name>`，上限 200 条。
