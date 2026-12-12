# Подключение раннеров

**Раннер** — машина, на которой на самом деле работают AI CLI. На ней запущен демон `ai-runner`, который держит
одно **исходящее** WebSocket-соединение (`wss://`) с Control Plane — без входящих портов и VPN.

```mermaid
sequenceDiagram
  autonumber
  actor O as Владелец
  participant CP as Control Plane
  participant R as Хост раннера
  O->>CP: Раннеры → Добавить раннер
  CP-->>O: команда установки + одноразовый токен (10 мин)
  O->>R: install.sh runner --server https://…
  R->>R: генерирует ключ Ed25519
  R->>CP: enroll(токен, публичный ключ)
  CP-->>O: раннер в статусе «ожидает»
  O->>R: ai-runner fingerprint
  O->>CP: сверяет SHA256:… и одобряет для проектов
  R->>CP: подключение (подпись challenge-response)
  CP-->>R: работа только по одобренным проектам
```

## Вариант 1: скопируйте команду из панели

Откройте **Раннеры → Добавить раннер**, скопируйте команду, выполните её на машине и вставьте одноразовый токен, когда
установщик попросит. Затем диалог покажет машину, её отпечаток и одобрение и сообщит, когда она выйдет на связь.

Команда уже заполнена: адрес — первый из `--public-url` (без него — адрес, по которому панель открыта в браузере), а
`--version` закрепляет релиз самого Control Plane. **Другая система или параметры** переключает её на системную службу
(`sudo`), macOS или [CI-нагрузки](#ci-workloads). Истёкший токен заменяется в том же диалоге.

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com
```

- Спрашивает одноразовый токен скрытым вводом (или `--token-file <файл 0600>`).
  Токен никогда не передаётся аргументом.
- Проверяет хост (git, `nft`, user namespaces, ядро) и подсказывает исправления.
- **От root**: системный сервис `kindevai-runner` со своим пользователем, данные в `/var/lib/kindevai-runner` и
  отдельный домашний каталог для CLI. **От пользователя**: пользовательский сервис systemd (WSL2 — CLI используют
  ваши логины) или агент launchd на macOS.
- Повторный запуск с `--upgrade` обновляет: регистрация сохраняется, файл сервиса объединяется (ваши флаги остаются,
  прежний файл — `<unit>.bak`), а раннер, который не поднялся, откатывается. С systemd раннер потом можно обновлять
  из панели — см. [Обновление раннеров](#update).

!!! warning "Адрес должен быть доступен с машины"
    Адрес loopback (`127.0.0.1`) подходит только раннеру на хосте самого Control Plane, а к любому другому хосту раннер
    по обычному HTTP не подключается. Для удалённых машин сначала [настройте HTTPS и `--public-url`](installation.md#start).

!!! tip "Чтобы пользовательский сервис работал после выхода из системы"
    `sudo loginctl enable-linger "$(id -un)"`

## Вариант 2: подготовить сервер по SSH { #ssh }

Инфраструктура → Серверы → **Добавить сервер по SSH** готовит сервер **Ubuntu или Debian** (x86_64/aarch64,
systemd, apt) без вашего входа на него. Нужен `--public-url`.

1. **Ключ хоста** — мастер показывает отпечаток `SHA256:` сервера; сверьте его с
   `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` на сервере и подтвердите.
2. **Вход** — root, пользователь с sudo без пароля или с паролем sudo; пароль или приватный ключ. Учётные данные
   живут **только в памяти задания**: не сохраняются, не логируются и не попадают в командную строку.
3. **Проверка и план** — проверка только на чтение (ОС, CPU, память, диск, Docker, cgroup v2, доступ к GitHub…).
   Шаги, меняющие систему (пакеты, Docker), помечены как опасные.
4. **Установка** — подтверждается step-up. Control Plane запускает там `install.sh runner --ci-workloads`; затем
   раннер появляется на странице «Раннеры» для обычной сверки отпечатка.

Подготовка никогда не трогает чужие контейнеры, firewall, настройки SSH или версию ОС и не перезагружает сервер.
Повторный запуск безопасен.

## Вариант 3: вручную

1. Скачайте `kindevai-runner_<version>_<os>_<arch>.tar.gz` и `SHA256SUMS` из GitHub Release:

    ```bash
    sha256sum --check --ignore-missing SHA256SUMS
    tar -xzf kindevai-runner_*_linux_amd64.tar.gz ai-runner && sudo install -m 0755 ai-runner /usr/local/bin/
    ```

2. Зарегистрируйте раннер командами из начала нужного файла сервиса: `deploy/runner/kindevai-runner.service`
   (systemd, свой пользователь), `kindevai-runner-user.service` (WSL2 / ваш пользователь) или
   `io.kindevai.runner.plist` (macOS).

    ```bash
    ai-runner enroll --server https://kindevai.example.com   # скрытый ввод токена
    ai-runner fingerprint                                    # сверьте перед одобрением
    ```

## Одобрите и залогиньте CLI

1. Сверьте `ai-runner fingerprint` с карточкой раннера и **одобрите его для конкретных проектов**. Потом можно
   поменять проекты, отключить/включить или отозвать раннер (отзыв окончателен).
2. Залогиньте CLI **там, где работает раннер, от пользователя раннера**:

    ```bash
    claude setup-token                               # на любой машине с браузером
    ai-runner cli-login claude                       # вставьте токен (скрытый ввод)
    printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key  # Codex: API-ключ
    ai-runner cli-login status                       # чем залогинен каждый CLI, срок токена
    ```

    Codex читает ключ только из конвейера; с аккаунтом ChatGPT используйте `ai-runner cli-login codex -- --device-auth`.
    Раннер сообщит результат примерно за 15 секунд (вход в связке ключей macOS — до 5 минут), перезапуск не нужен.

    Для системного сервиса укажите его каталог CLI: установщик печатает точную строку
    `sudo -u kindevai-runner ai-runner cli-login claude --cli-home …`.

    CLI, который установили, обновили или удалили позже, тоже не требует перезапуска: раннер заметит это примерно за минуту.

3. `ai-runner test-network` проверяет выход в сеть и доступность строгой песочницы.

### Служба не находит CLI { #cli-path }

Раннер использует только CLI из `PATH` своей **службы**. Служба не читает профиль вашей оболочки, поэтому CLI,
установленный через nvm, через npm в домашний каталог или в `~/.local/bin`, может работать в терминале и всё же быть
«не установлен» для раннера. Тогда каталог назван в логе раннера. Добавьте его службе (подставьте свои пути; строка заменяет весь `PATH`, поэтому оставьте системные каталоги):

```bash
systemctl --user edit kindevai-runner    # системная служба: sudo systemctl edit kindevai-runner
```

```ini
[Service]
Environment=PATH=%h/.local/bin:%h/.nvm/versions/node/v22.11.0/bin:/usr/local/bin:/usr/bin:/bin
```

```bash
systemctl --user restart kindevai-runner # перезапуск нужен только после этой правки
```

На macOS добавьте словарь `EnvironmentVariables` с `PATH` в `~/Library/LaunchAgents/io.kindevai.runner.plist`.

Системная служба Linux работает от `kindevai-runner` и не может прочитать CLI в вашем домашнем каталоге: установите его для
всей машины (`sudo npm install -g @openai/codex`). Добавляйте только каталоги, в которые можете писать лишь вы или root:
раннер запускает то, что там найдёт.

## Строгая сетевая песочница (Linux, WSL2)

Обход разрешений CLI (`--dangerously-skip-permissions` и подобные) разрешён **только** внутри песочницы. Нужны ядро
5.12+, `nft` и непривилегированные user namespaces. Ubuntu 24.04 их ограничивает:

```bash
echo 'kernel.apparmor_restrict_unprivileged_userns=0' | sudo tee /etc/sysctl.d/60-kindevai-userns.conf
sudo sysctl --system
```

Без неё (macOS или профиль не `strict`) CLI работает на хосте от пользователя раннера и спрашивает разрешения перед
действиями. Подробнее: [Модель безопасности](security.md#sandbox).

## CI-нагрузки (`--ci-workloads`) { #ci-workloads }

Linux-раннер с Docker может также держать **раннеры GitHub Actions** для ваших репозиториев:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sudo sh -s -- runner --ci-workloads --server https://kindevai.example.com
```

!!! warning "Эквивалент root"
    С `--ci-workloads` сервис раннера входит в группу `docker`, а это эквивалент root на этом хосте. ИИ-попытки там
    выполняются только в строгой песочнице, которая скрывает от них Docker.

На уже установленном раннере та же команда пишет правило polkit и добавляет настройки CI в файл сервиса — см.
[Обновление → включить CI-нагрузки](upgrading.md#ci-workloads). Всё остальное: [Раннеры GitHub Actions](github-runners.md).

## Обновление раннеров { #update }

Держите раннеры на релизе Control Plane. **Инфраструктура → Серверы** помечает старый агент меткой
**Агент устарел**; действие, которое он не поддерживает, отклоняется с `agent_update_required`.

=== "Из панели"

    **Обновить агент** на странице сервера или **Обновить устаревшие агенты (n)** в списке (владелец, подтверждение
    и step-up, аудит). Раннер скачивает релиз Control Plane с GitHub, сверяет SHA-256, подменяет бинарник и
    откатывается, если новый агент не переподключится за 2 минуты. Нужен раннер, установленный или обновлённый через
    `install.sh` на Linux с systemd — подробности в [Обновление → обновление агентов](upgrading.md#update-agent).

=== "На хосте"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
    # системный сервис: ... | sudo sh -s -- runner --upgrade   опции: --version X.Y.Z --dry-run --yes --verify-attestation
    ```

## Полезные флаги `ai-runner run`

| Флаг | Что делает |
|---|---|
| `--projects <id,…>` | принимать работу только по этим проектам (проверяет сам раннер) |
| `--max-parallel-steps N` | не больше N шагов одновременно |
| `--cli-home <dir>` | отдельный домашний каталог для логинов CLI, не ваш |
| `--measure-space` | отчёт о потребителях места для страницы «Хранилище» (раз в 6 ч) |
| `--usage-probe` | обновлять лимиты Claude Code запросом без расхода токенов |
| `--repo-seed owner/name=/abs/path` | заполнить первое зеркало большого репозитория из локальной копии |
| `--self-update=system\|user` | разрешить **Обновить агент** из панели (ставит `install.sh` с systemd; пустое значение выключает) |
| `--allow-terminal` | разрешить владельцу открыть shell на этом хосте из панели (по умолчанию выключено; **вне песочницы**) |
| `--ci-workloads`, `--allow-host-socket`, `--dind-image-repos` | раннеры GitHub Actions, см. [Раннеры GitHub Actions](github-runners.md) |

Полный список: [Справочник настроек](configuration.md#runner). Засыпающий ноутбук — не проблема: его попытки
становятся `UNKNOWN` и сверяются, когда он вернётся.
