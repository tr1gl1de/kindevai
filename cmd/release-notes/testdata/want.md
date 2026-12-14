## Новое / New features

- Add GitHub Actions runner pools (KIN-206, [#230](https://github.com/acme/app/pull/230), [#236](https://github.com/acme/app/pull/236))

## Исправления / Fixes

- Fix the runner reconnect loop after a control plane restart (KIN-219, [#231](https://github.com/acme/app/pull/231))
- Render task text as markdown (KIN-222, [#234](https://github.com/acme/app/pull/234))

## Улучшения / Improvements

- Explain the upgrade flow (KIN-218, [#229](https://github.com/acme/app/pull/229))
- Speed up the task list on large projects (KIN-220, [#232](https://github.com/acme/app/pull/232))
- Drop the legacy /api/v0 routes (KIN-221, [#233](https://github.com/acme/app/pull/233))
- Limit governor decisions per node and audit only transitions (KIN-224, [#238](https://github.com/acme/app/pull/238))

## Безопасность / Security

- Require confirmation for privileged dind on public repositories (KIN-223, [#240](https://github.com/acme/app/pull/240))
- Harden the GH runner agent: host-socket opt-in, work dir cleanup (KIN-225, [#239](https://github.com/acme/app/pull/239))

## Обновление / Upgrade notes

- **Breaking:** clients of /api/v0 must move to /api/v1. (KIN-221, [#233](https://github.com/acme/app/pull/233))
- **Breaking:** runner.yaml key "cp_url" is now "server".
- Set KINDEVAI_GH_APP_ID before enabling runner pools. (KIN-206, [#230](https://github.com/acme/app/pull/230))
- New database migrations, applied automatically on start (back up the data directory first): `0060_ghrunner_critical_apps.sql`, `0061_ghrunner_schedules.sql`

<details><summary>Обслуживание / Maintenance (2)</summary>

- Bump Go toolchain to 1.27.5 (KIN-227, [#241](https://github.com/acme/app/pull/241))
- Bump golang.org/x/crypto from 0.40.0 to 0.41.0 ([#235](https://github.com/acme/app/pull/235))

</details>

**Full changelog:** https://github.com/acme/app/compare/v0.1.0...v0.2.0
