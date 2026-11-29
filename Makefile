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

# --- Contracts (protobuf). See docs/contracts.md. ---------------------------
# buf is not installed in CI's Go job, so these targets stay out of make lint.

PROTOC_GEN_ES := tools/node_modules/.bin/protoc-gen-es
GEN_DIRS := gen/go web/src/gen

$(PROTOC_GEN_ES): tools/package.json tools/package-lock.json
	npm ci --prefix tools --no-audit --no-fund
	@touch $@

.PHONY: gen
gen: $(PROTOC_GEN_ES) ## Regenerate Go and TypeScript code from proto/ (needs buf, Go, Node)
	buf generate

.PHONY: gen-check
gen-check: gen ## Regenerate and fail if the committed generated code differs
	@changes="$$(git status --porcelain -- $(GEN_DIRS))"; \
	if [ -n "$$changes" ]; then echo "generated code is stale; run make gen and commit:"; echo "$$changes"; exit 1; fi

.PHONY: proto-lint
proto-lint: ## buf lint and buf format check (needs buf)
	buf lint
	buf format -d --exit-code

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
	hack/check-prod-overlay.sh

# --- End-to-end tests (Playwright, against the dev cluster). See tests/e2e. ---

.PHONY: e2e-install
e2e-install: ## Install the Playwright suite and its browsers (Chromium and WebKit)
	cd tests/e2e && npm ci && npx playwright install chromium webkit

.PHONY: e2e
e2e: ## Run the end-to-end suite against $E2E_BASE_URL (default http://momentum.localhost)
	cd tests/e2e && npx playwright test $(E2E_ARGS)

# --- Web app (web/). See web/README.md. --------------------------------------
# Needs Node 22+. make check stays Go-only; CI runs make web-check in a Node job.

WEB_DEPS := web/node_modules/.package-lock.json

$(WEB_DEPS): web/package.json web/package-lock.json
	npm ci --prefix web --no-audit --no-fund
	@touch $@

.PHONY: web-install
web-install: $(WEB_DEPS) ## Install the web app's pinned dependencies (npm ci)

.PHONY: web-dev
web-dev: $(WEB_DEPS) ## Vite dev server on :5173, proxying /momentum.* RPCs to http://momentum.localhost
	npm run --prefix web dev

.PHONY: web-build
web-build: $(WEB_DEPS) ## Build the web app into services/web/internal/static/dist (embedded by go build)
	npm run --prefix web build

.PHONY: web-test
web-test: $(WEB_DEPS) ## Web component tests (Vitest)
	npm run --prefix web test

.PHONY: web-check
web-check: $(WEB_DEPS) ## Web lint, typecheck and tests (what a CI Node job runs)
	npm run --prefix web check
