# Tempora developer and operator commands. Run `make help` for a list.

PROFILE ?= 2gb
COMPOSE := docker compose --env-file .env --env-file deploy/profiles/$(PROFILE).env
GO      ?= go
NPM     ?= npm
GOLANGCI_VERSION ?= v2.16.0

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

# ---- Setup ---------------------------------------------------------------------
.env:
	cp .env.example .env

.PHONY: secrets
secrets: ## Generate local secret files in ./secrets (never committed)
	@sh deploy/scripts/generate-secrets.sh secrets

.PHONY: setup
setup: .env secrets web-install ## First-time local setup

# ---- Go ------------------------------------------------------------------------
.PHONY: fmt
fmt: ## Format Go code
	gofmt -w cmd internal

.PHONY: fmt-check
fmt-check: ## Fail if Go code is not gofmt-formatted
	@out="$$(gofmt -l cmd internal)"; if [ -n "$$out" ]; then echo "Not formatted:"; echo "$$out"; exit 1; fi

.PHONY: vet
vet: ## Run go vet
	$(GO) vet ./...

.PHONY: lint
lint: ## Run golangci-lint and the frontend linter
	$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run ./...
	cd web && $(NPM) run lint

.PHONY: test
test: ## Run Go (with race detector) and frontend unit tests
	$(GO) test -race -count=1 ./...
	cd web && $(NPM) test

.PHONY: vuln
vuln: ## Scan Go dependencies for known vulnerabilities
	$(GO) run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
	cd web && $(NPM) audit --omit=dev

.PHONY: build
build: ## Build Go binaries into ./bin and the frontend into web/dist
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/ ./cmd/...
	cd web && $(NPM) run build

# ---- Local development (no Docker) ---------------------------------------------------
.PHONY: web-install
web-install: ## Install frontend dependencies
	cd web && $(NPM) ci

.PHONY: dev-api
dev-api: ## Run tempora-api locally (reads ./secrets/internal_token)
	TEMPORA_LOG_FORMAT=text TEMPORA_INTERNAL_TOKEN_FILE=secrets/internal_token \
	TEMPORA_MAILBOX_KEY_FILE=secrets/mailbox_key TEMPORA_ADMIN_KEY_FILE=secrets/admin_key TEMPORA_COOKIE_SECURE=false \
	TEMPORA_DOMAIN_HEALTH_CHECKS=false \
	TEMPORA_DOMAINS=$${TEMPORA_DOMAINS:-tempora.test} $(GO) run ./cmd/tempora-api

.PHONY: domains
domains: ## Run a domain admin command in the api container, e.g. make domains ARGS="list"
	$(COMPOSE) exec api tempora-api domains $(ARGS)

.PHONY: admin
admin: ## Run an admin command in the api container, e.g. make admin ARGS="users add alice --role=admin"
	$(COMPOSE) exec api tempora-api admin $(ARGS)

.PHONY: dev-mailer
dev-mailer: ## Run tempora-mailer locally
	TEMPORA_LOG_FORMAT=text TEMPORA_INTERNAL_TOKEN_FILE=secrets/internal_token $(GO) run ./cmd/tempora-mailer

.PHONY: dev-web
dev-web: ## Run the Vite dev server (proxies /api to :8080)
	cd web && $(NPM) run dev

# ---- Docker --------------------------------------------------------------------
.PHONY: images
images: .env ## Build all container images
	$(COMPOSE) build

.PHONY: up
up: .env secrets ## Start the full stack (PROFILE=1gb|2gb|4gb, default 2gb)
	$(COMPOSE) up -d --build

.PHONY: down
down: ## Stop the stack (data volumes are kept)
	$(COMPOSE) down

.PHONY: ps
ps: ## Show container status and health
	$(COMPOSE) ps

.PHONY: logs
logs: ## Follow logs from all services
	$(COMPOSE) logs -f --tail=100

.PHONY: smoke
smoke: ## Probe a running stack's health endpoints
	@sh deploy/scripts/smoke.sh

.PHONY: e2e
e2e: ## End-to-end browser tests on an isolated stack built from the current images (make images first)
	cd tests/e2e && npm ci && sh stack.sh up && npx playwright test; status=$$?; sh stack.sh down >/dev/null; exit $$status

.PHONY: load
load: ## Load, throughput and queue-recovery tests on an isolated stack (about 20 minutes)
	sh tests/load/run.sh
