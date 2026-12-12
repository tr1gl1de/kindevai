# Быстрый старт

От нуля до первой ИИ-задачи примерно за 15 минут: Control Plane — ~5, раннер — ~5, первая задача — ~5. Всё здесь
работает на **одной машине** по обычному HTTP на `127.0.0.1` — идеально для пробы. Для сервера с HTTPS и удалёнными
раннерами следуйте разделу [Установка](installation.md).

```mermaid
flowchart LR
  A["1. Control Plane"] --> B["2. Владелец"] --> C["3. Раннер"] --> D["4. GitHub App + репозиторий"] --> E["5. Первая задача"]
```

!!! tip "Хотите просто посмотреть?"
    В клоне репозитория `make demo` поднимает реалистичный демо-набор данных без учётных данных и без исходящих
    запросов. Вход: `demo` / `kindevai-demo`.

## 1. Запустите Control Plane

=== "Установщик (Linux, WSL2)"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
    ```

    Установщик скачивает последний релиз, проверяет SHA-256 (и происхождение сборки, если `gh` залогинен) и
    запускает systemd-сервис на `http://127.0.0.1:8080`. Root не нужен; от root ставит для всей системы. Точную
    команду для следующего шага он печатает сам.

=== "Docker"

    ```bash
    git clone https://github.com/tr1gl1de/kindevai.git && cd kindevai
    export KINDEV_IMAGE_TAG=latest
    docker compose pull && docker compose up -d      # http://127.0.0.1:8080
    ```

    Compose публикует порт только на loopback и разрешает раннеру на этой же машине подключаться по `ws://`.

## 2. Создайте владельца

Новая установка стартует в режиме настройки, и для неё нужен одноразовый **токен настройки**. Он никогда не
попадает в логи и не отдаётся по HTTP — прочитайте его на хосте:

=== "Установщик"

    ```bash
    ai-platform setup-token --data-dir ~/.local/share/kindevai
    # установлено от root: sudo -u kindevai /usr/local/bin/ai-platform setup-token --data-dir /var/lib/kindevai
    ```

=== "Docker"

    ```bash
    docker compose exec cp ai-platform setup-token
    ```

Откройте `http://127.0.0.1:8080`, вставьте токен (действует час, обновляется автоматически) и создайте владельца
(пароль от 12 символов). Дальше по шагам ведёт **мастер настройки** (`/setup`).

!!! warning "Сохраните ключ шифрования"
    Первый запуск создаёт `data/secrets/master.key`. Без него ничего сохранённого не расшифровать, а Control Plane
    не стартует на базе без её ключа. См. [Обновление и бэкапы](upgrading.md).

## 3. Добавьте раннер

На той же машине (нужны `git` и `claude` и/или `codex` в `PATH`):

1. Панель → **Раннеры → Добавить раннер**: скопируйте одноразовый токен (действует 10 минут).
2. Установите и зарегистрируйте — токен спрашивается скрытым вводом, никогда не аргументом:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server http://127.0.0.1:8080
    ```

3. Сверьте отпечаток и одобрите раннер для своего проекта:

    ```bash
    ai-runner fingerprint      # должен совпасть с карточкой раннера в панели
    ```

4. Залогиньте AI CLI для раннера:

    ```bash
    claude setup-token               # на любой машине с браузером: токен на год
    ai-runner cli-login claude       # вставьте его (скрытый ввод)
    printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key
    ai-runner cli-login status
    ```

!!! note "Установили от root?"
    Тогда раннер работает от своего пользователя с данными в `/var/lib/kindevai-runner`: добавьте к командам
    `sudo -u kindevai-runner` и `--data-dir /var/lib/kindevai-runner` (точные строки, включая `--cli-home` для
    `cli-login`, печатает установщик).

Другие варианты (системный сервис, WSL2, macOS, подготовка по SSH): [Подключение раннеров](runners.md).

## 4. Подключите репозиторий

1. Создайте **GitHub App** с минимальными правами и установите его на один репозиторий — см.
   [GitHub App](github.md). Введите App ID, приватный ключ и секрет вебхука на странице **Интеграции**.
2. Создайте **проект**, зарегистрируйте репозиторий как `owner/name` с веткой интеграции `dev` (она должна
   существовать) и командой тестов, например `make test`.
3. Защитите `main`/`master` ruleset'ом, обойти который можете только вы —
   [почему это обязательно](installation.md#protect-main).

!!! info "Вебхуки при локальной пробе"
    GitHub не достучится до `127.0.0.1`, поэтому результаты CI приходят через сверку раз в минуту, а не через
    вебхуки. Для продакшена используйте HTTPS.

## 5. Запустите первую задачу

Откройте **Задачи → Новая задача**, опишите небольшое изменение и нажмите **Спланировать с ИИ**. Посмотрите план,
согласуйте его, если он L2/L3, и следите за шагами: реализация → тесты → ревью → пул-реквест в `dev` → CI → слияние.

Хотите, чтобы задачи приходили из YouTrack? Подключите его на странице **Интеграции** и поставьте задаче тег
`kindevai` — см. [Установка → YouTrack](installation.md#connect-youtrack).

## Обновления { #upgrade }

Сначала обновите Control Plane, затем раннеры до того же релиза. Перед миграциями Control Plane делает бэкап базы в
`<data-dir>/backups`, а неудачное обновление установщик откатывает сам:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
# Docker: export KINDEV_IMAGE_TAG=X.Y.Z && docker compose pull && docker compose up -d
```

Раннеры с меткой **Агент устарел** на странице **Серверы** можно обновить и там — кнопкой **Обновить агент**.
Подробности: [Обновление и бэкапы](upgrading.md#upgrade).

## Что дальше

- [Установка](installation.md) — продакшен с HTTPS.
- [Как это работает](how-it-works.md) — весь процесс и модель согласований.
- [Telegram и Mini App](telegram.md) — алерты и согласования на телефоне.
