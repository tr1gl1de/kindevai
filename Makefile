# Single entry point for humans, Claude and CI. Targets are no-ops until the matching part is scaffolded.
# Per-worktree ports/names come from .worktree.env (written by scripts/task-worktree.sh).
-include .worktree.env
export

GO_PKGS ?= ./...
# KIN-355: CI runs the Go tests in parts on several machines; GO_SHARD=1/2 is the first of two (scripts/go-shard.sh).
ifneq ($(GO_SHARD),)
GO_PKGS := $(shell go list ./... | scripts/go-shard.sh $(GO_SHARD))
ifeq ($(GO_PKGS),)
$(error GO_SHARD=$(GO_SHARD) selects no packages)
endif
endif
# Per-package limit. Tests copy a once-migrated template DB (internal/platform/db/dbtest, KIN-175), so the slowest
# package (cmd/ai-platform) takes ~55 s under -race on CI runners (KIN-193); a package that needs more than this is a regression.
GO_TEST_TIMEOUT ?= 5m
# KIN-193: -race also turns on checkptr everywhere; in modernc.org/sqlite/lib (C transpiled to Go, one unsafe pointer
# conversion per line) it doubled the time of every SQL statement parsed, so the demo seed took ~1 min on CI. The race
# detector stays on everywhere, and checkptr in every other package (our own code included).
GO_RACE := -race -gcflags=modernc.org/sqlite/lib=-d=checkptr=0
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
HAS_GO  := $(wildcard go.mod)
HAS_WEB := $(wildcard web/package.json)

.PHONY: help build docs docs-serve test test-go test-web test-hooks test-scripts test-budget test-pkg test-integration lint vuln lint-sh cover dev demo demo-clean gallery concept concept-check clean web-deps visual-build test-visual test-visual-quick test-visual-update test-visual-pull test-demo-flow demo-capture visual-browser docker release-snapshot

# KIN-154: the demo's own data directory (never KINDEV_DATA_DIR); the binary refuses to remove one it did not seed.
DEMO_DIR := data/demo

# Installs web dependencies once per worktree (fresh worktrees have no node_modules).
web-deps:
ifneq ($(HAS_WEB),)
	@[ -d web/node_modules ] || npm --prefix web ci
endif

help: ## list targets
	@grep -hE '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

build: web-deps ## build web assets then Go binaries
ifneq ($(HAS_WEB),)
	npm --prefix web run build
endif
ifneq ($(HAS_GO),)
	go build -ldflags "-X main.version=$(VERSION)" -o bin/ ./cmd/...
endif

test: test-hooks test-scripts test-go test-web ## unit tests: Go (race, shuffled, uncached) + web + hooks + scripts

test-go: ## Go unit tests only
ifneq ($(HAS_GO),)
	go test $(GO_RACE) -shuffle=on -count=1 -timeout=$(GO_TEST_TIMEOUT) $(GO_PKGS)
endif

test-web: web-deps ## web unit tests only
ifneq ($(HAS_WEB),)
	npm --prefix web test -- --run
endif

test-hooks: ## Claude Code git guard hook (needs jq)
	.claude/hooks/guard-git.test.sh

test-scripts: ## repo helper scripts (task-worktree.sh --prune, next-version.sh, release-notes.sh, install.sh, visual.sh, CI split), all against fakes
	scripts/ci-split.test.sh
	scripts/task-worktree.test.sh
	scripts/next-version.test.sh
	scripts/release-notes.test.sh
	scripts/install.test.sh
	scripts/visual.test.sh

test-budget: ## time budgets of the board, blockers and queues (KB KIN-A-34 §10), as processor time, without -race
	go test -count=1 -v -run 'Budget$$' ./cmd/ai-platform ./internal/workflow/adapters/sqlite

test-pkg: ## fast loop for one package: make test-pkg P=./internal/runner/...
	go test $(GO_RACE) -shuffle=on -count=1 $(P)

COMPOSE_TEST := $(wildcard deploy/compose.test.yml)

# KIN-355: only the packages where the tag adds test files; `make test` has already run all the others. The whole
# package runs, so its unit tests also run where the sandbox and Docker are available. The second list counts twice
# (sed p): an unchanged package has 3 equal lines, one that got more test files has 2.
GO_TEST_FILES := go list -f '{{.ImportPath}} {{.TestGoFiles}} {{.XTestGoFiles}}'
INTEGRATION_PKGS = $(shell { $(GO_TEST_FILES) ./...; $(GO_TEST_FILES) -tags=integration ./... | sed p; } | sort | uniq -c | awk '$$1 == 2 { print $$2 }')

test-integration: ## integration tests (//go:build integration); test stack always torn down
ifneq ($(HAS_GO),)
	@[ -n "$(INTEGRATION_PKGS)" ] || { echo "no packages with integration tests found"; exit 1; }
ifneq ($(COMPOSE_TEST),)
	docker compose -f $(COMPOSE_TEST) up -d --wait; \
	  go test $(GO_RACE) -count=1 -timeout=$(GO_TEST_TIMEOUT) -tags=integration $(INTEGRATION_PKGS); rc=$$?; \
	  docker compose -f $(COMPOSE_TEST) down -v --remove-orphans; exit $$rc
else
	go test $(GO_RACE) -count=1 -timeout=$(GO_TEST_TIMEOUT) -tags=integration $(INTEGRATION_PKGS)
endif
endif

PW_ARGS ?=

# PLAYWRIGHT_SKIP_BROWSER_GC: the browser cache is shared by every worktree and other Playwright installs; the
# default install would delete the browser builds of other Playwright versions.
# KIN-342: --with-deps runs apt-get update, which fails as a whole when one source does. GitHub's runner image brings
# packages.microsoft.com, which sometimes answers 403 and which nothing here needs.
visual-browser: web-deps ## install the pinned Chromium headless shell for the demo flow and capture (once per machine)
ifneq ($(GITHUB_ACTIONS),)
	grep -rl packages.microsoft.com /etc/apt/sources.list.d 2>/dev/null | xargs -r sudo rm -f
endif
	cd web && PLAYWRIGHT_SKIP_BROWSER_GC=1 npx playwright install --only-shell chromium $(if $(CI),--with-deps)

# KIN-155/KIN-293: visual regression + axe suite (Playwright) over a fresh demo seed, in the same pinned container here
# and in CI (scripts/visual.sh; needs Docker). Baselines: web/e2e/__screenshots__. SCREENS/VARIANTS narrow any of these
# targets; PW_ARGS passes other Playwright options, e.g. PW_ARGS=--last-failed.
export SCREENS VARIANTS

visual-build: web-deps ## web assets + the static Linux binary the visual container runs
	npm --prefix web run build
	npm --prefix web run build:gallery
	CGO_ENABLED=0 GOOS=linux go build -ldflags "-X main.version=$(VERSION)" -o bin/visual/ai-platform ./cmd/ai-platform

test-visual: visual-build ## screenshots of key screens x themes/widths/EN-RU/Mini App + axe, same result as CI
	scripts/visual.sh check $(PW_ARGS)

test-visual-quick: ## only some screens: make test-visual-quick SCREENS="overview board" [VARIANTS=desktop-light-en]
	@[ -n "$(SCREENS)" ] || { echo 'usage: make test-visual-quick SCREENS="overview board" [VARIANTS="desktop-light-en mobile-dark-ru"]'; exit 2; }
	@$(MAKE) --no-print-directory test-visual

test-visual-update: visual-build ## re-record the baselines that changed (web/e2e/__screenshots__)
	scripts/visual.sh update $(PW_ARGS)

# KIN-183/KIN-184: the investor demo path end to end (sign in → overview → create task → Plan with AI → merged →
# artifact download → approve), on its own fresh wall-clock demo seed in data/demo-flow at http://localhost:<port>.
DEMO_FLOW_DIR := data/demo-flow

test-demo-flow: build visual-browser ## Playwright: the investor demo path on a fresh make demo seed
	cd web && npx playwright test --config playwright.demo.config.ts $(PW_ARGS); rc=$$?; cd .. && bin/ai-platform demo --remove --data-dir $(DEMO_FLOW_DIR); exit $$rc

# KIN-166: the presentation kit — framed hero screenshots (light/dark, EN/RU, 2x) and the core-flow recording in
# docs/demo/, from a fresh pinned demo seed in data/capture (web/playwright.capture.config.ts, web/e2e/capture).
CAPTURE_DIR := data/capture

demo-capture: build visual-browser ## presentation kit: docs/demo/ screenshots + core-flow WebM from a fresh demo seed
	cd web && PLAYWRIGHT_SKIP_BROWSER_GC=1 npx playwright install ffmpeg
	cd web && npx playwright test --config playwright.capture.config.ts $(PW_ARGS); rc=$$?; cd .. && bin/ai-platform demo --remove --data-dir $(CAPTURE_DIR); exit $$rc

# KIN-294: the pictures of the documentation site, from a fresh pinned demo seed in data/docs-shots. What each picture
# shows and which controls it numbers: web/e2e/docs/guide.ts.
DOCS_SHOTS_DIR := data/docs-shots

docs-screenshots: build visual-browser ## docs site pictures (EN/RU, light/dark) into docs/site/content/assets/screens; PW_ARGS="-g runner-add"
	cd web && DOCS_SHOTS=write npx playwright test --config playwright.docs.config.ts $(PW_ARGS); rc=$$?; cd .. && bin/ai-platform demo --remove --data-dir $(DOCS_SHOTS_DIR); exit $$rc

test-docs-shots: build visual-browser ## every button and field the docs point at still exists (EN + RU, writes nothing)
	cd web && npx playwright test --config playwright.docs.config.ts $(PW_ARGS); rc=$$?; cd .. && bin/ai-platform demo --remove --data-dir $(DOCS_SHOTS_DIR); exit $$rc

test-visual-pull: ## copy the baselines the newest Visual run on dev re-recorded (or RUN=<run id>)
	scripts/visual-baselines.sh $(RUN)

GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK   ?= go run golang.org/x/vuln/cmd/govulncheck@v1.10.0

SHELLCHECK ?= shellcheck

# CI must have shellcheck; locally it is optional.
lint-sh: ## shellcheck the installer, the release script and the provisioning scripts (KIN-210)
	@if command -v $(SHELLCHECK) >/dev/null; then $(SHELLCHECK) install.sh scripts/next-version.sh scripts/release-notes.sh scripts/visual.sh scripts/visual-baselines.sh scripts/visual-report.sh scripts/ci-changes.sh scripts/go-shard.sh && \
	  $(SHELLCHECK) -s sh internal/provisioning/adapters/sshhost/scripts/*.sh; \
	elif [ -n "$$CI" ]; then echo "shellcheck is missing"; exit 1; else echo "shellcheck not installed: skipped"; fi

lint: web-deps lint-sh ## go vet + golangci-lint + shellcheck + oxlint + stylelint + TypeScript typecheck
ifneq ($(HAS_GO),)
	go vet $(GO_PKGS)
	@command -v $(GOLANGCI_LINT) >/dev/null || { echo "golangci-lint not installed (https://golangci-lint.run)"; exit 1; }
	$(GOLANGCI_LINT) run $(GO_PKGS)
endif
ifneq ($(HAS_WEB),)
	npm --prefix web run lint
	npm --prefix web run typecheck
endif

vuln: web-deps ## known-vulnerability scan: govulncheck + npm audit (high and above)
ifneq ($(HAS_GO),)
	$(GOVULNCHECK) $(GO_PKGS)
endif
ifneq ($(HAS_WEB),)
	npm --prefix web audit --audit-level=high
endif

release-snapshot: ## local GoReleaser snapshot build into dist/ (no publishing)
	goreleaser release --snapshot --clean

docker: ## build the Control Plane image (ghcr.io/tr1gl1de/kindevai:local)
	docker compose build --build-arg VERSION=$(VERSION) cp

cover: ## coverage report to coverage.out
	go test $(GO_RACE) -shuffle=on -count=1 -timeout=$(GO_TEST_TIMEOUT) -coverprofile=coverage.out $(GO_PKGS) && go tool cover -func=coverage.out | tail -1

dev: ## run control plane on this worktree's port (web: npm --prefix web run dev in another shell)
	go run ./cmd/ai-platform serve --addr 127.0.0.1:$${KINDEV_PORT:-8080} --data-dir $${KINDEV_DATA_DIR:-./data}

demo: build ## fake demo dataset, no secrets: recreates data/demo, serves it on this worktree's port (DEMO_NOW=<RFC 3339>)
	bin/ai-platform demo --reset --addr 127.0.0.1:$${KINDEV_PORT:-8080} --data-dir $(DEMO_DIR) $(if $(DEMO_NOW),--now $(DEMO_NOW))

demo-clean: ## remove the demo data directory (only one the demo seeded)
	@if [ -x bin/ai-platform ]; then bin/ai-platform demo --remove --data-dir $(DEMO_DIR); \
	else go run ./cmd/ai-platform demo --remove --data-dir $(DEMO_DIR); fi

gallery: web-deps ## the UI's components in every state (development only, needs no server), on this worktree's port + 2
	@echo "Gallery: http://localhost:$$(( $${KINDEV_PORT:-8080} + 2 ))/gallery.html"
	cd web && npx vite --strictPort --port $$(( $${KINDEV_PORT:-8080} + 2 ))

concept: web-deps ## KIN-373: the prototype of the IDE-like shell (development only, needs no server), on this worktree's port + 2
	@echo "Concept: http://localhost:$$(( $${KINDEV_PORT:-8080} + 2 ))/concept.html"
	cd web && npx vite --strictPort --port $$(( $${KINDEV_PORT:-8080} + 2 ))

concept-check: build visual-browser ## KIN-373: axe, keyboard and the walk that counts clicks; CONCEPT_PICTURES=<folder> writes the pictures
	npm --prefix web run build:concept
	cd web && npx playwright test --config playwright.concept.config.ts $(PW_ARGS); rc=$$?; cd .. && bin/ai-platform demo --remove --data-dir data/concept; exit $$rc

docs: ## documentation site (docs/site, MkDocs Material) into docs/site/build; once: pip install -r docs/site/requirements.txt
	NO_MKDOCS_2_WARNING=1 python3 -m mkdocs build --strict -f docs/site/mkdocs.yml

docs-serve: ## live preview of the documentation site on this worktree's port + 1
	NO_MKDOCS_2_WARNING=1 python3 -m mkdocs serve -f docs/site/mkdocs.yml -a 127.0.0.1:$$(( $${KINDEV_PORT:-8080} + 1 ))

clean: ## remove build/test leftovers of this worktree (keeps data/ and .env)
	rm -rf bin/ dist/ coverage.* *.test *.out web/dist/app web/coverage web/test-results web/playwright-report web/build docs/site/build
ifneq ($(COMPOSE_TEST),)
	docker compose -f $(COMPOSE_TEST) down -v --remove-orphans 2>/dev/null || true
endif
