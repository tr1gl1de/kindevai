# CI and releases

[Русская версия](ci-and-releases.ru.md) · [← README](../../README.md)

| Trigger | What runs |
|---|---|
| PR or push to `dev` / `main` | `make lint` (go vet, golangci-lint, oxlint, tsc), tests with coverage, `make vuln` (govulncheck, npm audit), `make build`, GoReleaser config check, actionlint, Docker image build + smoke test. The tests run in parts on several machines and the check `test` waits for all of them. A PR into `dev` skips what its files cannot affect (documentation only, web only: `scripts/ci-changes.sh`); pushes and PRs into `main` check everything |
| Pull request `dev` → `main` | Nothing twice: the push to `dev` has already run these checks on the same commit, and the pull request shows them. The release itself runs lint, `make vuln` and the tests again before the tag |
| Push to `dev` that touches the UI, the demo data or Go code; label `visual` on a PR; manual run of **Visual** | **Visual**: screenshots against the baselines, accessibility checks, the investor demo path. Not a merge condition; red on `dev` means the screens changed (`make test-visual-pull` takes the re-recorded baselines) |
| Green push to `dev` | **Dev build**: Control Plane and runner binaries for linux/darwin × amd64/arm64 + `SHA256SUMS` as the artifact `ai-platform-dev-<sha>` of the **Dev build** run (kept 14 days); image `ghcr.io/tr1gl1de/kindevai-dev:latest` (separate dev package) |
| Push to `main` (the owner merges `dev` into `main`) | **Production release**, automatic: computes the next version, runs the checks, passes the `production` environment, creates the tag `vX.Y.Z`, publishes the GitHub Release (archives for linux/darwin × amd64/arm64 with the web UI embedded, `SHA256SUMS`, changelog, provenance) and image `ghcr.io/tr1gl1de/kindevai:X.Y.Z`, `:X.Y`, `:latest` |
| Manual run of **Release** (Actions → Release → Run workflow), or a PR that changes the release files | **Release dry run**: the same GoReleaser snapshot and multi-arch image build, assets checked against `SHA256SUMS`, archives as the run's artifact `release-dry-run-<sha>`. Publishes nothing. On `main`, ticking **release** (optionally with a bump) publishes a release instead |

Automation never pushes to `main` or opens PRs against it. Dependabot proposes weekly updates to `dev`.
All third-party actions and images are pinned by commit SHA / digest.

**Release notes.** Each GitHub Release lists the pull requests merged since the previous tag, one line per issue
(summary, `KIN-n`, PR links), in sections: New features, Fixes, Improvements, Security, Upgrade notes and a collapsed
Maintenance list (Dependabot, CI, tests). `scripts/release-notes.sh` sorts a PR by its label if it has one
(`feature`, `fix`, `improvement`, `security`, `maintenance`, `breaking`; created by the **Labels** workflow), else by
a Conventional prefix (`feat:`, `fix:`, `docs:`…) or the first verb of its title. Upgrade notes list new database
migrations, `BREAKING CHANGE:` lines, `[major]` titles and `Upgrade note: …` lines from PR descriptions. The release
dry run shows the notes in its job summary.

For a release people should understand at a glance, write `docs/releases/vX.Y.Z.md` (Russian, then English: what is
new, what to do when updating, known limitations) and merge it before the release. The workflow puts that text on top
as written and folds the generated list under it. Without the file the notes are the generated list alone.

The documentation site takes its version from the latest release tag, and the release starts `docs.yml` on `dev` to
rebuild it; nobody writes the number by hand.

**Required repository settings (owner, one-time)** — workflows cannot enforce these themselves:
1. Ruleset on `main`: only you may push or merge (every push to `main` is a release).
2. Environment `production` (Settings → Environments): deployment branches **`main` only**. Add yourself as a
   required reviewer if every release should wait for your click; leave reviewers empty for fully automatic releases.
3. Package `ghcr.io/tr1gl1de/kindevai`: grant Actions write access only to this repository (dev images go to
   `kindevai-dev`). After the first release, set its visibility to **Public** so `docker pull` works without a login.
4. Tags `v*` are created by the release workflow with the Actions token. If you add a tag ruleset for `v*`, the
   Actions token can no longer create them: add a repository secret `RELEASE_TOKEN` (a fine-grained token for this
   repository with *Contents: read and write*, owned by an account on the ruleset's bypass list). The workflow uses it
   only to push the tag.

Locally: `make lint vuln build`, `make release-snapshot` (needs GoReleaser).

## How a release happens

You only merge `dev` into `main`: a pull request from `dev`, or from a `release/vX.Y.Z` branch cut from a green
`dev` so that `dev` can move on. The **Release** workflow then:

1. computes the version from the highest `vX.Y.Z` tag on `main` (`scripts/next-version.sh`): the first release is
   `v0.1.0`; afterwards a patch bump, a minor bump if a commit since the last release has `[minor]` in its title,
   a major bump for `[major]` or a `BREAKING CHANGE:` footer line. A title is a commit's first line or the title
   of the merged pull request, so the easiest place for a marker is the title of the `dev` → `main` pull request;
2. runs lint, `make vuln` and the tests on that commit, then waits for the `production` environment;
3. creates the tag and publishes the GitHub Release and the image, all in the same run.

A commit of `main` that already has a tag is not released again. Releases run one at a time, so two quick merges
never get the same version; if several pushes queue up, the newest one is released. If a run fails after creating
the tag, use **Re-run failed jobs**: a tag without a GitHub Release is published again under the same version. To choose the bump yourself, run
**Actions → Release → Run workflow** on `main` with **release** ticked and a bump. Without **release** the run is a
dry run that publishes nothing; use it on `dev` to rehearse a release.
