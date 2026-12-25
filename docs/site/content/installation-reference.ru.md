# Установка: все варианты { #installation-every-option }

Обычный случай описан в [пошаговом руководстве](installation.md). Здесь — точные требования, другие способы запустить
панель (в логах и флагах она называется **Control Plane**) и все параметры установщика.

## Требования { #requirements }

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

## Выберите вариант поставки { #choose-a-delivery-profile }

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

## Команды для каждого варианта { #variants }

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

## Чек-лист { #checklist }

- [ ] Профиль Compose HTTPS с настоящим `DOMAIN`, задан `KINDEV_PUBLIC_URL`, HTTP-порт не публичен.
- [ ] Ключ шифрования выгружен и хранится отдельно от бэкапов ([как](upgrading.md#backup)).
- [ ] **Rulesets на `main`/`master` во всех репозиториях**, обход только у вас, App в списке нет.
- [ ] GitHub App с минимальными правами, установлен только на репозитории платформы; `dev` существует; CI запускается на пул-реквестах.
- [ ] Пользователь YouTrack с постоянным токеном, проекты связаны, пользователи сопоставлены.
- [ ] Раннеры сверены по отпечатку, одобрены для конкретных проектов, CLI залогинены, `ai-runner test-network` проходит.
- [ ] Регулярный `ai-platform export`; бэкапы перед миграциями включены (`--pre-migration-backups`, по умолчанию 3).
