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
- An address that refuses connections: `nettest.HoldAddr(t)` (`internal/platform/nettest`), never the port of a closed
  server — the kernel gives it to another test (KIN-302). A server that restarts on its port: `nettest.Listen` on it.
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
- CI (KIN-355): the check `test` is green only when every part of `go-tests` and `web-tests` is. `make test-integration`
  runs the packages that have `//go:build integration` test files. A test that reads files outside its own half of the
  repo (a Go test reading `web/`, any test reading `docs/`) needs those paths in `scripts/ci-changes.sh`, or a PR that
  changes only them skips it.

## Step-up coverage (KIN-462)
- A guarded route (KIN-441 classification) is proved either by a case in `cmd/ai-platform/stepup_matrix_e2e_test.go` or,
  when its guard needs state the served binary cannot reach, by a handler test listed in `stepUpGuardedElsewhere`.
  Every such entry needs a `reason` saying why the matrix cannot reach the guard.
- The listed test sends the request without a grant and passes the answer to
  `stepuptest.Covers(t, "METHOD /pattern", "<action>:<target>", code, body)`. Covers IS the assertion (403
  `step_up_required`, exact scope incl. target), not a marker after one; `CoversError` is the variant for a route that
  answers another error code with the scope (passkey registration: `reauth_required`).
- The matrix reads the calls from the test sources (tests of other packages run in other binaries) and fails when a
  listed route/action has no call or a call is not listed. Route: literal; scope: literal or `"action:" + expr`. Only
  statements of the test function or of a `t.Run` body count, never under if/for/switch, in helpers or in tests that skip.

## Demo flow (KIN-183) — `make test-demo-flow`
- `Demo flow` (`demo-flow.yml`) runs `web/e2e/*.flow.ts` after a merge into dev, by hand, and once when a PR gets the label
  `visual`; never a merge condition. A newer push waits for the running run instead of cancelling it (KIN-615).

## Visual regression suite (KIN-155) — `make test-visual`
- Playwright (`web/playwright.config.ts`, `web/e2e/`) starts the built binary with a fresh demo seed (`ai-platform demo
  --reset`, KIN-154) inside the pinned container and opens every screen of `web/e2e/support/screens.ts`
  in every variant of `web/e2e/support/matrix.ts` (desktop 1440 / tablet 834 / mobile 390 × light/dark EN, RU desktop +
  mobile × light/dark, Telegram Mini App 390×720 with Telegram light/dark theme params). Each page: no horizontal scroll,
  no console errors (CSP violations included), axe WCAG 2.2 A/AA clean; where its picture is compared (below), a
  screenshot vs the baseline: the full page, or the window alone for a screen that shows an open menu.
- **Pictures compared** (KIN-561, `web/e2e/support/pictures.ts`): core screens in every variant, the others in
  `desktop-light-ru` and `mobile-dark-ru`; page checks run everywhere. A screen is core when a theme or a width can break it
  unnoticed by those two and it is a main screen or shows the shared parts. `update` compresses losslessly (sharp).
- Stable by construction: browser clock frozen at the seed's "now" (2026-12-01T09:00Z), UTC, reduced motion, CSS
  animations off, fonts awaited, live API values pinned to the seed's "now" (runner heartbeats, running
  durations, CLI limit resets, the Control Plane's host disk, the disk history: one point, no forecast; `pinLiveValues` in `e2e/support/demo.ts`), `/api/setup/status` (rate-limited) answered by the suite. If a screen still
  flickers, fix the cause (or pin the value in `e2e/support/demo.ts`), never raise the diff tolerance (`maxDiffPixels: 50`).
- Baselines: `web/e2e/__screenshots__/<variant>/<screen>.png`, one set, drawn by the container
  `mcr.microsoft.com/playwright:v<version>-noble` pinned in `scripts/visual.sh`. CI and a laptop run the same script, so
  the result is the same (amd64; on an Apple Silicon host the arm64 image may hint fonts differently). Needs Docker.
  Bumping `@playwright/test` = update `IMAGE` there (a script test compares the versions) and re-record everything.
- **Not part of the PR checks (KIN-293)**: `Visual` (`.github/workflows/visual.yml`) runs after a merge into dev (a
  newer commit cancels the older run), by hand (`gh workflow run visual.yml --ref <branch>`) and once when a PR gets the
  label `visual`. Never wait for it before merging; `make test` does not run it.
- **CI runs the suite as shards (KIN-560)**: the whole matrix is ~23 min, so `visual.yml` runs one job per group of
  variants (`light-en`, `light-other`, `dark-en`, `dark-other`) plus one for the terminal check, each ~6 min, with the
  container stopped at `VISUAL_TIMEOUT` (900 s in CI; by default 1500 with `SCREENS` or `VARIANTS`, 5400 for the whole matrix) and the job at 25 min, so the uploads always get to run. The jobs are `visual-shard (<shard>)`; the job `visual` aggregates them (`needs`, `always()`) and is the one status name: green only when every shard is. A new variant in
  `matrix.ts` must be added to a shard (a script test fails otherwise). Timeout = exit 124 with its own message, not a
  screenshot difference; whatever was recorded before it is still uploaded, with an `INCOMPLETE` marker file (written by `visual.sh`) in the artifact. A job that fails does not stop the others.
- **A task that changes the UI checks its screens locally**:
  `make test-visual-quick SCREENS="overview board" [VARIANTS="desktop-light-en mobile-dark-ru"]` (names from
  `web/e2e/support/screens.ts` and `matrix.ts`; `SCREENS=terminal` on its own), or everything with `make test-visual`.
  Diffs: `web/test-results/**/*-diff.png`. Only the screens you meant to change may differ; console/axe/scroll failures
  are bugs to fix. Safe in parallel worktrees: no network, own port and in-memory data per container, 2 workers and
  4 CPUs each (`VISUAL_WORKERS`, `VISUAL_CPUS`).
- **Behaviour without pictures (KIN-631)**: `make test-e2e` runs all of `web/e2e` in the same container with
  `--ignore-snapshots` (keyboard, focus, axe, layout shift, console), e.g. `PW_ARGS=e2e/forms.e2e.ts`. A plain
  `npx playwright test` builds the gallery itself when it is missing, but not again after a change: `npm run build:gallery`.
- **Baselines are refreshed after the merge, never in the feature PR** (parallel PRs would invalidate each other's
  PNGs). Whoever merged the UI change owns it:
  1. The `Visual` run on dev goes red and uploads the re-recorded sets `visual-baselines-<shard>` and `visual-report-<shard>` (expected /
     actual / diff; the first 150 screens per shard). Look at the diffs: `gh run download <run> -p 'visual-report-*'`, open
     `index.html` in each folder. Console/axe/scroll/layout failures are in `visual-checks-report-<shard>`: bugs to fix, not baselines to take.
  2. From a fresh branch off dev: `make test-visual-pull` (newest finished dev run; `RUN=<id>` for another one). It
     merges the shards' sets into one and refuses a set older than the branch's baselines, a shard job that neither
     passed nor failed (cancelled, timed out) and a set with the `INCOMPLETE` marker; `FORCE=1 make test-visual-pull`
     takes what exists anyway. After a re-run of one shard only artifacts newer than that shard's latest attempt
     count, and of two with one name the newer wins.
  3. Commit the PNGs as one small PR (`KIN-<n>: update visual baselines`); its merge turns dev green. One refresh covers
     every merge up to that run.
  - New screen: add it to `screens.ts`; the dev run records it the same way (a missing baseline fails the run once).
  - No `visual-baselines-*` in a red run: the screenshots passed and only the page checks failed (`visual-checks-report`),
    or the suite never ran or was cancelled (read the log, then `gh workflow run visual.yml --ref dev`). If CI cannot
    give them, `make test-visual-update` on a fresh branch off dev draws the same pixels (KIN-313).
  - `make test-visual-update` re-records locally with the same container, e.g. after a Playwright bump.
