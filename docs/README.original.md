# Good Project

自建的优质代码参考库：采集 GitHub 各语言/方向的高星项目，本地建立**全文搜索、代码关系图谱、项目发现**三种能力，为内网开发（及 AI 编码助手）提供范式与方法参考。

## 功能特性

| 能力 | 说明 |
|---|---|
| 全文/正则代码搜索 | 基于 Zoekt trigram 索引，支持 `sym:` / `repo:` / `lang:` / `file:` 查询语法，Web UI 可一键切换“仅代码 / 仅文档”范围 |
| 代码关系图谱 | 基于 tree-sitter 解析 12 种语言，**531 万符号 / 3512 万调用关系**；函数查询锁定在项目内（仓库内查"谁调用了 X / X 调用了谁"，跨项目同名聚合无意义），支持先定位符号定义位置再选仓库查询 |
| 项目发现 | 索引各项目 README 与元数据（star/语言/topic），按需求描述找到合适的参考项目 |
| MCP 服务 | 原生 Model Context Protocol，Claude Code / Cursor 等 AI 编码助手可直接调用 |
| Web UI | 现代化前端：搜索、仓库浏览、力导向图谱可视化、服务监控 |
| 零散上传 + 页面建索引 + 项目管理 | Web UI「管理」页（**需登录**）：上传项目压缩包（.zip/.tar.gz/.tgz，一次最多 10 个）自动落地 repos/；一键对**未索引**项目建 zoekt 索引（已索引项目不受影响）；项目删除（源码 + 分片）。容器部署中上传/索引直接写入宿主机目录 |
| 离线下载工具 | `services/zoekt-downloader/`：独立 Windows 单 exe + Web 页面（:6120），外网机器上扫描 GitHub TOP 项目、勾选浅克隆，拷回内网即可增量更新（manifest 与 scripts/collect.py 互通） |

## 架构

```
GitHub 采集 (scripts/collect.py, 语言×方向双维度 TOP N)
        │  浅克隆 repos/ (git, >200MB 跳过)
        ▼
   ┌─ zoekt-webserver :6070 ── 全文搜索 (trigram 索引)
   │
数据 ─┼─ zoekt-graph    :6110 ── 代码图谱 (tree-sitter + SQLite)
   │   │
   │   └─ scripts/build_project_index.py ── 项目摘要索引 (projects.json)
   │
   ├─ zoekt-mcp      :6080 ── MCP 服务 (AI 工具入口)
   └─ zoekt-ui       :6090 ── Web UI (统一入口, 反代各服务)
```

## 快速开始（Docker 交付）

前置：安装 Docker / Docker Compose。

**1. 构建镜像**

```bash
docker build -t good_project-indexer -f deploy/Dockerfile.indexer .   # zoekt 搜索引擎（先构建，ui 镜像基于它）
docker build -t zoekt-graph:latest services/zoekt-graph              # 代码图谱
docker build -t zoekt-mcp:latest services/zoekt-mcp                   # MCP 服务
docker build -t zoekt-ui:latest services/zoekt-ui                     # Web UI（含页面建索引能力）
```

**2. 准备数据**（首次部署执行；已有数据可跳过）

```bash
# 采集 GitHub 高星项目（无 Token 可用，慢；建议配置 GITHUB_TOKEN）
python3 scripts/collect.py --top 30 --max-size-mb 200 \
    --mirror https://gh-proxy.com/https://github.com

# 建 zoekt 搜索索引（每仓库一次，支持增量重复执行）
bash scripts/incremental_index.sh

# 建代码图谱（全量，679 仓库约 47 分钟）
bash scripts/build_graph.sh

# 建项目摘要索引（秒级）
python3 scripts/build_project_index.py
```

**3. 启动**

```bash
docker compose -f deploy/docker-compose.yml up -d
```

| 服务 | 地址 |
|---|---|
| Web UI | http://localhost:6090 |
| MCP 端点 | http://localhost:6080/mcp |
| 搜索 API | http://localhost:6070/api/search |
| 图谱 API | http://localhost:6110/graph/api/stats |

## MCP 工具（AI 推荐工作流）

AI 编码助手接入 MCP 后，推荐按此流程找参考：

> **find_projects**（找到合适的参考项目）→ **search_docs**（找设计思路）/ **search_code**（找实现代码）→ **find_callers / find_callees**（进入选定项目，看函数如何被使用/如何实现，repo 必填）→ **get_file**（读文件）

| 工具 | 用途 |
|---|---|
| find_projects | 按需求描述找参考项目（匹配 README/描述/topics，按 star 加权排序） |
| search_docs | **文档/方案搜索**：在 README/ARCHITECTURE/DESIGN/docs 中找设计思路 |
| search_code | 全文/正则代码搜索，支持 zoekt 语法 |
| list_repos | 列出已索引仓库 |
| find_callers | 在指定仓库内反查某函数被谁调用（repo 必填，项目级锁定） |
| find_callees | 在指定仓库内查询某函数调用了什么（repo 必填） |
| file_outline | 文件符号大纲（tree-sitter 精确/正则回退），长文件先看大纲再用 get_file 行范围读取，省 ~80% 上下文 |
| get_file | 拉取指定仓库文件内容（支持 start/end 行范围读取；search_code 结果经 zoekt+符号定义+仓库热度 RRF 融合排序） |

### 接入配置

```json
{ "mcpServers": { "good-project": { "url": "http://<主机IP>:6080/mcp", "type": "http" } } }
```

或 stdio 方式（单机）：`command: zoekt-mcp`，环境变量 `ZOEKT_URL` / `GRAPH_URL` / `PROJECTS_INDEX`。

## 配置

各服务环境变量（compose 已配置默认值）：

| 变量 | 服务 | 默认 | 说明 |
|---|---|---|---|
| ZOEKT_URL | mcp, ui | http://zoekt:6070 | zoekt webserver 地址 |
| GRAPH_URL | mcp, ui | http://graph:6110 | 图谱服务地址 |
| MCP_URL | ui | http://mcp:6080 | MCP 服务地址 |
| PROJECTS_INDEX | mcp | /data/projects.json | 项目摘要索引路径（按 mtime 热加载） |
| UI_ADDR | ui | :6090 | 前端监听地址 |
| GP_ROOT | ui | 部署相关 | 数据根目录（repos/ 与 data/ 所在处）；容器内为 /gp（卷映射见 deploy/docker-compose.yml），原生部署默认 $GP_ROOT |
| INDEX_MODE | ui | auto | 索引执行方式：auto（容器内直接执行 / 宿主机走 docker）/ direct / docker |
| MANAGE_TOKEN | ui | 文件生成 | 管理页密码；未设置时自动生成到 data/manage_token（容器部署用 `docker logs` 查看） |
| GRAPH_BIN | ui | 自动探测 | zoekt-graph 二进制路径（管理页「重建图谱」用；按 $GP_ROOT/services/zoekt-graph 与 PATH 探测，容器镜像已内置） |
| ZOEKT_MCP_HTTP_ADDR | mcp | :6080 | 置空则使用 stdio 传输 |

## 更新数据

```bash
# 1. 拉取新项目（增量，已克隆的跳过）
python3 scripts/collect.py --top 30 --max-size-mb 200 --mirror https://gh-proxy.com/https://github.com

# 2. 增量索引 + 重建图谱 + 重建项目摘要
bash scripts/incremental_index.sh
bash scripts/build_graph_one.sh <owner__repo>   # 按仓库增量图谱（推荐；或管理页「重建图谱」按钮）
bash scripts/build_graph.sh                     # 全量图谱（大批量更新时才需要）
python3 scripts/build_project_index.py

# 3. 重启图谱服务加载新数据
docker compose -f deploy/docker-compose.yml restart graph
```

> WSL2 单机开发部署（非 Docker）的详细操作见 `DEVELOPMENT.md`（内部部署笔记，未随仓库发布）。

### 离线场景：Windows 下载工具（zoekt-downloader）

内网无法直连 GitHub 时，在任意有外网的 Windows 机器上使用独立下载工具：

1. 拷贝 `services/zoekt-downloader/` 目录（含 `zoekt-downloader.exe`），双击运行（需安装 Git for Windows）
2. 浏览器自动打开 `http://localhost:6120`：勾选语言/方向维度 → 扫描（支持 Token 加速）→ 按星数/大小过滤勾选 → 镜像浅克隆到 exe 同目录 `repos/`
3. 把新的 `repos/*` 与 `manifest.json` 拷回内网 `$GP_ROOT/`（repos 合并、manifest 覆盖），执行上面第 2 步的增量索引三连即可

manifest 与 scripts/collect.py 格式互通：工具目录预置的 manifest.json 即内网最新清单，勾选下载即为增量。

少量新项目也可以不走下载工具：在内网 Web UI「管理」页登录后直接上传项目压缩包（需含 .git 目录），页面上一键创建搜索索引，还可删除不需要的项目（源码 + 分片一起清除）；图谱与项目摘要仍需在服务器执行第 2 步脚本重建。

## 规模参考

- 679 个仓库（15 语言 × 22 方向，GitHub TOP 30 去重，>200MB 过滤）
- zoekt 索引 686 分片；图谱 590 个含代码仓库、531 万符号、3512 万调用、329 万导入
- 采集清单 `manifest.json`（889 个候选，含跳过的大项目记录 `skipped_large_repos.md`）

## 技术栈

- 搜索：[Zoekt](https://github.com/sourcegraph/zoekt)（Apache-2.0）
- 图谱：[go-tree-sitter](https://github.com/smacker/go-tree-sitter)（MIT）+ SQLite（modernc 纯 Go）
- MCP：[mcp-go](https://github.com/mark3labs/mcp-go)（MIT）
- 前端：原生单页应用，无外部 CDN 依赖（适配内网），Go embed 单二进制

## 许可证

Apache-2.0
