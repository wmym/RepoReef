# RepoReef

**GoodProjectBackup** — a curated home for good projects: self-hosted code search, call graphs, project discovery, and an MCP server for AI coding agents.

RepoReef — previously known as Good Project — turns a curated set of Git repositories into a private reference library. It indexes source code with [Zoekt](https://github.com/sourcegraph/zoekt), extracts symbols and call relationships with tree-sitter, and exposes the result through a web UI, HTTP APIs, and a Model Context Protocol (MCP) server.

It is built for teams that want their own collection of high-quality open-source code to consult, either by hand or from an AI coding assistant, without sending source code to a hosted service.

This repository does **not** ship a code corpus. You choose the repositories to collect (or upload your own), then build the indexes.

## Features

| Capability | What it does |
| --- | --- |
| Full-text and regex search | Zoekt trigram index with `sym:`, `repo:`, `lang:`, and `file:` queries; switch between all files, code only, or documentation only in the UI |
| Code graph | tree-sitter extracts definitions, calls, and imports for 12 languages into SQLite; query callers, callees, file outlines, and repository symbol maps |
| Project discovery | `find_projects` ranks repositories by metadata, README content, topics, and stars so an agent can pick a reference project before reading code |
| MCP server | Streamable HTTP or stdio transport for Claude Code, Cursor, and other MCP clients |
| Web UI | Search, repository browser, interactive call graph, service monitor, and a management page for uploads, indexing, and deletion |
| Corpus management | Collect GitHub repositories by language and topic, upload archives, index new projects, and remove projects with their index shards |
| Offline workflow | A Windows downloader can scan GitHub on an internet-connected machine and carry `repos/` + `manifest.json` into an air-gapped deployment |
| Hybrid ranking | MCP `search_code` re-ranks Zoekt results with symbol-definition hits and repository popularity (reciprocal rank fusion) |

The MCP server in this snapshot reports version `1.6.0`. Treat the HTTP and MCP interfaces as pre-1.0 and check the code before depending on them.

## Architecture

```text
GitHub / local archives
        │
        │  scripts/collect.py or Web UI upload
        ▼
   repos/  (shallow clones, owner__repo)
        │
        ├── zoekt-git-index ──► data/zoekt-index ──► zoekt-webserver :6070
        │
        ├── zoekt-graph build ─► data/graph.db ────► zoekt-graph      :6110
        │
        └── scripts/build_project_index.py ─► data/projects.json
                                             │
                                             ▼
                                     zoekt-mcp :6080  (/mcp, /metrics)
                                             │
                                             ▼
                                     zoekt-ui  :6090  (search, graph, monitor, manage)
```

The four services are independent Go binaries:

- `zoekt-webserver` serves the Zoekt search API.
- `zoekt-graph` builds and serves the SQLite call graph.
- `zoekt-mcp` exposes the library to MCP clients.
- `zoekt-ui` embeds the web frontend and reverse-proxies the other services.

## Quick start (Docker)

### Prerequisites

- Docker Engine with Compose v2
- Git
- Python 3.10+ (for the collector and project index)
- Disk space for the repositories you choose; start small
- Optional: a GitHub token to raise API rate limits

### 1. Build the images

Build the indexer first. The UI image is based on the indexer image and also copies the graph binary, so order matters.

```bash
docker build -t good_project-indexer -f deploy/Dockerfile.indexer .
docker build -t zoekt-graph:latest services/zoekt-graph
docker build -t zoekt-mcp:latest services/zoekt-mcp
docker build -t zoekt-ui:latest services/zoekt-ui
```

From the repository root, `make images` runs the same four builds in the required order.

The image tag `good_project-indexer`, the Compose service and container names, the ports, and the runtime data directories keep their original identifiers so existing deployments continue to work; see [Name and identifiers](#name-and-identifiers).

### 2. Collect a small corpus

The collector scans 15 languages and 22 topics, deduplicates the results, and shallow-clones the repositories. The default scan is large; the command below is a small starter corpus.

```bash
mkdir -p data/zoekt-index
export GITHUB_TOKEN=...   # optional, but strongly recommended
python3 scripts/collect.py --data-dir "$PWD" --top 3 --max-size-mb 50
```

Without a token, GitHub Search is limited to about 10 requests per minute. For networks where GitHub clones are unreliable, pass `--mirror https://your-mirror.example/` as a fallback prefix.

The collector writes `manifest.json` and `repos/` into the directory given by `--data-dir`. Each repository directory is named `owner__repo` and keeps its `.git` directory, which the Zoekt indexer needs.

### 3. Build the indexes

```bash
bash scripts/incremental_index.sh
docker compose -f deploy/docker-compose.yml run --rm graph build -repos /repos -db /data/graph.db
python3 scripts/build_project_index.py
```

- `scripts/incremental_index.sh` indexes repositories that do not have a Zoekt shard yet.
- The Compose `run` command builds `data/graph.db`; it uses the `graph` service's image and volume mounts.
- `scripts/build_project_index.py` writes `data/projects.json`, the data source for `find_projects`.

### 4. Start the services

```bash
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps
```

Open the UI and APIs:

| Service | URL |
| --- | --- |
| Web UI | <http://localhost:6090> |
| MCP endpoint | <http://localhost:6080/mcp> |
| Zoekt search API | <http://localhost:6070/api/search> |
| Code graph API | <http://localhost:6110/graph/api/stats> |
| Zoekt health | <http://localhost:6070/healthz> |
| Graph health | <http://localhost:6110/healthz> |

The first startup may take a while: image builds compile Zoekt and tree-sitter, and indexing time grows with the corpus.

### 5. Find the management password

Uploads, deletes, index builds, and graph rebuilds require a management login. If `MANAGE_TOKEN` is not set, the UI generates a token in the data directory:

```bash
cat data/manage_token
```

Log in on the UI's management page with that password. The login cookie lasts 30 days.

## Bring your own repositories

You do not have to use the GitHub collector. Put Git repositories under `repos/` using the `owner__repo` naming convention, then build the indexes:

```bash
mkdir -p repos data/zoekt-index
git clone --depth 1 https://github.com/gin-gonic/gin repos/gin-gonic__gin
bash scripts/incremental_index.sh
docker compose -f deploy/docker-compose.yml run --rm graph build -repos /repos -db /data/graph.db
```

Zoekt indexing requires the repository's `.git` directory. If you add repositories manually, `find_projects` will be empty until you also provide `manifest.json` entries and run `scripts/build_project_index.py`; code search and the graph still work.

## Use the web UI

- **Search**: query syntax includes `sym:Name`, `repo:name`, `lang:go`, `file:pattern`, quoted phrases, regular expressions, and `-term` exclusion. The scope selector limits results to code or documentation.
- **Repositories**: browse indexed repositories and filter by name.
- **Graph**: enter a repository and a symbol, or first look up where the symbol is defined. The graph is always scoped to one repository; the same function name in another repository is a different function.
- **Monitor**: shows the health and basic metrics of Zoekt, the graph service, and the MCP server.
- **Manage**: upload project archives, build indexes for unindexed projects, delete projects, and rebuild the graph for one repository. These actions require the management login.

The bundled UI strings are currently Chinese-only. The HTTP APIs and MCP tool descriptions are mostly English.

### Uploading projects

The management page accepts `.zip`, `.tar.gz`, and `.tgz` archives, one project per archive, up to 10 archives and 4 GB total per batch. Existing project directories are skipped rather than overwritten.

Include the `.git` directory in the archive if you want to build a Zoekt index for the project; without it the UI marks the project as not indexable. Archives are extracted into `repos/`; do not upload untrusted archives to a publicly reachable instance.

## Connect an MCP client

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

Repository names in tool calls use the `owner__repo` form, for example `gin-gonic__gin`.

### MCP tools

| Tool | Purpose | Key arguments |
| --- | --- | --- |
| `find_projects` | Find reference projects by task description | `query`, `language`, `topic`, `limit` |
| `search_docs` | Search READMEs, architecture docs, and `docs/` content | `query`, `repo`, `path`, `max_results` |
| `search_code` | Full-text, regex, and Zoekt-syntax code search | `query`, `max_results` |
| `read_topic` | Build an ordered reading list for a topic across repositories | `topic`, `repo`, `max_docs` |
| `list_repos` | List indexed repositories | `query` |
| `get_file` | Read a file, optionally a 1-based inclusive line range | `repo`, `path`, `start`, `end` |
| `file_outline` | Get a compact symbol outline for a file | `repo`, `path` |
| `find_callers` | Find who calls a symbol inside one repository | `name`, `repo` (required) |
| `find_callees` | Find what a symbol calls inside one repository | `name`, `repo` (required) |

A practical agent workflow is:

1. `find_projects` to choose a reference repository.
2. `search_docs` to understand its design, or `search_code` to find implementations.
3. `file_outline` before `get_file` for long files.
4. `find_callers` / `find_callees` inside the chosen repository to follow the call graph.

## HTTP APIs

Zoekt search:

```bash
curl -s http://localhost:6070/api/search \
  -H 'Content-Type: application/json' \
  -d '{"q":"repo:gin-gonic__gin context.WithTimeout"}'
```

Graph API:

```bash
curl -s 'http://localhost:6110/graph/api/search?name=New'
curl -s 'http://localhost:6110/graph/api/callers?name=New&repo=gin-gonic__gin'
curl -s 'http://localhost:6110/graph/api/callees?name=New&repo=gin-gonic__gin'
curl -s 'http://localhost:6110/graph/api/stats'
```

Operational endpoints:

```bash
curl -s http://localhost:6080/metrics
curl -s http://localhost:6090/status
```

## Configuration

Docker Compose sets sensible defaults. Override them in `deploy/docker-compose.yml` or with environment variables when running the binaries directly; `deploy/.env.example` lists the native-run values.

| Variable | Used by | Default | Purpose |
| --- | --- | --- | --- |
| `ZOEKT_URL` | mcp, ui | `http://localhost:6070` (`http://zoekt:6070` in Compose) | Zoekt webserver address |
| `GRAPH_URL` | mcp, ui | `http://localhost:6110` (`http://graph:6110` in Compose) | Code graph address |
| `MCP_URL` | ui | `http://localhost:6080` (`http://mcp:6080` in Compose) | MCP service address |
| `PROJECTS_INDEX` | mcp | `data/projects.json` | Project summary index; hot-reloaded when its mtime changes |
| `UI_ADDR` | ui | `:6090` | UI listen address |
| `GP_ROOT` | ui, scripts/build_project_index.py | Repository root | Data root containing `repos/` and `data/`; Compose sets `/gp` |
| `INDEX_MODE` | ui | `auto` | `auto`, `direct`, or `docker`; controls how page-triggered indexing runs |
| `MANAGE_TOKEN` | ui | Generated `data/manage_token` | Management password |
| `GRAPH_BIN` | ui | Auto-detected | Path to `zoekt-graph` for the UI's graph rebuild button |
| `ZOEKT_MCP_HTTP_ADDR` | mcp | unset (stdio) | Set to `:6080` for Streamable HTTP |
| `GITHUB_TOKEN` | scripts/collect.py | unset | Optional GitHub token for the collector |

## Updating data

New repositories:

```bash
python3 scripts/collect.py --data-dir "$PWD" --top 30 --max-size-mb 200
bash scripts/incremental_index.sh
```

One repository after a pull:

```bash
bash scripts/update_repo.sh owner__repo
docker compose -f deploy/docker-compose.yml run --rm graph build -repos /repos -db /data/graph.db -repo owner__repo
python3 scripts/build_project_index.py
docker compose -f deploy/docker-compose.yml restart graph
```

If you have a native `zoekt-graph` binary and prefer the shell wrappers, `bash scripts/build_graph.sh` rebuilds the whole graph and `bash scripts/build_graph_one.sh owner__repo` rebuilds one repository. The Docker commands above avoid needing a host binary.

## Offline and air-gapped use

The `services/zoekt-downloader/` directory contains a Windows downloader with an embedded web page on port `6120`. On an internet-connected Windows machine it can scan GitHub topics and languages, let you select repositories, shallow-clone them, and write a `manifest.json` compatible with `scripts/collect.py`. Copy the resulting `repos/` and `manifest.json` into the deployment, then run the normal incremental index and graph commands.

The Web UI upload path is an alternative for small additions. Upload an archive with `.git` included, build its search index from the management page, and rebuild its graph from the management page or with the Docker command above.

## Project structure

```text
.
├── README.md                   # English README
├── README.zh-CN.md             # Chinese README
├── CHANGELOG.md                # Release history
├── Makefile                    # Build, image, Compose, and data helpers
├── services/
│   ├── zoekt-graph/            # tree-sitter graph builder + HTTP API
│   ├── zoekt-mcp/              # MCP server
│   ├── zoekt-ui/               # Web UI, management, reverse proxy
│   └── zoekt-downloader/       # Optional Windows offline downloader
├── scripts/
│   ├── collect.py              # GitHub collector (language × topic)
│   ├── build_project_index.py  # Builds data/projects.json for find_projects
│   ├── incremental_index.sh    # Zoekt index for repositories without shards
│   ├── index_all.sh            # Full Zoekt index rebuild
│   ├── update_repo.sh          # Pull and re-index selected repositories
│   ├── build_graph.sh          # Full graph build (native binary)
│   ├── build_graph_one.sh      # One-repository graph build (native binary)
│   └── start_*.sh, verify_*.sh # Manual start and smoke helpers
├── deploy/
│   ├── docker-compose.yml      # Four-service deployment
│   ├── Dockerfile.indexer      # Zoekt indexer + webserver image
│   ├── zoekt.Dockerfile        # Alternative Zoekt image
│   └── .env.example            # Reference environment for native runs
├── docs/
│   ├── README.md               # Documentation index
│   ├── PRD_v1.5.md             # Historical design notes (not a roadmap)
│   ├── SPEC_v1.5.md            # Historical technical design
│   ├── PLAN_v1.5.md            # Historical implementation plan
│   └── README.original.md      # Preserved pre-rename README
├── repos/                      # Created at runtime: shallow clones
└── data/                       # Created at runtime: indexes, graph, token
```

The [docs index](docs/README.md) covers the design history and the preserved original README. The `PRD`, `SPEC`, and `PLAN` files describe earlier internal iterations. They include ideas that are not implemented; treat the code as the source of truth.

## Name and identifiers

RepoReef is the public name of the project. Runtime identifiers intentionally keep their original names so existing deployments, scripts, and client configuration continue to work:

- Docker images: `good_project-indexer:latest`, `zoekt-graph:latest`, `zoekt-mcp:latest`, `zoekt-ui:latest`
- Compose services: `zoekt`, `graph`, `mcp`, `ui`; containers: `gp-zoekt`, `gp-graph`, `gp-mcp`, `gp-ui`
- Ports: 6070, 6080, 6090, 6110, and 6120 for the Windows downloader
- Binaries: `zoekt-graph`, `zoekt-mcp`, `zoekt-ui`, `zoekt-downloader` (sources under `services/`); runtime directories: `repos/`, `data/`
- Environment variables and data paths: `GP_ROOT`, `ZOEKT_URL`, `GRAPH_URL`, `MCP_URL`, `PROJECTS_INDEX`

Renaming these identifiers is a breaking change for existing deployments, so it should be done as a separate migration rather than as part of the documentation update.

## Scale and performance

Index size, build time, and query latency depend entirely on the corpus you choose. In the original internal deployment (not included in this repository), 679 repositories produced about 5.3 million symbols and 35 million call edges, and a full graph build took about 47 minutes. A few repositories build in seconds to minutes.

Zoekt indexes are sharded per repository. `scripts/incremental_index.sh` only processes repositories without a shard; `scripts/index_all.sh` deletes all shards and rebuilds from scratch. Graph builds are transactional per repository, so `-repo owner__repo` updates one repository without touching the rest.

## Limitations and FAQ

**Does this include example data?** No. The repository contains code, scripts, and docs, not a corpus or prebuilt indexes. Start with a small `scripts/collect.py --top` run or your own repositories.

**Why is `find_projects` empty?** It needs `data/projects.json`, which `scripts/build_project_index.py` builds from `manifest.json` and cloned repositories. Code search and graph queries do not depend on it.

**Why does `find_callers` require a repository?** Calls are resolved syntactically and stored per repository. The same name in two repositories is not treated as the same function, and cross-repository aggregation is intentionally unsupported.

**Which languages are in the graph?** Go, Python, JavaScript, TypeScript, TSX, Java, C, C++, Rust, C#, Ruby, and PHP. Other languages can still be searched as text.

**Why can't I index an uploaded archive?** The archive must contain the project's `.git` directory. Zoekt's Git indexer reads repository metadata; a plain source snapshot is not enough.

**Can I expose this to the internet?** The management page uses one shared password over HTTP, and uploaded archives are extracted without a sandbox. Put the UI behind HTTPS and an authenticating reverse proxy, restrict upload access, and do not expose the management endpoints to untrusted users.

**Why do the Docker builds use China mirrors?** `deploy/Dockerfile.indexer` and the service Dockerfiles set `GOPROXY=https://goproxy.cn,direct` and replace Debian's APT mirror with a Tsinghua mirror. Change those lines if your network is outside China or you need a different mirror.

**Why is there no `LICENSE` file?** The original README and `services/zoekt-mcp/main.go` declare Apache-2.0, but this snapshot does not contain a `LICENSE` file. Add one before publishing or accepting contributions.

**Are there automated tests?** This snapshot has no test suite or CI configuration. The repository includes manual smoke scripts (`scripts/test_*.sh`, `scripts/test_*.ps1`, `scripts/verify_*.sh`); run the ones relevant to your change and describe the verification in your pull request. `make check` compiles the Python scripts and syntax-checks the shell scripts.

**Why is the UI in Chinese?** The bundled UI strings are Chinese in this snapshot. Contributions that add an English locale or replace hard-coded strings are welcome.

## Contributing

Issues and pull requests are welcome. Keep changes scoped, and do not commit:

- `repos/` or `data/` (source corpus and indexes)
- built binaries or the prebuilt `.exe`
- tokens, management passwords, or `.env` files

Build the service you changed and run the relevant smoke checks. For new graph languages, extend `services/zoekt-graph/langs.go`; for MCP tools, extend `services/zoekt-mcp/main.go`; for UI changes, edit `services/zoekt-ui/main.go` and `services/zoekt-ui/static/`.

The project declares Apache-2.0 but does not yet ship a `LICENSE` file. Add the license file before accepting external contributions so the contribution terms are unambiguous.

## License

Apache-2.0 is declared in the original README and in `services/zoekt-mcp/main.go`, but the repository does not include a `LICENSE` file yet. **License status: pending.** Add the Apache-2.0 license text before publishing.

Third-party dependencies keep their own licenses, including Zoekt (Apache-2.0), go-tree-sitter (MIT), mcp-go (MIT), and the SQLite driver used by `zoekt-graph`.

## Acknowledgements

This project builds on [Zoekt](https://github.com/sourcegraph/zoekt) for code search, [go-tree-sitter](https://github.com/smacker/go-tree-sitter) for parsing, [mcp-go](https://github.com/mark3labs/mcp-go) for the MCP server, and SQLite for the graph store.
