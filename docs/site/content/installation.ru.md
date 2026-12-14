# Установка

Продакшен: Control Plane на небольшом сервере за HTTPS, раннеры — на других машинах.

## Требования

| Компонент | Что нужно |
|---|---|
| **Хост Control Plane** | Linux VPS, **1 vCPU / 1 ГБ RAM** достаточно. Docker с Compose v2 (или установщик), DNS-имя, указывающее на сервер, открытые порты 80/443 для сертификата ACME. Раннеры и AI CLI здесь не запускайте. |
| **Хост раннера** | Linux x86_64/aarch64, WSL2 с systemd или macOS arm64/x86_64. `git`, AI CLI (`claude`, `codex`) в `PATH`, минимум 2 ГиБ свободного места на рабочую копию. Строгая сетевая песочница: Linux/WSL2, ядро 5.12+, `nft`, непривилегированные user namespaces. |
| **GitHub** | Ваш GitHub App (минимальные права), ветка `dev`, CI, который сообщает check runs на пул-реквестах. |
| **YouTrack** *(необязательно)* | Отдельный пользователь с постоянным токеном. |
| **Telegram** *(необязательно)* | Бот от @BotFather; нужен HTTPS. |

!!! success "Измеренное потребление"
    Под `--cpus=1 --memory=1g`, с 8 раннерами и 1000 mock-задач за 33 с, Control Plane занял максимум 50 МиБ RAM и
    67% vCPU (около 11 МиБ в простое). Настоящие ИИ-задачи идут минутами, так что нагрузка намного ниже.

## Выберите вариант поставки

| Вариант | Команда | Для чего |
|---|---|---|
| **Compose + HTTPS (Caddy)** | `DOMAIN=ai.example.com docker compose --profile https up -d` | **Сервер.** Рекомендуется. |
| Установщик за вашим прокси | `install.sh control-plane --with-caddy …` / `--listen … --public-url …` | Сервер, где уже работает Caddy или nginx. |
| Compose, обычный HTTP | `docker compose up -d` | Только эта машина: `http://127.0.0.1:8080`. |
| Отдельный бинарник, HTTP | `ai-platform serve` | Только эта машина, без Docker. |

!!! danger "Удалённому доступу нужен HTTPS"
    Публичному доступу, Telegram Mini App и **удалённым раннерам** нужен HTTPS. Обычный HTTP (и `ws://` для
    раннеров) — только для браузера и раннера на той же машине. Никогда не публикуйте HTTP-порт — Compose
    привязывает его к `127.0.0.1`.

## Запустите Control Plane { #start }

=== "Docker Compose + HTTPS"

    ```bash
    git clone --branch vX.Y.Z https://github.com/tr1gl1de/kindevai.git && cd kindevai   # релиз: compose.yml ему соответствует
    export KINDEV_IMAGE_TAG=X.Y.Z                       # тот же релиз
    export DOMAIN=ai.example.com KINDEV_PUBLIC_URL=https://ai.example.com
    docker compose --profile https pull && docker compose --profile https up -d
    docker compose exec cp ai-platform setup-token     # одноразовый токен настройки, действует 1 ч
    ```

    Caddy получает сертификат автоматически. Держите `DOMAIN`, `KINDEV_PUBLIC_URL` и `KINDEV_IMAGE_TAG` в профиле
    shell или в systemd-юните: каждой следующей команде `docker compose` нужны те же значения. `.env` не нужен. Образ
    distroless, работает от непривилегированного пользователя с read-only корнем и встроенной проверкой здоровья
    (`ai-platform health`).

=== "Установщик + Caddy на хосте"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --with-caddy kindevai.example.com
    ```

    Привязывает Control Plane к loopback, задаёт `--public-url https://kindevai.example.com` и доверяет локальному
    Caddy. Добавляет `conf.d/kindevai.caddy`, если ваш Caddyfile импортирует `conf.d/*`, иначе печатает блок сайта.
    Существующие файлы не меняет и Caddy не перезагружает (`sudo systemctl reload caddy` — за вами).

=== "Установщик + nginx / Traefik / HAProxy"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane \
      --listen 127.0.0.1:8080 --public-url https://kindevai.example.com --trusted-proxies 127.0.0.1/32,::1/128
    ```

    Готовый сайт для nginx — `deploy/nginx/kindevai.conf` (Caddy: `deploy/caddy/kindevai.caddy`).

Откройте `https://ai.example.com`, введите токен настройки и создайте владельца (пароль от 12 символов).
`KINDEV_PUBLIC_URL` фиксирует адрес, к которому могут подключаться раннеры, и используется в ссылках в YouTrack и
Telegram.

??? info "Параметры установщика"
    | Параметр | Значение |
    |---|---|
    | `--version vX.Y.Z` | поставить этот релиз (по умолчанию — последний) |
    | `--bin-dir DIR` | по умолчанию `/usr/local/bin` от root, иначе `~/.local/bin` |
    | `--data-dir DIR` | по умолчанию `/var/lib/<name>` от root, иначе `~/.local/share/<name>` |
    | `--no-service` | только бинарник |
    | `--verify-attestation` | ошибка, если `gh attestation verify` не подтвердил происхождение сборки |
    | `--listen ADDR:PORT` | control-plane: по умолчанию `127.0.0.1:8080` |
    | `--public-url URL` | control-plane: `https://`-адрес для пользователей и раннеров |
    | `--trusted-proxies CIDRS` | control-plane: прокси, чьим заголовкам `X-Forwarded-*` верим |
    | `--with-caddy DOMAIN` | control-plane: за Caddy на этом хосте |
    | `--upgrade` | обновить существующую установку на месте; ошибка, если её нет |
    | `--dry-run` | скачать и проверить, показать план; ничего не менять |
    | `--yes`, `-y` | не спрашивать перед обновлением |

    От root сервис работает от своего системного пользователя (`kindevai`), иначе — как пользовательский сервис
    systemd. Для обновления запустите ту же команду (или с `--upgrade`): проверка здоровья и автоматический откат,
    файл сервиса Control Plane остаётся как есть — см. [Обновление](upgrading.md#upgrade). `… | sh -s -- --help`
    покажет все параметры.

### За обратным прокси { #reverse-proxy }

Любой прокси должен пропускать WebSocket-апгрейд `/runner/connect` с таймаутом чтения заметно больше 30 с, сохранять
`Host`, разрешать тела запросов до 64 МиБ и выставлять `X-Forwarded-For` / `X-Forwarded-Proto`.

!!! warning "Заголовки X-Forwarded по умолчанию игнорируются"
    Только адреса из `--trusted-proxies` (`KINDEV_TRUSTED_PROXIES`) могут задавать адрес клиента (лимиты, аудит) и
    `https` (подключения раннеров, cookies); без этого **удалённые раннеры отклоняются**. Указывайте только прокси.
    Прокси на хосте перед Docker-контейнером виден как шлюз bridge-сети (проверьте `docker network inspect bridge`,
    обычно `172.17.0.1/32`).

## Защитите `main`/`master` на GitHub { #protect-main }

!!! danger "Обязательно для любой установки"
    Для каждого репозитория, в котором работает платформа, **ruleset** (или классическая защита веток) должен
    запрещать прямые push и слияния в `main`/`master`. Обходить его можете только вы. **Никогда не добавляйте
    GitHub App в список обхода.**

Платформа отказывает в любой записи в `main`/`master` в коде, но раннер получает короткоживущий токен с
*Contents: write*, который GitHub ограничивает репозиторием, а не веткой, — остановить утёкший токен может только
GitHub.

**Settings → Rules → Rulesets → New branch ruleset**:

1. Целевые ветки `main` и `master`; enforcement **Active**.
2. Правила: **Restrict updates**, **Restrict deletions**, **Block force pushes**, **Require a pull request before merging**.
3. Bypass list: только вы (или роль администратора репозитория).

После **Обновить** на странице «Интеграции» у репозитория не должно остаться предупреждения о незащищённых `main`/`master`.

!!! warning "Приватный репозиторий на GitHub Free"
    Для приватных репозиториев GitHub даёт эти правила только на платном тарифе (Pro, Team). На Free настраивать нечего:
    Kindevai работает как обычно и сам по-прежнему не пишет в `main` и `master`, но на стороне GitHub ничто не остановит
    push туда, кто бы его ни отправил. Можно перейти на платный тариф, сделать репозиторий публичным или принять этот риск.

## Подключите GitHub

Создание App и подключение репозиториев: [GitHub App](github.md).

## Подключите YouTrack { #connect-youtrack }

1. Создайте отдельного пользователя YouTrack и постоянный токен. Ему нужно читать задачи и статьи Knowledge Base,
   комментировать, применять команды (смена состояний) и, если нужна запись в KB, редактировать статьи.
2. **Интеграции**: введите базовый URL YouTrack (например, `https://youtrack.example.com`) и токен, затем
   **Проверить подключение**.
3. Для каждого проекта: свяжите проект YouTrack по короткому имени и выберите тег-триггер (по умолчанию
   `kindevai`). Сопоставьте пользователей платформы с их логинами в YouTrack — задачу может запустить только
   аккаунт того, **кто поставил тег**.
4. По желанию: сопоставьте состояния задач с состояниями YouTrack на странице проекта и настройте вебхук. Опрос
   (по умолчанию раз в 60 с) работает и без него.

## Добавьте раннеры

Откройте **Раннеры → Добавить раннер** и скопируйте готовую команду. Все способы подключить машину и логины CLI:
[Подключение раннеров](runners.md).

## Необязательно: сетевые профили

Страница **Сеть** (владелец): upstream-прокси, ожидаемый внешний IP и allowlist; назначаются установке, раннеру,
проекту или CLI. Профиль `strict` запускает CLI в песочнице, которой доступен только allowlist через прокси — для
Claude Code нужен `api.anthropic.com`, плюс ваши хосты GitHub и YouTrack. Нижние уровни могут только ужесточать, но
не ослаблять. **Проверить сеть** проверяет профиль с раннера.

## Чек-лист

- [ ] Профиль Compose HTTPS с настоящим `DOMAIN`, задан `KINDEV_PUBLIC_URL`, HTTP-порт не публичен.
- [ ] Ключ шифрования выгружен и хранится отдельно от бэкапов ([как](upgrading.md#backup)).
- [ ] **Rulesets на `main`/`master` во всех репозиториях**, обход только у вас, App в списке нет.
- [ ] GitHub App с минимальными правами, установлен только на репозитории платформы; `dev` существует; CI запускается на пул-реквестах.
- [ ] Пользователь YouTrack с постоянным токеном, проекты связаны, пользователи сопоставлены.
- [ ] Раннеры сверены по отпечатку, одобрены для конкретных проектов, CLI залогинены, `ai-runner test-network` проходит.
- [ ] Регулярный `ai-platform export`; бэкапы перед миграциями включены (`--pre-migration-backups`, по умолчанию 3).
