# Development

[Русская версия](development.ru.md) · [← README](../../README.md)

The specification lives in the YouTrack Knowledge Base (project `KIN`, root article `KIN-A-1`).

## Architecture at a glance

- **Control Plane** — one Go process (modular monolith), SQLite in WAL mode, React Dashboard embedded with `go:embed`.
  Targets a 1 vCPU / 1 GB RAM VPS. No PostgreSQL, Redis, Temporal or RabbitMQ.
- **Runner** — Go daemon on Linux/WSL2/macOS; connects to the Control Plane over outbound WSS and runs AI programs
  in isolated git worktrees.
- **Web UI** — React + TypeScript, also served as a Telegram Mini App.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/ai-platform` | Control Plane binary (`serve`, `version`) |
| `cmd/ai-runner` | Runner daemon (`enroll`, `fingerprint`, `run`, `version`) |
| `internal/` | Go packages of the Control Plane (`internal/runner/...`: the runner, `internal/protocol`: shared wire messages) |
| `web/` | React + TypeScript Dashboard (Vite); `web/embed.go` embeds the build |
| `docs/brand/` | Brand assets: Kindevai lockup, mark and wordmark (SVG; light, dark, mono); Telegram bot avatar, Mini App photo and bot texts in `telegram/` |
| `docs/guide/` | Full reference guides, EN + RU (indexed in the README) |
| `docs/site/` | Documentation site (MkDocs Material, EN + RU), published to GitHub Pages by `.github/workflows/docs.yml`; `make docs` builds it, `make docs-screenshots` makes all its pictures from the demo again (after a UI change), `make test-docs-shots` checks that the buttons and fields they point at still exist |
| `scripts/` | Developer helpers (task worktrees, time tracking, `measure-cp.sh` and `measure-tracker.sh` load measurements) |
| `.claude/` | Claude Code rules, agents and skills used to develop this repo |

## Development commands

```bash
make help             # list targets
make dev              # run the Control Plane on this worktree's port
make demo             # fake demo dataset on this worktree's port (see "Demo mode")
npm --prefix web run dev   # Vite dev server, proxies /api to the Control Plane
make test             # Go tests (-race -shuffle=on) + web unit tests + hook/script tests
make test-visual      # screenshots of key screens (themes, widths, EN/RU, Mini App) + axe; same container as CI, needs Docker
make test-visual-quick SCREENS="overview board"   # only these screens
make test-visual-pull # copy the screenshot baselines the last Visual run on dev re-recorded (.claude/rules/testing.md)
make test-demo-flow   # Playwright: the investor demo path (sign in → create task → Make a plan → merged → approve)
make demo-capture     # presentation kit: framed screenshots + core-flow recording into docs/demo/
make lint             # go vet + TypeScript typecheck
make clean            # remove build and test leftovers
```

The runner's real-CLI tests check what the installed Claude Code and Codex load and run (repository settings, MCP
servers, hooks, skills, trusted projects) against a local fake API; CI has neither CLI and skips them. Run them
locally with `claude` (verified with 2.1.348) or `codex` (0.178.0, the npm package) and `node` on `PATH`:

```bash
go test -tags=integration -count=1 -run 'TestReal(Codex|Claude)' ./internal/runner/session/adapters/cliagent/
```

Branches start from `dev` as `feature/KIN-<n>-<slug>`; pull requests target `dev`. `main` is owner-only.

### Demo mode (`make demo`)

`make demo` builds the binary and serves a reproducible fake dataset, without GitHub, YouTrack or Telegram
credentials and without any outbound call: three projects (Acme Payments, Atlas Mobile, Nimbus Data) with members
and repositories, 25 tasks in every state with plans, review rounds, pull requests, CI and merges, agent time over
30 days, a plan discussion with an attachment, two online runners, an offline one and one waiting for approval,
pending approvals, open and resolved alerts and the audit log. It prints the URL — `http://localhost:<port>` (this
worktree's port), where passkeys work (WebAuthn refuses an IP address) — and the sign-in: `demo` / `kindevai-demo`.

- The data lives in `data/demo`, recreated on every run; `make demo-clean` removes it. The seed refuses any data
  directory that is not empty, and `--reset`/`--remove` delete only a directory with the demo marker
  (`demo.json`) naming the installation inside, so a real installation can never be seeded, switched to demo mode
  or deleted by it (a copied marker is refused). The demo listens on a loopback address only: its sign-in is public.
- The header shows a **Demo data** badge. Demo mode comes from the data directory only (no flag turns it on).
- The dataset covers the 30 days before the moment `make demo` starts, so it always reads as recent; IDs are fixed.
  `make demo DEMO_NOW=2026-12-01T09:00:00Z` pins the clock instead (the visual suite does, so its screenshots are
  stable).
- It looks set up: the step-by-step setup is done, the Overview lists the integrations as **Demo** (the demo answers for
  them itself), recent completed tasks carry sample files, the online runners report their repository mirrors, and
  `build-01` offers the runner terminal — a simulated shell inside the Control Plane that starts no process and reads
  no file (the Owner's step-up still applies).
- The dataset stays as seeded: the scheduler is off and an in-process fake answers pull requests, CI and merges.
  **Make a plan** on any created task (seeded or new) plays a simulated run to the end — plan, implement (with test
  evidence and two sample files in the **Files** panel), review, publish, then the pull request's CI and the merge —
  a few seconds per phase (`--demo-pace`, default 3s); live pull request numbers continue after the seeded ones. The
  secondary **Demo** action picks how the run goes (happy path, failing step, flaky step then a retry, …). These
  controls show only in demo mode and in developer builds; outside demo mode none of it is wired.

## Brand

Kindevai Brand System v1.0: write the name as **Kindevai** in text (the lowercase *kindevai* exists only inside the
logo artwork; identifiers such as `kindevai-runner` keep their spelling). Palette: Honey `#FFB928` (main action),
Charcoal `#242420` (text), Cream `#F9F6EC` (background), Sage `#899680` (supporting graphics). Use
`docs/brand/lockup-light.svg` on light backgrounds and `lockup-dark.svg` on dark ones; do not stretch, recolour or
set the wordmark in a font. The web UI uses Inter, Source Serif 4 and JetBrains Mono, bundled from Fontsource
(SIL Open Font License 1.1) — the browser never loads fonts from a third-party CDN. Icons are
[Lucide](https://lucide.dev) (ISC); its notice ships with the app as `/third-party-licenses.txt`.
