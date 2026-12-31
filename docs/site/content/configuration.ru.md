# Все настройки и флаги { #all-settings-and-flags }

Каждая настройка Control Plane — флаг `ai-platform serve`; у большинства есть переменная окружения с тем же смыслом
(`KINDEV_*`). Флаг в командной строке важнее переменной. Точный список для вашей версии: `ai-platform serve -h` и
`ai-runner run -h`.

## Control Plane (`ai-platform`) { #control-plane }

### Команды { #commands }

| Команда | Назначение |
|---|---|
| `serve` | запустить Control Plane |
| `setup-token` | напечатать одноразовый токен первой настройки (`--data-dir`) |
| `health` | ненулевой код, если `/api/health` не ответил 200 (`--url`, `--timeout`); проверка здоровья Docker |
| `recover-owner` | напечатать разовую ссылку восстановления владельца (`--data-dir`, `--public-url`, `--login`) |
| `export` | онлайн-архив бэкапа (`--data-dir`, `--out`, `--key-out` или `--without-key`, `--key-file`) |
| `import` | восстановление в пустой каталог данных (`--data-dir`, `--archive`, `--key`, `--key-file`) |
| `demo` | демо-данные на loopback (используется `make demo`) |
| `version` | напечатать версию |

### Флаги `serve` { #serve-flags }

| Флаг | Переменная | По умолчанию | Значение |
|---|---|---|---|
| `--addr` | — | `127.0.0.1:8080` | адрес прослушивания |
| `--data-dir` | `KINDEV_DATA_DIR` | `./data` (`/data` в образе) | SQLite, ключи, артефакты; создаётся при отсутствии |
| `--key-file` | — | `<data-dir>/secrets/master.key` | файл ключа шифрования |
| `--public-url` | `KINDEV_PUBLIC_URL` | — | публичные адреса через запятую (например, `https://kindevai.example.com`); подключения раннеров к другому хосту отклоняются; используется в ссылках (YouTrack, Telegram, ссылки на файлы) и как адрес, по которому машины обращаются к инструментам панели в [чатах](orchestrator.md#tools), а ваши клиенты к [MCP](mcp.md) |
| `--trusted-proxies` | `KINDEV_TRUSTED_PROXIES` | нет | CIDR обратных прокси, чьим `X-Forwarded-*` верим (на том же хосте: `127.0.0.1/32,::1/128`) |
| `--runner-plain-ws-peers` | `KINDEV_RUNNER_PLAIN_WS_PEERS` | — | CIDR, которые считаются «этим хостом» для раннеров по `ws://` кроме loopback (шлюз Compose) |
| `--github-api-url` | `KINDEV_GITHUB_API_URL` | `https://api.github.com` | GitHub Enterprise Server: `https://<host>/api/v3` |
| `--runner-output-retention-days` | `KINDEV_RUNNER_OUTPUT_RETENTION_DAYS` | `14` | сколько дней хранится вывод раннера после завершения |
| `--runner-event-retention-days` | `KINDEV_RUNNER_EVENT_RETENTION_DAYS` | `30` | сколько дней хранятся остальные события |
| `--runner-output-limit-mb` | `KINDEV_RUNNER_OUTPUT_LIMIT_MB` | `1024` | общий объём вывода раннеров; первым вытесняется самый старый завершённый |
| `--attachments-quota-mb` | `KINDEV_ATTACHMENTS_QUOTA_MB` | `2048` | общий объём файлов чата плана, [карточек](card.md#limits) и [чатов с оркестратором](orchestrator.md#files); `0` выключает загрузку |
| `--attachments-terminal-grace` | `KINDEV_ATTACHMENTS_TERMINAL_GRACE` | `1h` | через сколько удалить файлы задачи в COMPLETED или CANCELLED либо карточки в «Готово» и сессии CLI задачи на раннерах; `0` — при следующей очистке |
| `--attachments-failed-grace` | `KINDEV_ATTACHMENTS_FAILED_GRACE` | `168h` | через сколько удалить файлы вложений задачи в FAILED и её сессии CLI на раннерах (перезапуск отменяет удаление); `0` — как terminal grace |
| `--attachments-max-age-days` | `KINDEV_ATTACHMENTS_MAX_AGE_DAYS` | `30` | через сколько дней удалить отправленные файлы ещё открытой задачи; `0` — выключено |
| `--artifacts-quota-mb` | `KINDEV_ARTIFACTS_QUOTA_MB` | `2048` | общий объём файлов агентов; `0` — без квоты |
| `--artifacts-retention-days` | `KINDEV_ARTIFACTS_RETENTION_DAYS` | `0` | удалять файлы агентов старше N дней (`0` — хранить вместе с задачей или проектом) |
| `--artifact-shares` | `KINDEV_ARTIFACT_SHARES` | `true` | разрешить разовые ссылки `<public-url>/s/<token>` |
| `--cli-usage-high-notice` | `KINDEV_CLI_USAGE_HIGH_NOTICE` | `false` | уведомлять ещё и при 90% окна лимита CLI |
| `--live-thinking` | `KINDEV_LIVE_THINKING` | `true` | показывать вживую ход мыслей агента, пока идёт попытка; он нигде не хранится. `false`: раннеры его не передают и не запрашивают у CLI |
| `--runner-slot-ceiling` | `KINDEV_RUNNER_SLOT_CEILING` | `6` | максимум шагов workflow, которые раннер выполняет одновременно (1..64). Раннер без лимита получает 6; `ai-runner run --max-parallel-steps` и лимит Владельца для раннера могут его понизить, но не выше этого потолка. Заданное нечисловое значение останавливает запуск |
| `--live-answer` | `KINDEV_LIVE_ANSWER` | `true` | показывать ответ в чате задачи, пока AI CLI его пишет, отдельно от хода мыслей; черновик нигде не хранится, сохраняется только готовый ответ. `false`: ответ появляется, когда он готов |
| `--pre-migration-backups` | `KINDEV_PRE_MIGRATION_BACKUPS` | `3` | сколько копий базы хранить в `<data-dir>/backups`; они делаются [перед тем, как обновление меняет базу](upgrading-reference.md#pre-migration-backup) (1..100); `0` — не делать |
| `--terminal-recording` | `KINDEV_TERMINAL_RECORDING` | `false` | записывать вывод терминала раннера (ввод — никогда) в asciicast |
| `--terminal-recording-retention-days` | `KINDEV_TERMINAL_RECORDING_RETENTION_DAYS` | `30` | сколько дней хранятся записи |

### Переменные Docker Compose { #docker-compose-variables }

| Переменная | По умолчанию | Значение |
|---|---|---|
| `KINDEV_IMAGE_TAG` | `local` (сборка из исходников) | тег образа, например `X.Y.Z` или `latest` |
| `DOMAIN` | — | публичное имя для сертификата Caddy (`--profile https`); без него Caddy обслуживает `https://localhost` |
| `KINDEV_PUBLIC_URL` | — | передаётся в `--public-url` |
| `KINDEV_PORT` | `8080` | порт на loopback хоста |
| `KINDEV_SUBNET` | `172.29.240.0/24` | сеть Compose; она же доверенный диапазон прокси |
| `KINDEV_RUNNER_PLAIN_WS_PEERS` | `172.29.240.1/32` | шлюз Compose, чтобы раннер на этом хосте мог использовать `ws://` |

## Раннер (`ai-runner`) { #runner }

### Команды { #commands_1 }

| Команда | Назначение |
|---|---|
| `enroll --server URL` | регистрация по одноразовому токену (скрытый ввод, stdin или `--token-file <файл 0600>`; `--token` запрещён) |
| `fingerprint` | напечатать отпечаток ключа `SHA256:` для сверки перед одобрением |
| `run` | демон |
| `test-network` | проверка выхода в сеть и доступности strict egress здесь |
| `cli-login claude\|codex\|status` | залогинить AI CLI для раннера (`--cli-home`, `--token-file`) |
| `cli-install claude\|codex` | установить Claude Code или Codex для раннера или обновить установленную так копию (`--cli-home`, `--data-dir`) |
| `version` | напечатать версию |

Все команды принимают `--data-dir` (по умолчанию `/var/lib/kindevai-runner` от root, иначе
`$XDG_DATA_HOME/kindevai-runner` или `~/.local/share/kindevai-runner`).

### Флаги `run` { #run-flags }

| Флаг | Переменная | По умолчанию | Значение |
|---|---|---|---|
| `--projects` | `KINDEV_RUNNER_PROJECTS` | все выданные | id проектов через запятую, которые принимает раннер |
| `--git-base-url` | `KINDEV_RUNNER_GIT_BASE_URL` | `https://github.com` | откуда забираются репозитории; токены уходят только на этот хост |
| `--workspace-min-free-mib` | — | `2048` | сколько свободного места нужно перед подготовкой рабочей копии |
| `--cli-home` | `KINDEV_RUNNER_CLI_HOME` | `HOME` пользователя | отдельный каталог для логинов CLI |
| `--cli-install` | `KINDEV_RUNNER_CLI_INSTALL` | `on` | [установка Claude Code / Codex из панели](runners-reference.md#cli-install): `on` или `off` |
| `--sdk-install` | `KINDEV_RUNNER_SDK_INSTALL` | `on` | самому [ставить недостающий Go или Node.js для шага](runners-reference.md#sdk-install): `on` или `off`. Под root никогда, что бы ни было задано. У владельца проекта есть [свой переключатель](autonomy.md#sdk) |
| `--max-parallel-steps` | — | `0` (без своего лимита) | сколько шагов назначать одновременно; потолок панели `--runner-slot-ceiling` действует всегда |
| `--commit-identity` | `KINDEV_RUNNER_COMMIT_IDENTITY` | ваши имя и почта git | `Имя <почта>`: автор и коммиттер всех коммитов задач на этой машине. Без него: `user.name` и `user.email` из каталога программ ИИ, иначе бот GitHub App, иначе нейтральное имя |
| `--agent-hooks` | `KINDEV_RUNNER_AGENT_HOOKS` | выключено | разрешить программам ИИ запускать хуки этой машины в задачах, где можно менять код; в запусках только для чтения — никогда, хуки репозитория не запускаются. [Разрешения агента их не ограничивают](security.md#machine-extensions) |
| `--agent-mcp` | `KINDEV_RUNNER_AGENT_MCP` | выключено | разрешить программам ИИ запускать MCP-серверы этой машины, по тем же правилам. [То же предупреждение](security.md#machine-extensions) |
| `--agent-git-credentials` | `KINDEV_RUNNER_AGENT_GIT_CREDENTIALS` | `scoped` | какие [учётные данные git](security.md#sandbox) получают программы, запущенные агентом: `scoped` (репозитории проекта и `--agent-git-allow`) или `operator` (ваши для любого адреса) |
| `--agent-git-allow` | `KINDEV_RUNNER_AGENT_GIT_ALLOW` | — | начала адресов через запятую, git-зависимостям по которым тоже можно отдавать ваши учётные данные |
| `--self-update` | `KINDEV_RUNNER_SELF_UPDATE` | пусто (выключено); `install.sh` задаёт его при systemd | `system` или `user`: разрешить [обновление из панели](upgrading-reference.md#update-agent) |
| `--update-state-dir` | `KINDEV_RUNNER_UPDATE_STATE_DIR` | `/var/lib/kindevai-runner-update` или `~/.local/state/kindevai-runner-update` | вместе с `--self-update`: где служба обновления оставляет результат |
| `--measure-space` | — | выкл. | измерять потребителей места раз в 6 ч (страница «Хранилище») |
| `--usage-probe` | — | выкл. | обновлять лимиты Claude Code запросом `claude -p /usage` без расхода токенов |
| `--repo-seed owner/name=/abs/path` | `KINDEV_RUNNER_REPO_SEEDS` | — | заполнить зеркало из локальной копии (можно несколько) |
| `--allow-terminal` | — | выкл. | разрешить терминал владельца на этом хосте (вне песочницы) |
| `--terminal-shell` | — | `$SHELL`, иначе `/bin/sh` | shell терминала (абсолютный путь) |
| `--terminal-sessions` | — | `1` | одновременные сессии терминала (1–3) |
| `--ci-workloads` | — | выкл. | запускать раннеры GitHub Actions в Docker (эквивалент root) |
| `--allow-host-socket` | — | выкл. | с `--ci-workloads`: разрешить раннеры `host-socket` |
| `--dind-image-repos` | — | `docker.io/library/docker` | с `--ci-workloads`: разрешённые репозитории образа dind |
| — | `KINDEV_RUNNER_SHUTDOWN_GRACE` | `25s` (файл сервиса для CI задаёт `60s`) | время на остановку CI-раннеров при выключении хоста (длительность Go, 5s–10m) |

## Установщик (`install.sh`) { #installer-installsh }

См. [Установка → параметры установщика](installation-reference.md#variants). `… | sh -s -- --help` выводит их для текущей версии.

## Настройки в панели { #settings-in-the-panel }

Большая часть поведения настраивается в интерфейсе, хранится в базе и попадает в аудит:

| Где | Что |
|---|---|
| **Интеграции** | GitHub App, подключение YouTrack, интервал опроса, секреты вебхуков, сопоставление пользователей |
| **Проект** | [источник задач и доска](tracker.md), репозитории, ветка интеграции, команда тестов, проект YouTrack, тег-триггер, сопоставление состояний, политика риска, ИИ-агенты |
| **Агенты** | разрешённые CLI, маршрутизация ролей (планировщик / исполнитель / ревьюер), аварийная остановка |
| **Сеть** | прокси, ожидаемый внешний IP, режим, политика DNS, allowlist |
| **Настройки → Telegram** | бот, Mini App |
| **Машины** → машина → **Лимиты и политика** | CI-бюджет, пауза под нагрузкой, расписание, `onBoot` (пороги регулятора — через API) |
