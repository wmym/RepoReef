# Changelog

All notable changes to this project are documented here. This project does not yet follow a strict semantic-versioning policy for the service binaries; release tags describe the repository snapshot.

## Unreleased

### Added

- MIT license (`LICENSE`, Copyright (c) 2026 wmym).

## v0.1.2 - 2026-12-08

### Changed

- Unified user-facing branding to RepoReef: the web UI title and sidebar, the downloader page title, the MCP server name and instructions, the collector user agent, and the Compose header comment.
- README badges now state Go 1.26+, matching the graph service build toolchain. Refreshed the UI screenshot against sample repositories.
- Technical identifiers remain unchanged for deployment compatibility: the `good_project-indexer` image tag, `zoekt-*` binaries, `gp-*` containers, `GP_ROOT`, and the runtime data directories.

### Verification

- `go build ./...` in all four service modules.
- Native smoke test of the four services against a small sample corpus.
- UI screenshot regenerated from the running services with Playwright and Chromium.
- Markdown lint and local link checks on the primary documentation.

## v0.1.1 - 2026-12-07

### Changed

- Reorganized the repository into `services/`, `scripts/`, `deploy/`, and `docs/`. The root now contains only the README files, changelog, `.gitignore`, and the Makefile.
- Updated Go module paths to `github.com/wmym/RepoReef/services/<service>`.
- Updated shell and Python entry points to resolve the repository root as the parent of `scripts/`.
- Updated Docker build commands and Compose volume paths for the `deploy/` location. Compose is now run with `docker compose -f deploy/docker-compose.yml`.
- Updated the UI graph-binary lookup to `services/zoekt-graph/`.
- Rewrote all path references in the README files, design documents, and preserved original README.

### Added

- `Makefile` with build, check, image, Compose, index, graph, and project-index targets.
- `deploy/.env.example` documenting the native-run environment variables.
- `docs/README.md` as the documentation index.

### Verification

- `go build ./...` in all four Go modules.
- `python3 -m py_compile scripts/collect.py scripts/build_project_index.py`.
- `bash -n` on all shell scripts.
- Markdown link and lint checks.
- Docker images were not built locally because Docker is unavailable in the build environment.

## v0.1.0 - 2026-12-07

### Added

- Initial public release of RepoReef (formerly Good Project).
- Zoekt-based code search, tree-sitter call graph, MCP server, web UI, and Windows downloader.
- Linux/amd64 and Windows/amd64 binary archives plus `SHA256SUMS` attached to the release.

### Notes

- The source tree declares Apache-2.0 in the original README and `zoekt-mcp/main.go`, but no `LICENSE` file is included yet. License status remains pending.
