.DEFAULT_GOAL := check

GO_PACKAGES := ./...

.PHONY: check
check: lint test ## Lint and run unit tests (what CI runs on every pull request)

.PHONY: fmt
fmt: ## Format Go code
	gofmt -w $(shell git ls-files -co --exclude-standard '*.go')

.PHONY: lint
lint: ## gofmt check, go vet and staticcheck
	@unformatted="$$(gofmt -l $$(git ls-files -co --exclude-standard '*.go'))"; \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet $(GO_PACKAGES)
	go tool staticcheck $(GO_PACKAGES)

.PHONY: test
test: ## Unit and handler tests
	go test -race -count=1 $(GO_PACKAGES)

.PHONY: itest
itest: ## Integration tests against real Postgres and NATS (needs Docker)
	@if grep -rlE '^//go:build .*integration' --include='*.go' . >/dev/null 2>&1; then \
		go test -race -count=1 -tags=integration $(GO_PACKAGES); \
	else \
		echo "itest: no integration tests yet (no file has the 'integration' build tag); nothing to run"; \
	fi

.PHONY: cover
cover: ## Unit tests with a coverage report
	go test -count=1 -coverprofile=coverage.out $(GO_PACKAGES)
	go tool cover -func=coverage.out | tail -1

.PHONY: help
help: ## List targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-10s %s\n", $$1, $$2}'

# --- Dev cluster (OrbStack). See deploy/README.md. ---------------------------

DEV_CONTEXT := orbstack

.PHONY: dev-platform
dev-platform: ## Install/upgrade the dev platform (Traefik, CNPG, NATS, SeaweedFS) on OrbStack
	hack/dev-platform.sh

.PHONY: dev-up
dev-up: ## Start the Tilt dev loop (platform + app) on OrbStack
	tilt up --context $(DEV_CONTEXT)

.PHONY: dev-ci
dev-ci: ## Bring everything up once and exit 0 when Ready (tilt ci)
	tilt ci --context $(DEV_CONTEXT)

.PHONY: dev-down
dev-down: ## Remove the app from the dev cluster (the platform keeps running)
	tilt down --context $(DEV_CONTEXT)

.PHONY: dev-platform-down
dev-platform-down: ## DESTRUCTIVE: removes the momentum namespace and ALL Postgres/NATS/S3 data (y/N prompt, or FORCE=1)
	FORCE=$(FORCE) hack/dev-platform.sh --down

.PHONY: dev-render
dev-render: ## Render every Kustomize overlay (what CI checks)
	hack/render-manifests.sh
