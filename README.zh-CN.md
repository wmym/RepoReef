# RepoReef

**GoodProjectBackup** — 一个安放优秀项目的精选代码库：自托管全文搜索、调用图谱、项目发现，以及面向 AI 编码助手的 MCP 服务。

RepoReef（原名 Good Project）把一组精选 Git 仓库变成一个私有代码参考库。它用 [Zoekt](https://github.com/sourcegraph/zoekt) 建全文索引，用 tree-sitter 提取符号与调用关系，并通过 Web UI、HTTP API 和 Model Context Protocol（MCP）服务对外提供检索能力。

它适合希望维护自己的高质量开源代码库、供团队或 AI 编码助手查阅，同时又不把源码交给托管服务的场景。

本仓库**不包含代码语料**。需要先选择要采集的仓库（或上传自己的仓库），再构建索引。

## 功能

| 能力 | 说明 |
| --- | --- |
| 全文与正则搜索 | Zoekt trigram 索引，支持 `sym:`、`repo:`、`lang:`、`file:` 查询；UI 可切换全部 / 仅代码 / 仅文档 |
| 代码图谱 | tree-sitter 解析 12 种语言的定义、调用和导入，写入 SQLite；支持查调用者、被调用者、文件大纲和仓库符号地图 |
| 项目发现 | `find_projects` 按 README、描述、topic 和 star 排序，先帮 agent 选参考项目，再读代码 |
| MCP 服务 | 支持 Streamable HTTP 与 stdio，可接入 Claude Code、Cursor 等 MCP 客户端 |
| Web UI | 搜索、仓库浏览、交互式调用图、服务监控，以及上传 / 建索引 / 删除的管理页 |
| 语料管理 | 按语言与方向采集 GitHub 项目，上传压缩包，给新项目建索引，删除项目及其索引分片 |
| 离线流程 | Windows 下载工具可在有外网的机器上扫描 GitHub，把 `repos/` 与 `manifest.json` 带入内网 |
| 混合排序 | MCP `search_code` 用符号定义命中和仓库热度对 Zoekt 结果做 RRF 重排 |

本快照中的 MCP 服务版本为 `1.6.0`。HTTP 与 MCP 接口仍按 pre-1.0 对待，依赖前请先阅读代码。

## 架构

```text
GitHub / 本地压缩包
        │
        │  scripts/collect.py 或 Web UI 上传
        ▼
   repos/  （浅克隆，owner__repo）
        │
        ├── zoekt-git-index ──► data/zoekt-index ──► zoekt-webserver :6070
        │
        ├── zoekt-graph build ─► data/graph.db ────► zoekt-graph      :6110
        │
        └── scripts/build_project_index.py ─► data/projects.json
                                             │
                                             ▼
                                     zoekt-mcp :6080  （/mcp、/metrics）
                                             │
                                             ▼
                                     zoekt-ui  :6090  （搜索、图谱、监控、管理）
```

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

- **搜索**：支持 `sym:Name`、`repo:name`、`lang:go`、`file:pattern`、精确短语、正则和 `-term` 排除；可切换全部 / 仅代码 / 仅文档。
- **仓库**：浏览已索引仓库，按名称过滤。
- **图谱**：输入仓库与符号，或先查符号定义位置。调用图始终锁定在单个仓库内；不同仓库里的同名函数不是同一个函数。
- **监控**：查看 Zoekt、图谱服务和 MCP 服务的健康状态与基础指标。
- **管理**：上传项目压缩包、为未索引项目建索引、删除项目、重建单个仓库的图谱；这些操作需要管理登录。

当前 UI 文案为中文。HTTP API 与 MCP 工具描述以英文为主。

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
│   └── README.original.md      # 改名前的 README 存档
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

这些标识的改名对现有部署是破坏性变更，应作为独立迁移处理，不随文档更新一起做。

## 规模与性能

索引大小、构建时间和查询延迟完全取决于语料。原内部部署（不在本仓库中）的 679 个仓库产生了约 531 万符号和 3512 万调用边，全量图谱构建约 47 分钟；几个仓库通常只需秒级到分钟级。

Zoekt 按仓库分片。`scripts/incremental_index.sh` 只处理没有分片的仓库，`scripts/index_all.sh` 会删除全部分片后重建。图谱按仓库事务性 upsert，`-repo owner__repo` 只更新一个仓库，不影响其他仓库。

## 限制与常见问题

**仓库里带示例数据吗？** 不带。仓库只有代码、脚本和文档，没有语料或预构建索引。先用较小的 `scripts/collect.py --top` 或自己的仓库试跑。

**为什么 `find_projects` 没有结果？** 它依赖 `data/projects.json`，由 `scripts/build_project_index.py` 从 `manifest.json` 和已克隆仓库生成。代码搜索与图谱不依赖它。

**为什么 `find_callers` 必须传 repo？** 调用关系是按仓库做语法解析并存储的；不同仓库的同名函数不会被当成同一个函数，跨仓库聚合是有意不支持的。

**图谱支持哪些语言？** Go、Python、JavaScript、TypeScript、TSX、Java、C、C++、Rust、C#、Ruby、PHP。其他语言仍可作为文本搜索。

**为什么上传的项目不能建索引？** 压缩包必须包含 `.git` 目录。Zoekt 的 Git indexer 需要仓库元数据，纯源码快照不够。

**可以暴露到公网吗？** 管理页使用单一共享密码，且当前是 HTTP；上传压缩包会直接解压，没有沙箱。请放在 HTTPS 和带认证的反向代理之后，限制上传权限，不要把管理端点暴露给不可信用户。

**为什么 Docker 构建使用国内镜像？** `deploy/Dockerfile.indexer` 和服务 Dockerfile 设置了 `GOPROXY=https://goproxy.cn,direct`，并把 Debian APT 源替换为清华镜像。网络不在国内或需要其他镜像时，请修改这些行。

**为什么没有 `LICENSE` 文件？** 原 README 和 `services/zoekt-mcp/main.go` 声明 Apache-2.0，但本快照没有 `LICENSE` 文件。发布或接受贡献前请补上。

**有自动化测试吗？** 本快照没有测试套件或 CI 配置。仓库中有手工冒烟脚本（`scripts/test_*.sh`、`scripts/test_*.ps1`、`scripts/verify_*.sh`）；请运行与改动相关的脚本，并在 PR 中说明验证结果。`make check` 会编译 Python 脚本并检查 Shell 语法。

**为什么 UI 是中文？** 本快照的前端文案为中文。欢迎贡献英文语言包或去硬编码文案的改动。

## 贡献

欢迎提交 Issue 和 PR。请保持改动聚焦，不要提交：

- `repos/` 或 `data/`（语料与索引）
- 构建产物或预编译的 `.exe`
- Token、管理密码或 `.env` 文件

请构建改动涉及的服务并运行相关冒烟检查。新增图谱语言改 `services/zoekt-graph/langs.go`；新增 MCP 工具改 `services/zoekt-mcp/main.go`；UI 改动改 `services/zoekt-ui/main.go` 与 `services/zoekt-ui/static/`。

项目声明 Apache-2.0，但尚未附带 `LICENSE` 文件。接受外部贡献前请先补上许可证，避免贡献条款不明确。

## 许可证

原 README 和 `services/zoekt-mcp/main.go` 声明 Apache-2.0，但仓库目前没有 `LICENSE` 文件。**许可证状态：待添加。** 发布前请补上 Apache-2.0 许可证正文。

第三方依赖保留各自许可证，包括 Zoekt（Apache-2.0）、go-tree-sitter（MIT）、mcp-go（MIT）以及 `zoekt-graph` 使用的 SQLite 驱动。

## 致谢

本项目基于 [Zoekt](https://github.com/sourcegraph/zoekt) 做代码搜索，[go-tree-sitter](https://github.com/smacker/go-tree-sitter) 做语法解析，[mcp-go](https://github.com/mark3labs/mcp-go) 做 MCP 服务，并用 SQLite 存储代码图谱。
