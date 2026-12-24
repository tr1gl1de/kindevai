# Установка

[English version](installation.md) · [← README](../../README.ru.md)

Пошаговое развёртывание. Подробности по каждой части — в других руководствах: [доступ](access.ru.md), [раннеры](runners.ru.md),
[интеграции](integrations.ru.md), [сеть](network.ru.md), [резервные копии](backup.ru.md).

## 1. Выберите профиль поставки

| Профиль | Команда | Для чего |
|---|---|---|
| Compose + HTTPS (Caddy) | `DOMAIN=ai.example.com docker compose --profile https up -d` | **Сервер.** Единственный публичный профиль в MVP. |
| Compose, обычный HTTP | `docker compose up -d` | Только эта машина: `http://127.0.0.1:8080`. |
| Standalone, обычный HTTP | `ai-platform serve` | Только эта машина, без Docker. |
| Standalone HTTPS (встроенный TLS/ACME) | — | Не входит в MVP. Используйте профиль Compose HTTPS. |

Для публичного доступа, Telegram Mini App и **удалённых runners нужен HTTPS**. Обычный HTTP (и `ws://` для runners)
подходит только для браузера и runner на том же хосте. Не публикуйте порт обычного HTTP: Compose привязывает его
к `127.0.0.1`.

**Хост Control Plane:** достаточно Linux VPS с 1 vCPU и 1 ГБ RAM. Нужны Docker с Compose v2, DNS-имя, указывающее
на хост, и открытые порты 80/443 для сертификата ACME. Не запускайте там runners, AI CLI и другие тяжёлые сервисы:
агенты работают на runners. Замер под `--cpus=1 --memory=1g` (KIN-42): 8 runners выполнили 1000 mock-задач за 33 с,
Control Plane занял не больше 50 МиБ RAM и 67% vCPU (около 11 МиБ в простое). Mock-задачи не проходили путь pull
request, CI и merge и не писали в YouTrack (нет GitHub App); это добавляет несколько вызовов outbox на задачу.
Настоящая AI-задача идёт минуты, поэтому нагрузка гораздо ниже. Повторить замер можно через `scripts/measure-cp.sh`.

## 2. Запустите Control Plane

```bash
git clone --branch vX.Y.Z https://github.com/tr1gl1de/kindevai.git && cd kindevai   # релиз: compose.yml ему соответствует
export KINDEV_IMAGE_TAG=X.Y.Z                       # тот же релиз
export DOMAIN=ai.example.com KINDEV_PUBLIC_URL=https://ai.example.com
docker compose --profile https pull && docker compose --profile https up -d
docker compose exec cp ai-platform setup-token     # одноразовый токен настройки, действует 1 ч
```

Откройте `https://ai.example.com`, введите токен и создайте Owner (пароль от 12 символов). `KINDEV_PUBLIC_URL`
закрепляет origin, к которому подключаются runners, и используется в ссылках комментариев YouTrack. Сохраните обе
переменные в профиле shell или в unit systemd: каждой следующей команде `docker compose` нужны те же значения.
Сразу сделайте копию ключа шифрования. Он создаётся при первом запуске, и без него ничего не расшифровать (шаг 9).

### За обратным прокси (Caddy/nginx)

На сервере уже есть веб-сервер? Привяжите Control Plane к loopback, а HTTPS пусть отдаёт прокси:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --with-caddy kindevai.example.com
# другой прокси на том же хосте (nginx, Traefik, HAProxy):
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --listen 127.0.0.1:8080 --public-url https://kindevai.example.com --trusted-proxies 127.0.0.1/32,::1/128
```

`--with-caddy` добавляет `conf.d/kindevai.caddy`, если ваш Caddyfile импортирует `conf.d/*`, иначе печатает блок сайта;
существующие файлы не меняет и Caddy не перезагружает. Готовые конфиги: `deploy/caddy/kindevai.caddy`,
`deploy/nginx/kindevai.conf` и `compose.yml --profile https` с `deploy/Caddyfile` (Docker Compose с Caddy).
Любой другой прокси должен пропускать WebSocket upgrade на `/runner/connect` с таймаутом чтения заметно больше 30 с,
сохранять `Host`, принимать тела до 64 МиБ (вложения: 20 МиБ на файл, 50 МиБ на сообщение) и ставить
`X-Forwarded-For`/`-Proto`.

**Заголовки X-Forwarded-\* по умолчанию игнорируются.** Только адреса из `--trusted-proxies` (`KINDEV_TRUSTED_PROXIES`)
могут задать адрес клиента (лимиты, аудит) и `https` (подключения раннеров, cookie); без этого удалённые раннеры
отклоняются. Указывайте только прокси: любой адрес из этих диапазонов может выдать себя за любого клиента. Прокси на
хосте перед Docker-контейнером виден как шлюз bridge-сети: проверьте `docker network inspect bridge` (обычно `172.17.0.1/32`).
Cookie сессии получают `Secure` за доверенным прокси или когда `--public-url` — этот https-адрес.
**При обновлении:** если за прокси не задано ни то, ни другое, задайте их, иначе cookie потеряют `Secure`, а вход в
Mini App внутри Telegram Web перестанет работать.

## 3. Защитите `main`/`master` на GitHub (обязательно)

> **Обязательно в любой установке.** В каждом репозитории, с которым работает платформа, ruleset или branch
> protection GitHub должны запрещать прямой push в `main`/`master` и merge в них. Обходить их можете только вы.

Почему платформа не справится с этим сама:

- Runner получает короткоживущий installation token GitHub App с правом **Contents: write** на репозиторий, в котором
  работает. GitHub ограничивает такой токен репозиторием, а не веткой, поэтому runner или агент, у которого токен
  утёк, может сделать push в любую ветку, включая `main`.
- Merge API GitHub (`PUT /repos/{owner}/{repo}/pulls/{n}/merge`) принимает только номер pull request и не фиксирует
  базовую ветку. Если между проверкой платформы и merge кто-то перенаправит pull request на `main`, merge попадёт
  в `main`.
- Платформа отказывает в коде любой записи в `main`/`master` (main/master guard; integration branch никогда не бывает
  `main`/`master`), runner тоже не делает туда push. Эти проверки защищают запросы самой платформы, но утёкший
  токен может остановить только GitHub.

Настройка каждого репозитория (**Settings → Rules → Rulesets → New branch ruleset**):

1. Целевые ветки: `main` и `master` (добавьте «Include default branch», если ветка по умолчанию — одна из них).
   Enforcement status: **Active**.
2. Правила: **Restrict updates**, **Restrict deletions**, **Block force pushes** и **Require a pull request before
   merging**.
3. Bypass list: только вы (или роль администратора репозитория). **GitHub App туда не добавляйте никогда.** С
   «Restrict updates» любое изменение ветки, включая merge pull request, доступно только вам.
4. Если вы выпускаете релизы из своего форка этого репозитория, настройте environment `production`, как описано в
   [CI и релизы](ci-and-releases.ru.md#ci-и-релизы).

**В приватном репозитории на тарифе Free нет ни rulesets, ни branch protection**: там GitHub даёт их только на платном
тарифе (Pro, Team). Тогда на стороне GitHub ничто не остановит push в `main`/`master`, кто бы его ни отправил. Kindevai
работает как обычно, сам туда по-прежнему не пишет и показывает, что репозиторий не защищён. Варианты: платный тариф
GitHub, публичный репозиторий или принять этот риск.

Вместо ruleset подойдёт и классическая branch protection для `main`/`master` (обязательный pull request, push только
для вас, без обхода), если она есть на тарифе. После **Refresh** на странице Integrations у репозитория не должно остаться
предупреждения «main/master не защищены».

## 4. Подключите GitHub (GitHub App)

Короткий путь: панель → **Настройки → Интеграции → Подключить GitHub**, подтвердите на GitHub, **Установить приложение** и
продолжайте с шага 10 ([GitHub App](integrations.ru.md#github-app)). Вручную:

1. В аккаунте или организации, которой принадлежат репозитории: **Settings → Developer settings → GitHub Apps → New
   GitHub App**. Заполните **GitHub App name** (любое свободное имя) и **Homepage URL** (адрес вашей панели).
2. Вебхук: **Active**, URL `https://ai.example.com/api/webhooks/github` и случайный секрет вебхука от 16 символов.
   Сохраните секрет: он понадобится в шаге 9.
3. Права на репозиторий: только из раздела [GitHub App](integrations.ru.md#github-app) (Contents и Pull requests на чтение и запись,
   Checks, Commit statuses и Metadata на чтение; Administration на чтение и запись — только для раннеров GitHub Actions; **без** Workflows).
4. Подпишите App на события **Push**, **Pull request**, **Check suite** и **Check run**.
5. Оставьте **Only on this account** и нажмите **Create GitHub App**.
6. Создайте **закрытый ключ** (private key): в настройках App
   ([github.com/settings/apps](https://github.com/settings/apps) → **Edit**; у организации — её **Settings → Developer
   settings → GitHub Apps**) откройте **Credentials → Key pairs** (не **Client secrets** — эта вкладка открывается первой)
   и нажмите **New key**. GitHub скачает файл `.pem`; client secret вместо него не подойдёт. В старом меню (и в старых
   версиях GitHub Enterprise Server) это кнопка **Generate a private key** внизу страницы **General**.
7. Скопируйте **App ID** со страницы **General** приложения (не Client ID).
8. Установите App (**Install App** в меню приложения) **только на репозитории**, с которыми работает платформа.
9. Панель → **Настройки → Интеграции**: введите App ID, закрытый ключ и секрет вебхука и нажмите **Сохранить приложение GitHub**. Подключение проверяется сразу: должен появиться ответ «Вход выполнен как …» (**Проверить приложение** проверяет ещё раз). Оба секрета попадают в зашифрованное хранилище и
   доступны только на запись.
10. В каждом проекте зарегистрируйте репозитории как `owner/name`. Integration branch — `dev`, она должна
    существовать и никогда не бывает `main`/`master`. Укажите тестовую команду (например, `make test`). В репозитории
    нужен CI, который публикует **check runs** на pull requests (GitHub Actions публикует) или commit statuses (они читаются
    только там, где нет check runs, KIN-436). Репозиторий совсем без CI мержится через 3 минуты, если самостоятельность проекта не требует CI; иначе
    через 30 минут задача становится BLOCKED (причина `ci`).
    Нажмите **Обновить**: App должен отображаться как установленный.

## 5. Подключите YouTrack

1. Создайте для платформы отдельного пользователя YouTrack и постоянный токен для него. Пользователю нужно читать
   задачи и статьи Knowledge Base, комментировать, применять команды (смена состояния) и, если нужна запись в KB,
   изменять статьи.
2. **Настройки → Интеграции** → **YouTrack** → **Настроить**: введите базовый URL и токен, затем **Проверить
   подключение**.
3. В каждом проекте на вкладке **Трекер** свяжите проект YouTrack по short name и выберите тег запуска (`kindevai`). Сопоставьте
   пользователей платформы с их логинами YouTrack: задачу запускает только учётная запись того, кто поставил тег.
   При желании сопоставьте состояния задач с состояниями YouTrack
   (`PUT /api/projects/{id}/integrations/youtrack/states`) и настройте webhook. Polling работает и без него.

## 6. Telegram (необязательно)

1. Создайте бота через [@BotFather](https://t.me/BotFather) (`/newbot`) и сохраните его токен.
2. Создайте Mini App командой `/newapp` с HTTPS-адресом сайта, `https://ai.example.com/`. Telegram принимает
   только HTTPS.
3. **Settings → Telegram** (`/settings/telegram`, Owner): введите username бота, short name Mini App и токен бота.
   Токен хранится зашифрованным.
4. Каждый пользователь сам привязывает свой Telegram на странице **Account** (одноразовая ссылка и 6-значный код).
   Алерты приходят привязанным пользователям в Telegram.
   **Вход через Telegram на сайте:** в BotFather выполните `/setdomain` → ваш бот → публичный домен первого
   origin из `--public-url` (например, `ai.example.com`). Кнопка на странице входа появляется, только если задан
   токен бота и `--public-url` — HTTPS. Так могут войти только учётные записи с уже привязанным Telegram; на странице
   **Account** вошедший пользователь может также привязать Telegram через этот вход и свой пароль.
5. По желанию оформите бота в стиле Kindevai (аватар, имя, описания, фото Mini App): см.
   [docs/brand/telegram](../brand/telegram/README.ru.md).

## 7. Добавьте runner

**Хост runner:** Linux x86_64/aarch64, WSL2 с systemd или macOS arm64/x86_64. Нужны `git` и AI CLI (`claude`, `codex`)
в PATH и минимум 2 ГиБ свободного места на каждый workspace. **Строгий контроль исходящего трафика** (песочница, без которой CLI не получает
обход разрешений) работает только на Linux/WSL2 и требует ядро 5.12+, `nft` и непривилегированные user namespaces.
Ubuntu 24.04 их ограничивает, поэтому разрешите их постоянно:

```bash
echo 'kernel.apparmor_restrict_unprivileged_userns=0' | sudo tee /etc/sysctl.d/60-kindevai-userns.conf
sudo sysctl --system
```

1. Скачайте `kindevai-runner_<version>_<os>_<arch>.tar.gz` и `SHA256SUMS` из одного GitHub Release, проверьте и
   установите:
   ```bash
   sha256sum --check --ignore-missing SHA256SUMS
   tar -xzf kindevai-runner_*_linux_amd64.tar.gz ai-runner && sudo install -m 0755 ai-runner /usr/local/bin/
   ```
2. **Машины → Добавить машину** показывает одноразовый токен (действует 10 минут). Зарегистрируйте раннер командами из
   начала `deploy/runner/kindevai-runner.service` (systemd, отдельный пользователь), `kindevai-runner-user.service`
   (WSL2 или ваш пользователь) или `io.kindevai.runner.plist` (macOS). Токен читается из скрытого ввода или файла
   0600, никогда из командной строки.
3. Сравните `ai-runner fingerprint` с карточкой runner и одобрите его для нужных проектов. Если ИИ-CLI должны
   запускаться только с подтверждённого внешнего IPv4, включите там эту проверку (необязательно).
4. Залогиньте CLI там, где работает runner, от пользователя runner. Учётные данные остаются на этом хосте:
   ```bash
   claude setup-token                               # на любой машине с браузером
   ai-runner cli-login claude                       # вставьте токен (скрытый ввод)
   printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key  # Codex: API-ключ
   ai-runner cli-login status
   ```
5. `ai-runner test-network` проверяет выход в сеть и доступность strict egress. Запускайте сервис с
   `ai-runner run --measure-space`, если страница Storage должна показывать, что занимает место на runner.

Удалённые runners подключаются только по `wss://` (профиль HTTPS). Машина WSL2 или ноутбук, который засыпает, — это
нормально: их попытки становятся `UNKNOWN` и сверяются, когда машина вернётся. Обновляйте Control Plane и runners
вместе, до одного релиза.

## 8. Сетевые профили и прокси (необязательно)

Страница **Network** (Owner): создайте профиль с upstream-прокси, ожидаемым выходным IP и allowlist и назначьте его
установке, runner, проекту или CLI. Профиль `strict` запускает CLI в песочнице, которая через прокси достаёт только
до allowlist. Для Claude Code там нужен `api.anthropic.com`, плюс ваши хосты GitHub и YouTrack. **Проверка сети**
проверяет профиль с runner, прежде чем на него полагаться.

## 9. Резервные копии и обновления

Единственная автоматическая копия — копия перед миграциями (см. ниже). Один раз скопируйте ключ шифрования и храните
его отдельно от архивов (он не меняется), затем регулярно делайте export. Export работает, пока Control Plane обслуживает запросы:

```bash
docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key  # один раз
f=backup-$(date +%F).tar.gz
docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
docker compose cp cp:/data/$f .
docker run --rm -v kindevai_data:/data busybox rm /data/$f   # в образе нет shell: удалите копию из volume
```

Для переноса или восстановления следуйте разделу
[Резервное копирование, восстановление и перенос](backup.ru.md#резервное-копирование-восстановление-и-перенос) и никогда не
запускайте два Control Plane на одних данных. Для обновления сначала сделайте export, затем задайте новый
`KINDEV_IMAGE_TAG` и выполните `docker compose --profile https pull && docker compose --profile https up -d`.
Миграции применяются при запуске. Затем обновите runners.

### Обновление одной командой

Тот же `install.sh` обновляет существующую установку на месте. Он находит её (бинарник, файл сервиса и каталог
данных, указанный в нём) и без `--upgrade`. С `--upgrade` он отказывается работать, если ничего не установлено:

```bash
# Control Plane (установка бинарником), затем каждая машина раннера; --version X.Y.Z закрепляет релиз
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
# системные сервисы — от root: ... | sudo sh -s -- runner --upgrade
# сначала посмотреть, что изменится, или запустить без вопроса (автоматизация):
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --dry-run
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --yes
```

Что происходит:

1. Установщик показывает `текущая -> целевая` (последний релиз или `--version`). Если версии совпадают, бинарник не
   меняется; файл сервиса раннера всё равно приводится в актуальное состояние (раннер перезапускается и проверяется,
   только если файл изменился). Неработающий сервис (раньше установленный без `--server` или с `--no-service`, только
   что зарегистрированный или остановленный) запускается — это касается обоих компонентов; «Nothing to do» означает, что
   он уже работает.
2. Он скачивает релиз по HTTPS и сверяет SHA-256 с `SHA256SUMS` релиза. Если выполнен вход в `gh` и он умеет
   `gh attestation verify` (пакет Ubuntu слишком старый; обновите с https://cli.github.com), проверяется и
   provenance сборки (`--verify-attestation` делает эту проверку обязательной). Новый бинарник должен запуститься
   (`version`), прежде чем что-то будет заменено.
3. В терминале установщик спрашивает подтверждение; `--yes` пропускает вопрос, а без терминала вопроса нет. Затем он
   сохраняет старый бинарник как `<бинарник>.prev` и ставит новый переименованием.
4. **Раннер**: файл сервиса объединяется, а не остаётся как есть. Собственные настройки Kindevai берутся из нового
   релиза (`Restart`, `TimeoutStopSec`, `KillMode`, параметры защиты, настройки CI; ваши `SupplementaryGroups` остаются рядом с
   `docker`). Всё ваше сохраняется: все флаги
   строки `ExecStart` (`--max-parallel-steps`, `--allow-terminal`, `--ci-workloads`, …), переменные `Environment=`
   (прокси, домашний каталог CLI), `User=` и любые другие параметры и секции. Комментарии берутся из шаблона.
   Предыдущий файл сохраняется как `<unit>.bak`. Если ничего не изменилось, файл не трогается.
5. Сервис перезапускается и проверяется. **Control Plane**: `/api/health` должен ответить за 30 с; перед миграциями
   Control Plane сам делает [копию базы](#автоматическая-копия-перед-миграциями). **Раннер**: сервис должен оставаться
   активным без автоматических перезапусков 15 с.
6. **При сбое откат выполняется сам** (сервисы systemd; раннер под launchd на macOS только заменяется и
   перезапускается, а установка без сервиса просто получает новый бинарник): возвращаются прежний бинарник (и прежний файл сервиса раннера), и сервис
   перезапускается. Если после этого прежний Control Plane отказывается работать с базой, которую новый уже
   мигрировал, установщик выводит последнюю копию перед миграциями и команды для её восстановления.

**Из панели.** После обновления Control Plane раннеры, установленные этим `install.sh`, можно обновить на странице
**Машины** действием **Обновить программу** (см. [Версия раннера и проверка команд](runners.ru.md#раннеры)): та же проверка SHA-256 и
откат, их выполняет на сервере `kindevai-runner-update.service`. Установщик добавляет этот сервис, флаг
`--self-update` в сервис раннера и, для системной установки, правило polkit, которое разрешает раннеру запускать только
этот сервис. Чтобы отказаться, укажите `--self-update=` (пустое значение) в строке `ExecStart` раннера; объединение его
сохранит (удалённый флаг вернулся бы из шаблона). Обоим правилам polkit (этому и правилу для CI slices) нужен
**polkit 0.106 или новее**: на Ubuntu 22.04 и Debian 11 (polkit 0.105) установщик предупреждает, не пишет правило и не
добавляет `--self-update` системному сервису — такие раннеры обновляйте через `install.sh runner --upgrade`; для
CI-нагрузок под пользователем `kindevai-runner` нужна более новая система (например, Ubuntu 24.04 или Debian 12).

**Docker Compose.** Обновление — это смена тега. Перед миграциями Control Plane сам делает копию базы; export
дополнительно всё равно полезен:

```bash
docker compose exec cp ai-platform export --data-dir /data --out /data/pre-upgrade.tar.gz --without-key  # по желанию
sed -i 's/^KINDEV_IMAGE_TAG=.*/KINDEV_IMAGE_TAG=X.Y.Z/' .env       # или export KINDEV_IMAGE_TAG=X.Y.Z
docker compose --profile https pull && docker compose --profile https up -d
docker compose logs cp | grep -E 'backed up before applying migrations|control plane listening'
```

Для отката верните прежний тег. Если новый релиз уже мигрировал базу, сначала восстановите копию перед миграциями
(ниже). Затем обновите раннеры через `install.sh runner --upgrade`.

### Автоматическая копия перед миграциями

Миграции только прямые и применяются при запуске нового Control Plane. Перед применением ожидающих миграций к
существующей базе он записывает согласованную копию (SQLite `VACUUM INTO`) в `<data-dir>/backups/` с именем
`pre-migration-<время UTC>-v<from>-to-v<to>.db` (права 0600) и пишет в лог `database backed up before applying
migrations path=…`. Если схема уже актуальна, ничего не записывается. Хранятся 3 последние копии
(`ai-platform serve --pre-migration-backups N` или `KINDEV_PRE_MIGRATION_BACKUPS=N`; `0` отключает их с
предупреждением в логе); другие файлы в каталоге не трогаются. **Если копию сделать не удалось, миграции не
применяются и Control Plane не запускается** — освободите место или исправьте права каталога и запустите снова.
Секреты в копии зашифрованы ключом установки, которого в ней нет: восстанавливайте её в ту же установку.

Откат обновления с её помощью (пути для Docker; для установки бинарником — каталог данных, например
`/var/lib/kindevai`):

1. Остановите Control Plane: `docker compose stop cp` (или `systemctl stop kindevai`).
2. Замените базу копией и удалите старые WAL-файлы (в образе нет shell):
   ```bash
   b=pre-migration-20261211T170405Z-v0061-to-v0062.db   # выберите копию: ls каталога backups
   docker run --rm -v kindevai_data:/data busybox sh -c \
     "cp -p /data/backups/$b /data/db/platform.db && rm -f /data/db/platform.db-wal /data/db/platform.db-shm"
   ```
3. Запустите **предыдущий релиз** (его `KINDEV_IMAGE_TAG` или бинарник). Если вместо этого снова запустить новый
   релиз, он ещё раз сделает копию и применит миграции к восстановленной базе.

### Обновление существующей установки

Релиз с управлением раннерами GitHub Actions (KIN-206). Для установок, которые его не используют, ничего не меняется:
новые таблицы остаются пустыми, раннеры без `--ci-workloads` работают как раньше.

1. **Резервная копия**: `ai-platform export`, как выше. Миграции только добавляют:

   | Миграция | Что добавляет |
   |---|---|
   | `0057_node_metrics` | `node_metrics_latest` — последний снимок метрик раннера |
   | `0058_provisioning` | `ssh_known_hosts`, `provisioning_jobs` (без учётных данных и токенов) |
   | `0059_ghrunners` | `ghrunner_nodes`, `ghrunner_repos`, `ghrunners`, `ghrunner_decisions` (30 дней) |
   | `0060_ghrunner_critical_apps` | столбцы `critical_apps*`, `foreign_containers`, `foreign_at` в `ghrunner_nodes` |
   | `0061_ghrunner_schedules` | столбцы `schedule`, `on_boot` в `ghrunner_nodes`, `schedule` в `ghrunners` |

   Существующие таблицы и столбцы не меняются; миграции выполняются при запуске нового Control Plane.
2. **Обновите Control Plane** (новый `KINDEV_IMAGE_TAG`, `pull`, `up -d`), затем **раннеры** до того же релиза:
   запустите `install.sh runner --upgrade` на каждой машине (он обновит бинарник, сохранит регистрацию и объединит unit-файл).
   Старые раннеры работают с новым Control Plane, только без метрик и CI-нагрузок.
3. **Приложение GitHub** (только для раннеров GitHub): добавьте право репозитория **Administration: Read and write**
   (**Permissions & events**) и
   одобрите его в каждой установке. До этого текущая интеграция работает как прежде; отказывается только регистрация
   раннеров.
4. **Включение CI-нагрузок на сервере**: серверы, добавленные через **Добавить машину по SSH**, получают его
   автоматически. На существующем раннере выполните от root `install.sh runner --ci-workloads` — он запишет правило
   polkit `/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules` (пользователю `kindevai-runner` разрешены только
   `set-property`, `start` и `stop` unit-ов `kindevai-ghr*.slice`) и добавит эти параметры в существующий unit-файл,
   сохранив ваши флаги (релизы до KIN-234 оставляли файл как есть; там добавьте их вручную:
   `systemctl edit --full kindevai-runner`):
   ```ini
   [Unit]
   After=network-online.target docker.service
   [Service]
   ExecStart=/usr/local/bin/ai-runner run --data-dir /var/lib/kindevai-runner --ci-workloads
   SupplementaryGroups=docker
   Restart=always
   TimeoutStopSec=90s
   Environment=KINDEV_RUNNER_SHUTDOWN_GRACE=60s
   ```
   Установщик сам перезагрузит и перезапустит сервис. Без двух последних строк агент при выключении
   останавливает раннеры за 25 с. Требования: Linux с Docker и группой `docker`, systemd и работающая строгая песочница
   egress — на таком сервере ИИ-попытки идут только в строгой песочнице (попытка с нестрогим сетевым профилем
   отклоняется), потому что пользователь раннера имеет доступ к Docker.
5. **Проверка**: на странице «Машины» видны живые метрики сервера, а форма развёртывания раннеров GitHub его
   предлагает.

**Откат.** Старый `ai-platform` отказывается работать с базой, которую мигрировал более новый (`database schema is
newer`), поэтому откат — восстановление export из шага 1 со старым образом (управляемые раннеры, созданные после
этого, Control Plane забудет: сначала удалите их в GitHub, а их контейнеры и тома `kindevai-ghr-*` — на сервере).
Чтобы выключить CI-нагрузки на сервере, удалите его раннеры, уберите `--ci-workloads` из `ExecStart` и перезапустите
сервис; правило polkit можно оставить или удалить.

## 10. Подключите первый раннер GitHub (необязательно)

1. GitHub App: Administration: Read and write, одобрено на установке **закрытого** репозитория
   ([GitHub App](integrations.ru.md#github-app)).
2. **Машины → Добавить машину → Подключить по SSH**: адрес, сверка и доверие ключу хоста, вход (root или
   пользователь с sudo; пароль или ключ), проверки и план, подтверждение со step-up. Затем сверьте fingerprint нового
   раннера на странице Runners и одобрите его.
3. При необходимости Машины → машина → Лимиты и политика: CI-бюджет, пауза под нагрузкой, расписание.
4. Инфраструктура → Раннеры GitHub → **Развернуть раннеры**: сервер, репозиторий, количество, CPU и память (режим
   Docker по умолчанию `dind`). Дождитесь, пока ход развёртывания покажет раннер зарегистрированным в GitHub (Settings →
   Actions → Runners).
5. Добавьте workflow из раздела [Раннеры](runners.ru.md#раннеры) с `runs-on: [self-hosted, kindevai]` и сделайте push.

## Чек-лист

- [ ] Профиль Compose HTTPS с настоящим `DOMAIN`, задан `KINDEV_PUBLIC_URL`, порт обычного HTTP не публичный.
- [ ] Ключ шифрования скопирован и хранится отдельно от резервных копий.
- [ ] **Rulesets или branch protection на `main`/`master` в каждом репозитории**, обход только у вас, App в списке
      нет. Страница Integrations не показывает предупреждения о защите.
- [ ] GitHub App с минимальными правами, установлен только на репозитории платформы. Ветка `dev` есть, CI запускается
      на pull requests.
- [ ] Пользователь интеграции YouTrack с постоянным токеном, проекты связаны, пользователи сопоставлены.
- [ ] Runners проверены по fingerprint, одобрены для конкретных проектов, CLI залогинены, `ai-runner test-network`
      проходит.
- [ ] Раннеры GitHub (если используются): право App Administration одобрено на установке, CI-серверы с
      `--ci-workloads` и строгой песочницей, раннеры только для доверенных закрытых репозиториев в `dind` или `isolated`.
- [ ] Регулярный `ai-platform export`.

## Docker Compose

```bash
docker compose up -d                                        # один контейнер, http://127.0.0.1:8080
DOMAIN=ai.example.com docker compose --profile https up -d  # + Caddy с автоматическим HTTPS на 80/443
docker compose exec cp ai-platform setup-token        # setup token для первой настройки
```

`.env` не нужен. HTTP-порт публикуется только на loopback хоста; публичный доступ — через профиль `https`
(DNS для `DOMAIN` должен указывать на хост). Данные и ключ шифрования лежат в volume `data` — сохраняйте его
целиком. Образ distroless, работает от непривилегированного пользователя с read-only корневой ФС и встроенной
проверкой здоровья (`ai-platform health`).
За Caddy ограничения частоты по клиенту используют `X-Forwarded-For` только от сети compose
(`KINDEV_TRUSTED_PROXIES`, по умолчанию `172.29.240.0/24`; при конфликте задайте `KINDEV_SUBNET`). Базовые образы
закреплены по digest. Без `DOMAIN` профиль https отдаёт `https://localhost` с внутренним CA Caddy.
