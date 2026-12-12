---
paths:
  - "**/*_test.go"
  - "**/testdata/**"
  - "**/*.test.ts"
  - "**/*.test.tsx"
  - "Makefile"
  - "web/e2e/**"
  - "web/playwright.config.ts"
---
# Testing rules — every test must be safe to run in parallel, in any order, in several worktrees at once
- Go: call `t.Parallel()` in every test and subtest unless it truly mutates process-global state; then name the
  reason in a comment. Suite runs with `-race -shuffle=on`, so hidden order dependencies fail fast.
- No shared filesystem: use `t.TempDir()`; never write into the repo, `data/`, `/tmp/<fixed-name>` or `$HOME`.
- SQLite: a fresh DB per test with real migrations applied — no shared file. Use `dbtest.Open(t)` / `dbtest.Path(t)`
  (`internal/platform/db/dbtest`): a copy of a template migrated once per test binary in `t.TempDir()`; migrating per
  test made packages take minutes (KIN-175). Only migration tests run `db.Migrate` on an empty database.
- Runner e2e tests never depend on the host: fake the probe's disk/tools (`e2eProbe`), wait by time (`waitFor`).
- Network: `httptest.NewServer` / listen on `127.0.0.1:0`; never a fixed port. No real external calls (YouTrack,
  GitHub, Telegram) in unit tests — fake them behind interfaces.
- HTTP clients in tests: `srv.Client()`, or a client with its own `Transport` closed via `t.Cleanup` (`newClient(t)` in
  `cmd/ai-platform`). Never `http.Get`/`http.DefaultClient`, an `http.Client` without `Transport` or `websocket.Dial`
  without `HTTPClient`: closing any httptest server closes the idle connections of the shared `http.DefaultTransport`
  and can break a parallel test (KIN-286). Lint (`forbidigo`) catches the first two, review the rest.
- Time and randomness are injected (clock interface, seeded rand); no `time.Sleep` for synchronisation —
  use channels, `t.Context()` deadlines or polling with a timeout.
- Config via function parameters, not `os.Setenv`; if env is unavoidable use `t.Setenv` (that test cannot be parallel).
- Layers: unit tests next to code (fast, default `make test`); integration tests behind `//go:build integration`
  (`make test-integration`); fixtures in `testdata/`. Golden files updated only with `-update` flag.
- Frontend: Vitest + Testing Library, tests query by role/label, network mocked (MSW); no fixed ports.
- Frontend timing (KIN-82): enter text with `fill()` from `web/src/test/render.tsx` (one paste) and keep `user.type`
  for keystroke behaviour (special keys, per-key reactions). The per-test (30 s) and findBy/waitFor (5 s) limits are
  set once in `web/vite.config.ts` / `web/src/test/setup.ts` for a loaded machine — no per-test timeouts or sleeps.
- Leave nothing behind: every resource a test creates is released via `t.Cleanup` (servers, DBs, goroutines,
  child processes, containers). Child processes are killed with their process group; goroutines stop on
  `t.Context()` cancel. A test that leaves files outside `t.TempDir()` or a running process is a failing test.
- Integration tests needing Docker use the worktree's `COMPOSE_PROJECT_NAME` and are torn down with
  `docker compose down -v --remove-orphans` even on failure (`make test-integration` does this).
- A test for every acceptance criterion; a regression test for every bug fix.

## Visual regression suite (KIN-155) — `make test-visual`
- Playwright (`web/playwright.config.ts`, `web/e2e/`) starts the built binary with a fresh demo seed (`ai-platform demo
  --reset --data-dir data/visual`, KIN-154) on this worktree's port and opens every screen of `web/e2e/support/screens.ts`
  in every variant of `web/e2e/support/matrix.ts` (desktop 1440 / tablet 834 / mobile 390 × light/dark EN, RU desktop +
  mobile × light/dark, Telegram Mini App 390×720 with Telegram light/dark theme params). Each page: full-page screenshot
  vs the baseline, no horizontal scroll, no console errors (CSP violations included), axe WCAG 2.2 A/AA clean.
- Stable by construction: browser clock frozen at the seed's "now" (2026-12-01T09:00Z), UTC, reduced motion, CSS
  animations off, fonts awaited, live API values pinned to the seed's "now" (runner heartbeats, running
  durations, CLI limit resets, the Control Plane's host disk; `pinLiveValues` in `e2e/support/demo.ts`), `/api/setup/status` (rate-limited) answered by the suite. If a screen still
  flickers, fix the cause (or pin the value in `e2e/support/demo.ts`), never raise the diff tolerance (`maxDiffPixels: 50`).
- Baselines: `web/e2e/__screenshots__/<variant>/<screen>.png`, one set for Linux + the Chromium pinned by the exact
  `@playwright/test` version (bumping it = re-record all). `make visual-browser` installs that browser once per machine
  (never run a bare `npx playwright install`: without `PLAYWRIGHT_SKIP_BROWSER_GC=1` it deletes other versions' browsers).
- Runs in CI as the separate workflow `Visual` (`.github/workflows/visual.yml`) on PRs touching `web/**`, Go code
  (`cmd/**`, `internal/**`, `go.*`) or the Makefile, and on pushes to dev; `make test` does not run it.
- **A PR that changes the UI on purpose refreshes the baselines:**
  1. Push. The `Visual` job fails on the changed screens, uploads `visual-report` (HTML report: expected / actual /
     diff per screen) and re-records just those screens on CI's Linux into the artifact `visual-baselines`.
  2. Look at the diffs (`gh run download <run> -n visual-report`, open `index.html`): only the screens you meant to
     change may differ; console/axe/scroll failures are bugs to fix, not baselines.
  3. `make test-visual-pull` (= `scripts/visual-baselines.sh [run-id]`) copies the CI baselines into
     `web/e2e/__screenshots__`; commit them in the same PR (`KIN-<n>: update visual baselines`), push, the job goes green.
  - Locally `make test-visual-update` re-records changed screens on your machine (same Chromium; font hinting may
    differ slightly from CI, so prefer the CI artifact for what you commit). Narrow any run with
    `PW_ARGS="--project=desktop-light-en -g overview"`.
  - Two UI PRs in flight: after merging `origin/dev`, keep neither side's PNGs by hand — push and pull the
    re-recorded set from CI again. New screen: add it to `screens.ts`; the first run records it (missing baselines are
    written and fail the run once).
