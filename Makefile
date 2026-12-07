GO ?= go
SERVICES := services/zoekt-ui services/zoekt-mcp services/zoekt-graph services/zoekt-downloader
COMPOSE := docker compose -f deploy/docker-compose.yml

.PHONY: help build check images up down logs index graph projects clean

help:
	@printf '%s\n' \
		'build     Build all Go services' \
		'check     Compile Python scripts and syntax-check shell scripts' \
		'images    Build Docker images (ordered: indexer, graph, mcp, ui)' \
		'up        Start the four-service Compose stack' \
		'down      Stop the Compose stack' \
		'logs      Follow Compose logs' \
		'index     Index repositories that have no Zoekt shard yet' \
		'graph     Rebuild data/graph.db through the graph container' \
		'projects  Rebuild data/projects.json' \
		'clean     Remove runtime data, repositories, and logs'

build:
	@set -e; for d in $(SERVICES); do echo "==> $$d"; (cd $$d && $(GO) build ./...); done

check:
	python3 -m py_compile scripts/collect.py scripts/build_project_index.py
	@set -e; for f in scripts/*.sh; do bash -n "$$f"; done

images:
	docker build -t good_project-indexer -f deploy/Dockerfile.indexer .
	docker build -t zoekt-graph:latest services/zoekt-graph
	docker build -t zoekt-mcp:latest services/zoekt-mcp
	docker build -t zoekt-ui:latest services/zoekt-ui

up:
	$(COMPOSE) up -d

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

index:
	bash scripts/incremental_index.sh

graph:
	$(COMPOSE) run --rm graph build -repos /repos -db /data/graph.db

projects:
	python3 scripts/build_project_index.py

clean:
	rm -rf data repos logs
