# RepoReef

**GoodProjectBackup** — 面向 AI 编码助手的自托管外部代码参考库。

[![Release](https://img.shields.io/github/v/release/wmym/RepoReef?style=flat-square&color=f0a63c)](https://github.com/wmym/RepoReef/releases)
[![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](services/zoekt-graph/go.mod)
[![MCP: 9 tools](https://img.shields.io/badge/MCP-9%20tools-6E56CF?style=flat-square)](#mcp-工具)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow?style=flat-square)](LICENSE)

> **给你正在使用的 coding agent 一个私有、可检索的参考代码库：由你挑选的仓库，通过 9 个 MCP 工具直接调用。**

- **精选，而非全网抓取。** 收录哪些仓库由你决定；RepoReef 在本地建索引，不附带任何语料。
- **检索 + 结构。** Zoekt trigram 负责文本与正则搜索，tree-sitter 调用图提供定义、调用者与被调用者，项目索引负责在库内发现项目。
- **Agent 可直接接入。** 9 个 MCP 工具支持 Streamable HTTP 与 stdio，可接 Claude Code、Cursor 和自建 agent；同时保留 HTTP API 与 Web UI 供人使用。

RepoReef 把一组手工挑选的 Git 仓库变成外部参考层。它不是又一个通用代码搜索引擎，也不使用语义或向量检索：搜索是词法的（Zoekt trigram）和结构的（tree-sitter 调用图）。把你信任的代码放进来，再让 agent 回答：这些项目是怎么解决眼前这个问题的？

它补足 codegraph 类工具：后者解释你自己的代码库，RepoReef 回答另一个问题——可信的外部项目是怎么做的。

## 为什么需要它

多数代码智能工具回答的是“我已有的代码”相关的问题。RepoReef 回答的是“我特意引入作为参考的代码”相关的问题。

| | RepoReef | codegraph / 代码搜索类工具 | GitHub 代码搜索 | Sourcegraph |
| --- | --- | --- | --- | --- |
| 回答的问题 | “可信的项目是怎么解决这个问题的？” | “这个代码库是怎么运作的？” | “这段字符串在 GitHub 上出现在哪？” | “这个符号在我们组织内被谁使用？” |
| 语料 | 你挑选的仓库 | 通常是你正在开发的仓库 | 公开的 GitHub | 组织的仓库 |
| 结构 | trigram 文本搜索 + 按仓库的 tree-sitter 调用图 | 单个项目的符号、引用与影响分析 | 文本与正则匹配 | 代码智能、引用与搜索 |
| Agent 接入 | 9 个 MCP 工具，Streamable HTTP 或 stdio | 编辑器与 CLI 集成 | Web UI 与 REST API | API 与企业集成 |
| 部署 | 自托管，源码不出内网 | 通常本地 | 托管 | 自托管或托管企业版 |

**与 codegraph / 代码搜索类工具的区别。** 它们最擅长回答关于你自己仓库的问题：找符号、列调用者、评估影响面。RepoReef 不替代那套索引，而是给 agent 第二份语料——你信任的外部项目——并且调用图始终按仓库隔离，因为一个项目里的 `Parse` 和另一个项目里的 `Parse` 不是同一个函数。

**与 GitHub 代码搜索的区别。** GitHub 搜索范围广、托管、以文本为先；它不提供本地精选语料，也没有可按仓库查询的调用图，其 API 并不是围绕 agent 的参考阅读流程设计的。RepoReef 可以索引从 GitHub 采集的仓库，但搜索、排序和项目发现都留在你的机器上。

**与 Sourcegraph 的区别。** Sourcegraph 面向大型组织内部代码的导航，强调深度代码智能与企业级管控。RepoReef 的范围更小：一个刻意维护的参考仓库集合，打包成容易挂到 coding agent 上的 MCP-native 层。两者服务不同的语料和不同的问题。

## 使用场景

- **给 agent 找参考实现。** Agent 用 `find_projects` 缩小仓库范围，用 `search_docs` 理解设计思路，再用 `search_code` 取出实现。它读外部代码的方式，和读你的代码一样。
- **对比不同项目如何使用同一套 API。** 在 Go、Python、TypeScript 仓库中搜索同一种写法；`repo:`、`lang:`、`file:` 过滤能把结果收窄。适合 retry/backoff、context 取消、连接池等模式。
- **构建团队私有参考库。** 收录内部镜像、vendor fork 或历史项目，再通过 MCP 暴露，不把源码发给托管服务。语料就是 `repos/` 里放的内容。
- **按主题完整阅读。** `read_topic` 生成跨仓库的有序阅读清单，`search_docs` 先找设计文档与 README，再进入代码。
- **在单个项目内跟踪调用链。** `file_outline` 概括文件结构，`get_file` 读取指定行段，`find_callers` / `find_callees` 沿该仓库的调用图前后追踪。
- **内网 / 离线环境。** 用 `services/zoekt-downloader/` 在有外网的 Windows 机器上采集仓库，把 `repos/` 与 `manifest.json` 带入内网，再在本地建索引。

### Agent 会拿到什么

下面是截图中样例库返回的一次 `search_code` 结果（stdio 传输，`query: "backoff"`，请求 3 条结果），内容有截断：

```text
query: backoff | showing 3 files, 8 matched lines | ranked by: zoekt + symbol-definition (RRF)

### go-retry-backoff / backoff.go (Go)
  L1: // Package retry provides exponential backoff helpers for Go services.
  L26: // Backoff returns the delay before the given attempt (0-based).
  L28: func (p Policy) Backoff(attempt int) time.Duration {
  L43: // Sleep waits for the backoff delay of the given attempt or until done closes.
  L45:   timer := time.NewTimer(p.Backoff(attempt))

### ts-fetch-client / src/retry.ts (TypeScript)
  L15: export function backoffDelay(attempt: number, opts: RetryOptions = DEFAULTS): number {
  L48:     await sleep(backoffDelay(attempt, options), init.signal ?? undefined);
```

随后 agent 可以调用 `get_file` 读取完整源码，或用 `find_callers` 查看符号在该仓库中的调用位置。

## 功能

| 能力 | 说明 |
| --- | --- |
| 全文与正则搜索 | Zoekt trigram 索引，支持 `sym:`、`repo:`、`lang:`、`file:` 查询；UI 可切换全部 / 仅代码 / 仅文档 |
| 代码图谱 | tree-sitter 解析 12 种语言的定义、调用和导入，写入 SQLite；支持查调用者、被调用者、文件大纲和仓库符号地图 |
| 项目发现 | `find_projects` 按 README、描述、topic 和 star 排序，先帮 agent 选参考项目，再读代码 |
| MCP 服务 | 9 个工具，支持 Streamable HTTP 与 stdio，可接入 Claude Code、Cursor 等 MCP 客户端 |
| Web UI | 搜索、仓库浏览、交互式调用图、服务监控，以及上传 / 建索引 / 删除的管理页 |
| 语料管理 | 按语言与方向采集 GitHub 项目，上传压缩包，给新项目建索引，删除项目及其索引分片 |
| 离线流程 | Windows 下载工具可在有外网的机器上扫描 GitHub，把 `repos/` 与 `manifest.json` 带入内网 |
| 混合排序 | MCP `search_code` 用符号定义命中和仓库热度对 Zoekt 结果做 RRF 重排 |

本快照中的 MCP 服务版本为 `1.6.0`。HTTP 与 MCP 接口仍按 pre-1.0 对待，依赖前请先阅读代码。

## 架构

![RepoReef 架构：Git 仓库经 Zoekt 索引、tree-sitter 调用图和项目索引，进入四个服务，再面向开发者与 AI agent](docs/assets/architecture.svg)

仓库先采集到 `repos/`（按 `owner__repo` 命名的浅克隆），再构建三类索引：用于文本搜索的 Zoekt trigram 分片、由 tree-sitter 生成的 SQLite 调用图，以及供项目发现使用的 `projects.json`。

四个服务都是独立的 Go 二进制：

- `zoekt-webserver`：提供 Zoekt 搜索 API。
- `zoekt-graph`：构建并查询 SQLite 代码图谱。
- `zoekt-mcp`：向 MCP 客户端暴露工具。
- `zoekt-ui`：内嵌前端，并反向代理其他服务。

## 快速开始（Docker）

### 前置条件

- Docker Engine + Compose v2
- Git
- Python 3.10+（采集器与项目摘要索引）
- 足够的磁盘空间；先用小语料试跑
- 可选：GitHub Token，用于提高 API 限额

### 1. 构建镜像

先构建 indexer。UI 镜像基于 indexer，并会复制 graph 二进制，因此顺序不能反。

```bash
docker build -t good_project-indexer -f deploy/Dockerfile.indexer .
docker build -t zoekt-graph:latest services/zoekt-graph
docker build -t zoekt-mcp:latest services/zoekt-mcp
docker build -t zoekt-ui:latest services/zoekt-ui
```

在仓库根目录执行 `make images` 会按相同顺序完成这四次构建。

镜像 tag `good_project-indexer`、Compose 服务名与容器名、端口以及运行时数据目录沿用旧标识，以免破坏现有部署；详见[名称与标识](#名称与标识)。

### 2. 采集一个小语料

采集器会扫描 15 种语言和 22 个方向，去重后浅克隆仓库。默认规模较大，下面先建一个小语料。

```bash
mkdir -p data/zoekt-index
export GITHUB_TOKEN=...   # 可选，但强烈建议
python3 scripts/collect.py --data-dir "$PWD" --top 3 --max-size-mb 50
```

没有 Token 时，GitHub Search 大约限制为每分钟 10 次请求。克隆不稳定时可加 `--mirror https://your-mirror.example/` 作为兜底前缀。

采集器会把 `manifest.json` 与 `repos/` 写入 `--data-dir` 指定的目录。仓库目录名为 `owner__repo`，并保留 `.git` 目录，Zoekt 索引需要它。

### 3. 构建索引

```bash
bash scripts/incremental_index.sh
docker compose -f deploy/docker-compose.yml run --rm graph build -repos /repos -db /data/graph.db
python3 scripts/build_project_index.py
```

- `scripts/incremental_index.sh` 只为尚无 Zoekt 分片的仓库建索引。
- Compose 的 `run` 命令使用 `graph` 服务的镜像与卷挂载，生成 `data/graph.db`。
- `scripts/build_project_index.py` 生成 `data/projects.json`，供 `find_projects` 使用。

### 4. 启动服务

```bash
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps
```

打开 UI 与 API：

| 服务 | 地址 |
| --- | --- |
| Web UI | <http://localhost:6090> |
| MCP 端点 | <http://localhost:6080/mcp> |
| Zoekt 搜索 API | <http://localhost:6070/api/search> |
| 代码图谱 API | <http://localhost:6110/graph/api/stats> |
| Zoekt 健康检查 | <http://localhost:6070/healthz> |
| 图谱健康检查 | <http://localhost:6110/healthz> |

首次启动可能较慢：镜像要编译 Zoekt 和 tree-sitter，索引时间随语料规模增长。

### 5. 获取管理密码

上传、删除、建索引、重建图谱都需要管理登录。未设置 `MANAGE_TOKEN` 时，UI 会在数据目录生成密码：

```bash
cat data/manage_token
```

在 UI 管理页用该密码登录，登录 cookie 有效期为 30 天。

## 使用自己的仓库

可以不使用 GitHub 采集器。把 Git 仓库按 `owner__repo` 命名放进 `repos/`，再建索引：

```bash
mkdir -p repos data/zoekt-index
git clone --depth 1 https://github.com/gin-gonic/gin repos/gin-gonic__gin
bash scripts/incremental_index.sh
docker compose -f deploy/docker-compose.yml run --rm graph build -repos /repos -db /data/graph.db
```

Zoekt 索引要求仓库保留 `.git` 目录。手工添加仓库时，`find_projects` 需要 `manifest.json` 条目并运行 `scripts/build_project_index.py` 才有结果；代码搜索与图谱不受影响。

## 使用 Web UI

![RepoReef Web UI 搜索 backoff 的样例库](docs/assets/ui-search.png)

这是内置 UI 在三个仓库的样例库上的检索效果；样例库只为截图创建，不随仓库提供。当前 UI 文案为中文；背后的服务与上文章节描述一致。

![RepoReef 宣传片预览：项目定位、架构、搜索界面与 MCP 工具](docs/assets/promo-preview.gif)

**宣传视频：** [RepoReef-promo-1080p.mp4](https://github.com/wmym/RepoReef/releases/download/v0.1.2/RepoReef-promo-1080p.mp4) —— 完整版 1080p 下载（43 秒，无声）。

- **搜索**：支持 `sym:Name`、`repo:name`、`lang:go`、`file:pattern`、精确短语、正则和 `-term` 排除；可切换全部 / 仅代码 / 仅文档。
- **仓库**：浏览已索引仓库，按名称过滤。
- **图谱**：输入仓库与符号，或先查符号定义位置。调用图始终锁定在单个仓库内；不同仓库里的同名函数不是同一个函数。
- **监控**：查看 Zoekt、图谱服务和 MCP 服务的健康状态与基础指标。
- **管理**：上传项目压缩包、为未索引项目建索引、删除项目、重建单个仓库的图谱；这些操作需要管理登录。

HTTP API 与 MCP 工具描述以英文为主。

### 上传项目

管理页支持 `.zip`、`.tar.gz`、`.tgz`，一个项目一个压缩包，一次最多 10 个、总量 4 GB。同名项目目录已存在时会跳过，不覆盖。

如需建立 Zoekt 索引，压缩包必须包含 `.git` 目录；否则 UI 会标记为无法建索引。压缩包会解压到 `repos/`；不要把不可信压缩包上传到公网可访问的实例。

## 接入 MCP 客户端

### Streamable HTTP

```json
{
  "mcpServers": {
    "reporeef": {
      "type": "http",
      "url": "http://<host>:6080/mcp"
    }
  }
}
```

### stdio

```json
{
  "mcpServers": {
    "reporeef": {
      "command": "<repo>/services/zoekt-mcp/zoekt-mcp",
      "env": {
        "ZOEKT_URL": "http://localhost:6070",
        "GRAPH_URL": "http://localhost:6110",
        "PROJECTS_INDEX": "<repo>/data/projects.json"
      }
    }
  }
}
```

工具调用中的仓库名为 `owner__repo` 形式，例如 `gin-gonic__gin`。

### MCP 工具

| 工具 | 用途 | 主要参数 |
| --- | --- | --- |
| `find_projects` | 按任务描述找参考项目 | `query`、`language`、`topic`、`limit` |
| `search_docs` | 搜索 README、架构文档和 `docs/` | `query`、`repo`、`path`、`max_results` |
| `search_code` | 全文、正则和 Zoekt 语法代码搜索 | `query`、`max_results` |
| `read_topic` | 跨仓库生成某主题的有序阅读清单 | `topic`、`repo`、`max_docs` |
| `list_repos` | 列出已索引仓库 | `query` |
| `get_file` | 读取文件，可按 1-based 行范围读取 | `repo`、`path`、`start`、`end` |
| `file_outline` | 获取文件的紧凑符号大纲 | `repo`、`path` |
| `find_callers` | 在单个仓库内查谁调用了某符号 | `name`、`repo`（必填） |
| `find_callees` | 在单个仓库内查某符号调用了谁 | `name`、`repo`（必填） |

推荐的 agent 工作流：

1. `find_projects` 选参考仓库。
2. `search_docs` 看设计，或 `search_code` 找实现。
3. 长文件先用 `file_outline`，再用 `get_file` 读取目标区段。
4. 在选定仓库内用 `find_callers` / `find_callees` 跟进调用关系。

## HTTP API

Zoekt 搜索：

```bash
curl -s http://localhost:6070/api/search \
  -H 'Content-Type: application/json' \
  -d '{"q":"repo:gin-gonic__gin context.WithTimeout"}'
```

图谱 API：

```bash
curl -s 'http://localhost:6110/graph/api/search?name=New'
curl -s 'http://localhost:6110/graph/api/callers?name=New&repo=gin-gonic__gin'
curl -s 'http://localhost:6110/graph/api/callees?name=New&repo=gin-gonic__gin'
curl -s 'http://localhost:6110/graph/api/stats'
```

运维端点：

```bash
curl -s http://localhost:6080/metrics
curl -s http://localhost:6090/status
```

## 配置

Docker Compose 已提供默认值。可以在 `deploy/docker-compose.yml` 中覆盖，或直接运行二进制时通过环境变量设置；`deploy/.env.example` 列出了原生运行所需的值。

| 变量 | 使用方 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `ZOEKT_URL` | mcp、ui | `http://localhost:6070`（Compose 为 `http://zoekt:6070`） | Zoekt webserver 地址 |
| `GRAPH_URL` | mcp、ui | `http://localhost:6110`（Compose 为 `http://graph:6110`） | 代码图谱地址 |
| `MCP_URL` | ui | `http://localhost:6080`（Compose 为 `http://mcp:6080`） | MCP 服务地址 |
| `PROJECTS_INDEX` | mcp | `data/projects.json` | 项目摘要索引，按 mtime 热加载 |
| `UI_ADDR` | ui | `:6090` | UI 监听地址 |
| `GP_ROOT` | ui、scripts/build_project_index.py | 仓库根目录 | 包含 `repos/` 与 `data/` 的数据根；Compose 设为 `/gp` |
| `INDEX_MODE` | ui | `auto` | `auto`、`direct` 或 `docker`，控制页面建索引的方式 |
| `MANAGE_TOKEN` | ui | 自动生成 `data/manage_token` | 管理密码 |
| `GRAPH_BIN` | ui | 自动探测 | 管理页「重建图谱」使用的 `zoekt-graph` 路径 |
| `ZOEKT_MCP_HTTP_ADDR` | mcp | 未设置（stdio） | 设为 `:6080` 启用 Streamable HTTP |
| `GITHUB_TOKEN` | scripts/collect.py | 未设置 | 可选的 GitHub Token |

## 更新数据

新增仓库：

```bash
python3 scripts/collect.py --data-dir "$PWD" --top 30 --max-size-mb 200
bash scripts/incremental_index.sh
```

单个仓库更新：

```bash
bash scripts/update_repo.sh owner__repo
docker compose -f deploy/docker-compose.yml run --rm graph build -repos /repos -db /data/graph.db -repo owner__repo
python3 scripts/build_project_index.py
docker compose -f deploy/docker-compose.yml restart graph
```

如果本机已有 `zoekt-graph` 二进制，也可以用 `bash scripts/build_graph.sh` 全量重建，或 `bash scripts/build_graph_one.sh owner__repo` 单仓重建。上面的 Docker 命令不需要宿主机二进制。

## 离线 / 内网使用

`services/zoekt-downloader/` 是一个 Windows 下载工具，内嵌 `:6120` 的 Web 页面。可在有外网的 Windows 机器上扫描 GitHub 的语言与方向、勾选仓库、浅克隆，并生成与 `scripts/collect.py` 兼容的 `manifest.json`。把生成的 `repos/` 与 `manifest.json` 拷入部署目录，再执行增量索引与图谱构建即可。

少量新增项目也可以走 Web UI 上传：压缩包包含 `.git`，在管理页建搜索索引，再在管理页或命令行重建图谱。

## 项目结构

```text
.
├── README.md                   # 英文 README
├── README.zh-CN.md             # 中文 README
├── CHANGELOG.md                # 版本记录
├── Makefile                    # 构建、镜像、Compose 与数据入口
├── services/
│   ├── zoekt-graph/            # tree-sitter 图谱构建器 + HTTP API
│   ├── zoekt-mcp/              # MCP 服务
│   ├── zoekt-ui/               # Web UI、管理页、反向代理
│   └── zoekt-downloader/       # 可选的 Windows 离线下载工具
├── scripts/
│   ├── collect.py              # GitHub 采集器（语言 × 方向）
│   ├── build_project_index.py  # 生成 data/projects.json，供 find_projects 使用
│   ├── incremental_index.sh    # 为没有分片的仓库建 Zoekt 索引
│   ├── index_all.sh            # 全量重建 Zoekt 索引
│   ├── update_repo.sh          # 拉取并重建指定仓库索引
│   ├── build_graph.sh          # 全量图谱构建（原生二进制）
│   ├── build_graph_one.sh      # 单仓库图谱构建（原生二进制）
│   └── start_*.sh、verify_*.sh # 手工启动与冒烟脚本
├── deploy/
│   ├── docker-compose.yml      # 四服务编排
│   ├── Dockerfile.indexer      # Zoekt indexer + webserver 镜像
│   ├── zoekt.Dockerfile        # 备选 Zoekt 镜像
│   └── .env.example            # 原生运行环境变量示例
├── docs/
│   ├── README.md               # 文档索引
│   ├── PRD_v1.5.md             # 历史设计笔记（不是路线图）
│   ├── SPEC_v1.5.md            # 历史技术设计
│   ├── PLAN_v1.5.md            # 历史实施计划
│   ├── README.original.md      # 改名前的 README 存档
│   └── assets/                 # 架构图与 UI 截图
├── repos/                      # 运行时生成：浅克隆仓库
└── data/                       # 运行时生成：索引、图谱、管理密码
```

[文档索引](docs/README.md)汇总了设计历史与改名前的 README 存档。`PRD`、`SPEC`、`PLAN` 是早期内部迭代文档，包含尚未实现的设想；以代码为准。

## 名称与标识

RepoReef 是项目的公开名称。运行时标识有意沿用旧名，以免破坏现有部署、脚本和客户端配置：

- Docker 镜像：`good_project-indexer:latest`、`zoekt-graph:latest`、`zoekt-mcp:latest`、`zoekt-ui:latest`
- Compose 服务：`zoekt`、`graph`、`mcp`、`ui`；容器：`gp-zoekt`、`gp-graph`、`gp-mcp`、`gp-ui`
- 端口：6070、6080、6090、6110，Windows 下载工具为 6120
- 二进制：`zoekt-graph`、`zoekt-mcp`、`zoekt-ui`、`zoekt-downloader`（源码在 `services/` 下）；运行时目录：`repos/`、`data/`
- 环境变量与数据路径：`GP_ROOT`、`ZOEKT_URL`、`GRAPH_URL`、`MCP_URL`、`PROJECTS_INDEX`
- 向客户端上报的 MCP 实现名：`reporeef`；二进制与容器仍为 `zoekt-mcp` / `gp-mcp`

这些标识的改名对现有部署是破坏性变更，应作为独立迁移处理，不随文档更新一起做。

## 规模与性能

索引大小、构建时间和查询延迟完全取决于语料。原内部部署（不在本仓库中）的 679 个仓库产生了约 531 万符号和 3512 万调用边，全量图谱构建约 47 分钟；几个仓库通常只需秒级到分钟级。

Zoekt 按仓库分片。`scripts/incremental_index.sh` 只处理没有分片的仓库，`scripts/index_all.sh` 会删除全部分片后重建。图谱按仓库事务性 upsert，`-repo owner__repo` 只更新一个仓库，不影响其他仓库。

## 限制与常见问题

**仓库里带示例数据吗？** 不带。仓库只有代码、脚本和文档，没有语料或预构建索引。先用较小的 `scripts/collect.py --top` 或自己的仓库试跑。

**为什么 `find_projects` 没有结果？** 它依赖 `data/projects.json`，由 `scripts/build_project_index.py` 从 `manifest.json` 和已克隆仓库生成。代码搜索与图谱不依赖它。

**为什么 `find_callers` 必须传 repo？** 调用关系是按仓库做语法解析并存储的；不同仓库的同名函数不会被当成同一个函数，跨仓库聚合是有意不支持的。

**使用语义或向量检索吗？** 不使用。RepoReef 用 Zoekt 做词法与正则匹配，用 tree-sitter 表达能力与调用关系；`search_code` 再用符号定义和仓库 star 对结果重排，不涉及 embedding 或向量索引。

**图谱支持哪些语言？** Go、Python、JavaScript、TypeScript、TSX、Java、C、C++、Rust、C#、Ruby、PHP。其他语言仍可作为文本搜索。

**为什么上传的项目不能建索引？** 压缩包必须包含 `.git` 目录。Zoekt 的 Git indexer 需要仓库元数据，纯源码快照不够。

**可以暴露到公网吗？** 管理页使用单一共享密码，且当前是 HTTP；上传压缩包会直接解压，没有沙箱。请放在 HTTPS 和带认证的反向代理之后，限制上传权限，不要把管理端点暴露给不可信用户。

**为什么 Docker 构建使用国内镜像？** `deploy/Dockerfile.indexer` 和服务 Dockerfile 设置了 `GOPROXY=https://goproxy.cn,direct`，并把 Debian APT 源替换为清华镜像。网络不在国内或需要其他镜像时，请修改这些行。

**RepoReef 使用什么许可证？** MIT，全文见 [LICENSE](LICENSE)。

**有自动化测试吗？** 本快照没有测试套件或 CI 配置。仓库中有手工冒烟脚本（`scripts/test_*.sh`、`scripts/test_*.ps1`、`scripts/verify_*.sh`）；请运行与改动相关的脚本，并在 PR 中说明验证结果。`make check` 会编译 Python 脚本并检查 Shell 语法。

**为什么 UI 是中文？** 本快照的前端文案为中文。欢迎贡献英文语言包或去硬编码文案的改动。

## 贡献

欢迎提交 Issue 和 PR。请保持改动聚焦，不要提交：

- `repos/` 或 `data/`（语料与索引）
- 构建产物或预编译的 `.exe`
- Token、管理密码或 `.env` 文件

请构建改动涉及的服务并运行相关冒烟检查。新增图谱语言改 `services/zoekt-graph/langs.go`；新增 MCP 工具改 `services/zoekt-mcp/main.go`；UI 改动改 `services/zoekt-ui/main.go` 与 `services/zoekt-ui/static/`。

贡献按 MIT License 接受，详见 [LICENSE](LICENSE)。

## 许可证

RepoReef 以 MIT License 发布，全文见 [LICENSE](LICENSE)。

第三方依赖保留各自许可证，包括 Zoekt（Apache-2.0）、go-tree-sitter（MIT）、mcp-go（MIT）以及 `zoekt-graph` 使用的 SQLite 驱动。

## 致谢

本项目基于 [Zoekt](https://github.com/sourcegraph/zoekt) 做代码搜索，[go-tree-sitter](https://github.com/smacker/go-tree-sitter) 做语法解析，[mcp-go](https://github.com/mark3labs/mcp-go) 做 MCP 服务，并用 SQLite 存储代码图谱。
