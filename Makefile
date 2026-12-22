GO ?= go
BUF ?= buf

WORKSPACE := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../go.work)
export GOWORK ?= $(if $(wildcard $(WORKSPACE)),$(WORKSPACE),off)

.DEFAULT_GOAL := help
.PHONY: help generate fmt fmt-check tidy vet fix caskvet lint test check integration dev run build web web-check image

help: ## List the available targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

generate: ## Generate Go, gRPC and trans bindings from api/proto/mast
	sh scripts/generate.sh "$(GO)" "$(BUF)"

fmt: ## Format Go source files
	gofmt -w .

fmt-check: ## Verify Go source formatting
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

tidy: ## Verify module metadata against the published dependencies
	@for dir in . api event sdk; do echo "== $$dir"; (cd "$$dir" && GOWORK=off $(GO) mod tidy -diff) || exit 1; done

vet: ## Run Go static analysis across all modules, the integration tests included
	$(GO) vet -tags=integration ./...
	cd api && $(GO) vet ./...
	cd event && $(GO) vet ./...
	cd sdk && $(GO) vet ./...

fix: ## Fail if go fix would change a file in any module
	@status=0; for dir in . api event sdk; do \
		out=$$(cd "$$dir" && $(GO) fix -diff ./... && $(GO) fix -tags=integration -diff ./...); \
		if [ -n "$$out" ]; then printf '%s\n' "$$out"; status=1; fi; \
	done; exit $$status

caskvet: ## Check transaction context propagation
	$(GO) tool caskvet ./...

lint: ## Run golangci-lint
	golangci-lint run --build-tags integration ./...

test: ## Run unit tests with the race detector across all modules
	$(GO) test -race -shuffle=on -count=1 ./...
	cd event && $(GO) test -race -shuffle=on -count=1 ./...
	cd sdk && $(GO) test -race -shuffle=on -count=1 -cover ./...

check: fmt-check tidy vet fix caskvet test integration ## Run repository checks

integration: ## Run unit and integration tests against a disposable PostgreSQL, NATS and SeaweedFS
	./deploy/integration.sh "$(GO)"

dev: ## Run mast and dependencies with Docker Compose
	./deploy/dev.sh
	docker compose --file deploy/compose.yaml up --build --wait

run: ## Run mast locally with CONFIG (deploy/mast.local.toml by default)
	$(GO) run ./cmd/mast -config $(or $(CONFIG),deploy/mast.local.toml)

build: ## Build bin/mast
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/mast ./cmd/mast

web: ## Build the static web console
	cd web && pnpm install --frozen-lockfile && pnpm build

web-check: ## Lint, type check, test and build the web console
	cd web && pnpm install --frozen-lockfile && pnpm lint && pnpm types:check && pnpm test && pnpm build

image: ## Build the mast Docker image from the workspace root
	docker build --build-arg GOPROXY="$$($(GO) env GOPROXY)" -f Dockerfile -t mast:dev ..
