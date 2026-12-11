# Обновление и бэкапы

!!! abstract "Коротко"
    1. Сделайте экспорт (а ключ шифрования храните отдельно).
    2. Обновите Control Plane — миграции применяются при старте.
    3. Обновите все раннеры до **того же релиза**.

## Бэкап { #backup }

Автоматических бэкапов пока нет: экспортируйте регулярно. Экспорт работает, **пока Control Plane обслуживает
запросы** (онлайн-снимок SQLite в согласованном состоянии).

!!! danger "Ключа шифрования в архиве никогда нет"
    Один раз скопируйте `data/secrets/master.key` и храните отдельно от архивов — он не меняется. У кого есть и архив,
    и ключ, тот может прочитать все сохранённые секреты; без ключа ничего не восстановить.

=== "Docker Compose"

    ```bash
    docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key  # один раз
    f=backup-$(date +%F).tar.gz
    docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
    docker compose cp cp:/data/$f .
    docker run --rm -v kindevai_data:/data busybox rm /data/$f   # в образе нет shell: удалите копию из тома
    ```

=== "Бинарник / установщик"

    ```bash
    ai-platform export --data-dir ./data --out backup.tar.gz --key-out backup.key
    # или --without-key и скопируйте data/secrets/master.key сами
    ```

В архиве — манифест (формат, версия, схема, id установки, SHA-256 каждого файла), база данных и `data/artifacts/`.

## Обновление { #upgrade }

```mermaid
flowchart LR
  E["ai-platform export"] --> CP["Обновить Control Plane<br/>(миграции при старте)"] --> R["Обновить раннеры<br/>тот же релиз"] --> C["Проверить Обзор,<br/>Раннеры, Серверы"]
```

=== "Docker Compose"

    ```bash
    export KINDEV_IMAGE_TAG=X.Y.Z          # новый релиз; DOMAIN и KINDEV_PUBLIC_URL оставьте заданными
    docker compose --profile https pull && docker compose --profile https up -d
    ```

=== "Установщик"

    Запустите ту же команду установки ещё раз; она обновит бинарник и сохранит данные и файл сервиса:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
    ```

Затем **каждый раннер**:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner
```

Бинарник обновится, регистрация и файл сервиса сохранятся. Старые раннеры продолжают работать с новым Control Plane,
просто без новых возможностей.

!!! note "Существующий файл сервиса не перезаписывается"
    Если релизу нужны новые настройки сервиса (например, CI-нагрузки ниже), в заметках к релизу и на этой странице
    сказано, что добавить через `systemctl edit --full <сервис>`.

### Включить CI-нагрузки на существующем раннере { #ci-workloads }

Серверы, добавленные через **Добавить сервер по SSH**, получают это автоматически. На существующем Linux-раннере с
Docker, от root:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --ci-workloads
```

Установщик пишет правило polkit `/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules`, но сохраняет ваш файл
сервиса, поэтому добавьте эти настройки сами (`systemctl edit --full kindevai-runner`) или удалите файл перед
запуском установщика:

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

затем `systemctl daemon-reload && systemctl restart kindevai-runner`.

## Откат

Старый `ai-platform` отказывается работать с базой, мигрированной новым (`database schema is newer`). Откатывайтесь,
восстановив экспорт, сделанный перед обновлением, со старым образом или бинарником.

## Восстановление или переезд на новый хост { #restore }

```mermaid
sequenceDiagram
  participant Old as Старый хост
  participant New as Новый хост
  Old->>Old: режим обслуживания, ждать текущие шаги
  Old->>Old: ai-platform export (+ ключ отдельно)
  Old->>Old: остановить (docker compose down)
  Old-->>New: архив и ключ разными каналами
  New->>New: ai-platform import в пустой каталог данных
  New->>New: запустить, перенаправить DNS / --public-url, выключить обслуживание
  Note over New: раннеры переподключаются сами
```

1. **Режим обслуживания** (владелец, *Обслуживание* в меню): новые шаги не стартуют, текущие доделываются.
   Дождитесь, пока их не останется.
2. **Экспорт**, как выше.
3. **Остановите** старый Control Plane — два экземпляра никогда не должны работать на одних данных (это обеспечивают
   lock-файл и запись экземпляра в базе).
4. **Импорт** в пустой каталог данных:

    ```bash
    ai-platform import --data-dir ./data --archive backup.tar.gz --key backup.key
    # Docker (файлы должны читаться uid 65532):
    # docker compose run --rm --no-deps -v "$PWD:/backup:ro" cp import --data-dir /data --archive /backup/backup.tar.gz --key /backup/backup.key
    ```

    Импорт проверяет манифест, все контрольные суммы, целостность базы, версию схемы и соответствие ключа. Затем
    применяет недостающие миграции.

5. **Запустите** новый Control Plane, направьте на него DNS / `--public-url` и выключите режим обслуживания.
