<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockup-dark.svg">
    <img src="docs/brand/lockup-light.svg" alt="Kindevai" width="320">
  </picture>
</p>

# Kindevai

**Коллективный интеллект. Индивидуальная забота.** Платформа автономной AI-разработки.

[English version](README.md) · [Сайт документации](https://tr1gl1de.github.io/kindevai/ru/)

Kindevai — self-hosted платформа, которая превращает задачи в изменения кода. Вы ставите задачу на собственной доске
или в YouTrack. Программы ИИ (Codex, Claude Code, ZCode) выполняют её на ваших машинах по вашим правилам согласования.
Проект находится в активной разработке.

## Демо

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/demo/overview-dark-ru.png">
  <img src="docs/demo/overview-light-ru.png" alt="Обзор Kindevai: завершённые задачи, влитые PR, часы агентов, машины и то, что ждёт решения">
</picture>

Остальные экраны и запись основного сценария — в [презентационном наборе](docs/demo/README.ru.md). `make demo`
показывает тот же тестовый набор данных вживую.

## Как это устроено

- **Control Plane** — один Go-процесс с SQLite и веб-интерфейсом (он же Telegram Mini App). Хватает сервера
  1 vCPU / 1 ГБ RAM; PostgreSQL и Redis не нужны.
- **Runner** — демон на Linux, WSL2 или macOS. Сам подключается к Control Plane и запускает программы ИИ в
  изолированных git worktree.

Слова: компьютер, на котором работают агенты, на экранах называется **машиной**, `ai-runner` на нём — **программой
Kindevai**, а Claude Code и Codex — **программами ИИ**. В командах и технических заметках «runner» и «раннер» значат
эту машину или программу; «раннер GitHub» — это раннер GitHub Actions.

## Требования

Go (версия в `go.mod`), Node.js 24+ и npm (только для сборки web UI), `make`.

## Быстрый старт

Одна команда для Linux, WSL2 или macOS (amd64, arm64). Она ставит последний релиз, проверив его SHA256 (и provenance
сборки, если выполнен вход в `gh`), и настраивает сервис systemd (на macOS — launchd для раннера, Control Plane там запускается вручную). Root не нужен; от root установка общесистемная.
Для обновления запустите её снова с `--upgrade` (см. [Обновление одной командой](docs/guide/installation.ru.md#обновление-одной-командой)).

```bash
# Control Plane на http://127.0.0.1:8080
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane

# Раннер: откройте «Машины → Добавить машину» и скопируйте команду (ваш адрес уже подставлен); она спросит
# одноразовый токен, показанный там же (ввод скрыт, токен не передаётся аргументом)
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com
```

Или Control Plane в Docker:

```bash
docker run -d --name kindevai --restart unless-stopped -p 127.0.0.1:8080:8080 -v kindevai-data:/data ghcr.io/tr1gl1de/kindevai:latest
docker exec kindevai ai-platform setup-token
```

Параметры (`--version`, `--no-service`, `--token-file`, …): `… | sh -s -- --help`. Установка раннера также проверяет
хост (git, nft, user namespaces, ядро) и печатает, что исправить. Если релизов ещё нет, скрипт сообщит об этом и
ничего не изменит.

Из исходников:

```bash
make build            # собирает web/dist/app, затем bin/ai-platform со встроенным UI
./bin/ai-platform serve   # http://127.0.0.1:8080
```

`ai-platform serve --addr 127.0.0.1:9000` меняет адрес. Бинарник, собранный без web UI, тоже запускается
и показывает страницу-заглушку.

Перед настоящей работой:

- Откройте Control Plane, введите setup-токен и пройдите пошаговую настройку.
- **Защитите `main`/`master` на GitHub** в каждом репозитории. Это обязательно:
  [как и зачем](docs/guide/installation.ru.md#3-защитите-mainmaster-на-github-обязательно).
- **Сохраните копию ключа шифрования** (`data/secrets/master.key`) отдельно от резервных копий. Без него ничего не
  расшифровать.

Для сервера с HTTPS следуйте разделу [Установка](docs/guide/installation.ru.md).

## Возможности

- Своя канбан-доска или задачи из YouTrack с обратной записью.
- План, код, ревью, pull request в `dev`, CI, merge. В `main` мержите только вы.
- Согласования, политика риска и два уровня самостоятельности на проект.
- Чат по всем проектам, по проекту и по задаче: спросите, что идёт, запустите или создайте задачу, получите отчёт по коду
  файлами. Команды через «/» (`/tasks`, `/waiting`, `/new`…), вложенные файлы и вставка скриншотов.
- Ваш собственный кодинг-агент по MCP работает с задачами, спрашивает чат проекта и забирает его файлы.
- Несколько машин, несколько репозиториев в проекте, подготовка сервера по SSH.
- Управляемые раннеры GitHub Actions на ваших серверах.
- Сетевые профили и прокси для программ ИИ.
- Машины находят уже установленные на них Go, Node.js и другие инструменты, а недостающий Go или Node.js ставят сами
  (только с официальных сайтов, с проверкой, без root), так что задача не ждёт вас. Это можно выключить.
- Passkeys, вход через Telegram, уведомления, журнал аудита.
- Резервные копии, восстановление, обновление одной командой с откатом.
- Веб-интерфейс на русском и английском, также как Telegram Mini App.

## Резервное копирование, восстановление и перенос

`ai-platform export` и `import` копируют и переносят установку. Ключ шифрования никогда не попадает в архив.
Команды для бинарника и Docker: [Резервное копирование и восстановление](docs/guide/backup.ru.md).

### Автоматическая копия перед миграциями

Перед тем как новый релиз применит миграции, Control Plane копирует базу в `<data-dir>/backups/`. Если обновление не
удалось, `install.sh` сам откатывает его (сервисы systemd; раннер под launchd на macOS только заменяется и
перезапускается). Как восстановить вручную:
[Автоматическая копия перед миграциями](docs/guide/installation.ru.md#автоматическая-копия-перед-миграциями).

## Документация

Руководства пользователя — на [сайте документации](https://tr1gl1de.github.io/kindevai/ru/) (исходники в
[`docs/site/`](docs/site/)). Полный справочник — здесь:

| Руководство | Что внутри |
|---|---|
| [Установка](docs/guide/installation.ru.md) | сервер, HTTPS, защита веток, GitHub App, YouTrack, Telegram, обновления, Docker Compose |
| [Доступ и первая настройка](docs/guide/access.ru.md) | каталог данных, первый запуск, вход, **восстановление доступа Owner**, проекты |
| [Задачи, чат и согласования](docs/guide/tasks.ru.md) | доска, чат оркестратора, политика риска, журнал аудита |
| [Раннеры](docs/guide/runners.ru.md) | добавление машин, подготовка по SSH, развёртывание раннеров GitHub |
| [Эксплуатация раннеров GitHub](docs/guide/github-runners.ru.md) | обновление, удаление, устранение неполадок |
| [Подключить агента (MCP)](docs/guide/mcp-connect.ru.md) | токен для Claude Code, Codex или другого MCP-клиента |
| [Демон раннера (`ai-runner`)](docs/guide/runner-daemon.ru.md) | регистрация, изоляция, рабочие копии, конвейер |
| [Интеграции](docs/guide/integrations.ru.md) | учётные данные, YouTrack, GitHub App |
| [Сетевые профили](docs/guide/network.ru.md) | прокси, VPN, проверка сети |
| [Резервное копирование и восстановление](docs/guide/backup.ru.md) | export, import, перенос |
| [Разработка](docs/guide/development.ru.md) | структура репозитория, цели `make`, демо-режим, бренд |
| [CI и релизы](docs/guide/ci-and-releases.ru.md) | проверки, release notes, обязательные настройки репозитория |

## Разработка

```bash
make help    # список целей
make dev     # запустить Control Plane на порту этого worktree
make demo    # тестовый набор данных
make test    # тесты Go + unit-тесты веба + тесты скриптов
make lint    # go vet + проверка типов TypeScript
make build   # веб-интерфейс + бинарник
```

Ветки создаются от `dev`, pull request — в `dev`. `main` — только для владельца. Подробнее:
[Разработка](docs/guide/development.ru.md).

## Бренд

Название пишется **Kindevai**. Файлы бренда — в [`docs/brand/`](docs/brand/), правила — в разделе
[Разработка](docs/guide/development.ru.md#бренд).

## Лицензия

См. [LICENSE](LICENSE).
