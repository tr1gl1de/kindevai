# Обновление и бэкапы

!!! abstract "Коротко"
    1. Сделайте экспорт (а ключ шифрования храните отдельно).
    2. Обновите Control Plane — при старте он сам делает бэкап базы и применяет миграции.
    3. Обновите все раннеры до **того же релиза**: `install.sh runner --upgrade` на хосте или
       **Обновить агент** в панели.

## Бэкап { #backup }

Единственный автоматический бэкап — [копия перед миграциями](#pre-migration-backup): экспортируйте регулярно.
Экспорт работает, **пока Control Plane обслуживает запросы** (онлайн-снимок SQLite в согласованном состоянии).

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
  E["ai-platform export"] --> CP["Обновить Control Plane<br/>(бэкап + миграции при старте)"] --> R["Обновить раннеры<br/>тот же релиз"] --> C["Проверить Обзор,<br/>Раннеры, Серверы"]
```

=== "Docker Compose"

    Обновление — это смена тега. `DOMAIN` и `KINDEV_PUBLIC_URL` оставьте заданными, как раньше:

    ```bash
    docker compose exec cp ai-platform export --data-dir /data --out /data/pre-upgrade.tar.gz --without-key  # по желанию
    export KINDEV_IMAGE_TAG=X.Y.Z          # новый релиз
    docker compose --profile https pull && docker compose --profile https up -d
    docker compose logs cp | grep -E 'backed up before applying migrations|control plane listening'
    ```

    Чтобы откатиться, верните прежний тег; если новый релиз уже мигрировал базу, сначала восстановите
    [бэкап перед миграциями](#pre-migration-backup).

=== "docker run"

    Контейнер, запущенный через `docker run` (команда из README), заменяется; данные остаются в его томе:

    ```bash
    docker exec kindevai ai-platform export --data-dir /data --out /data/pre-upgrade.tar.gz --without-key  # по желанию
    docker pull ghcr.io/tr1gl1de/kindevai:X.Y.Z && docker rm -f kindevai
    docker run -d --name kindevai --restart unless-stopped -p 127.0.0.1:8080:8080 -v kindevai-data:/data ghcr.io/tr1gl1de/kindevai:X.Y.Z
    docker logs kindevai 2>&1 | grep -E 'backed up before applying migrations|control plane listening'
    ```

    Экспорт остаётся в томе: скопируйте его командой `docker cp kindevai:/data/pre-upgrade.tar.gz .` и храните в надёжном
    месте. Повторите параметры, с которыми вы запускали контейнер. Том здесь называется `kindevai-data`, а не `kindevai_data`, как
    в Compose: подставляйте это имя в команды на этой странице.

=== "Установщик"

    Тот же `install.sh` обновляет установку на месте. Он сам находит установку (бинарник, файл сервиса и указанный в
    нём каталог данных); с `--upgrade` он ещё и отказывается работать, если ничего не установлено:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
    # системный сервис (установлен от root):  ... | sudo sh -s -- control-plane --upgrade
    ```

Затем **каждый раннер** на его хосте (или из панели, см. [Обновить агент](#update-agent)):

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
# системный сервис (установлен от root):  ... | sudo sh -s -- runner --upgrade
```

Старые раннеры продолжают работать с новым Control Plane: у них нет новых возможностей, **Серверы** помечают их
**Агент устарел**, а действие, которое агент не поддерживает, отклоняется с `agent_update_required`, а не теряется
молча.

| Опция | Значение |
|---|---|
| `--upgrade` | обновить существующую установку; ошибка, если её нет |
| `--version X.Y.Z` | этот релиз вместо последнего (`vX.Y.Z` тоже подходит) |
| `--dry-run` | скачать и проверить, показать план и изменения файла сервиса; ничего не менять |
| `--yes`, `-y` | не спрашивать перед обновлением (автоматизация; без терминала вопроса и так нет) |
| `--verify-attestation` | ошибка, если `gh attestation verify` не подтвердил происхождение сборки |

```bash
# посмотреть, что изменится, затем закрепить релиз и обновить без вопроса
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --dry-run
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --version X.Y.Z --yes
```

### Что делает установщик { #installer-steps }

1. Показывает `текущая -> целевая` версия. Если они совпадают, бинарник остаётся; файл сервиса раннера всё равно
   приводится к актуальному виду.
2. Скачивает релиз по HTTPS и сверяет SHA-256 с `SHA256SUMS` релиза. Если `gh` залогинен, проверяет и происхождение
   сборки (`--verify-attestation` делает это обязательным). Новый бинарник должен запуститься (`version`) до того,
   как что-либо будет заменено.
3. Спрашивает подтверждение в терминале (если нет `--yes`), сохраняет старый бинарник как `<бинарник>.prev` и
   подменяет его новым через rename.
4. **Раннер: файл сервиса объединяется.** Собственные настройки Kindevai берутся из нового релиза (`Restart`,
   `TimeoutStopSec`, `KillMode`, усиление защиты, настройки CI, `--self-update`); всё ваше остаётся — остальные флаги
   в строке `ExecStart`, `Environment=`, `User=`, другие настройки и секции. Прежний файл сохраняется как
   `<unit>.bak`; неизменённый файл не трогается. Файл сервиса **Control Plane** остаётся как есть.
5. Перезапускает сервис и проверяет его здоровье: **Control Plane** должен ответить на `/api/health` за 30 с;
   **раннер** должен оставаться активным без автоматического перезапуска 15 с.
6. **При сбое откатывается сам** — только для сервисов systemd: возвращаются прежний бинарник (и прежний файл
   сервиса раннера), сервис перезапускается. Раннер launchd на macOS только заменяется и перезапускается; установка
   без сервиса просто получает новый бинарник. Если прежний Control Plane отказывается работать с базой, которую
   новый уже мигрировал, установщик печатает самый свежий бэкап перед миграциями и команды для его восстановления.

### Автоматический бэкап перед миграциями { #pre-migration-backup }

Прежде чем новый Control Plane применит миграции к существующей базе, он пишет согласованную копию
(SQLite `VACUUM INTO`) в `<data-dir>/backups/pre-migration-<время UTC>-v<from>-to-v<to>.db` (права 0600) и пишет в
лог `database backed up before applying migrations`. Если схема уже актуальна, ничего не пишется.

- Хранятся **3** самые свежие копии: `ai-platform serve --pre-migration-backups N` или
  `KINDEV_PRE_MIGRATION_BACKUPS=N` (0–100; `0` выключает их и пишет предупреждение). Другие файлы в этом каталоге
  не трогаются.
- **Если бэкап не удался, ничего не мигрируется и Control Plane не запускается** — освободите место на диске или
  исправьте права на каталог и запустите снова.
- В копии секреты зашифрованы ключом установки, которого в ней нет: восстанавливайте её в той же установке.

Восстановление (пути Docker; для установки бинарником — её каталог данных, например `/var/lib/kindevai`):

```bash
docker compose stop cp                                   # или: systemctl stop kindevai
b=pre-migration-20261211T170405Z-v0061-to-v0062.db       # выберите файл в каталоге backups
docker run --rm -v kindevai_data:/data busybox sh -c \
  "cp -p /data/backups/$b /data/db/platform.db && rm -f /data/db/platform.db-wal /data/db/platform.db-shm"
```

Затем запустите **прежний релиз** (его `KINDEV_IMAGE_TAG` или бинарник). Если снова запустить новый, он сделает бэкап
восстановленной базы и мигрирует её ещё раз.

### Обновление агентов из панели { #update-agent }

После обновления Control Plane раздел **Инфраструктура → Серверы** помечает каждый раннер, чей агент старше
Control Plane, меткой **Агент устарел**.

- **Обновить агент** на странице сервера обновляет этот раннер; **Обновить устаревшие агенты (n)** в списке — все
  устаревшие. Только владелец, после подтверждения и step-up; события `runners.agent_update_requested` и
  `runners.agent_update_result` попадают в аудит.
- Control Plane передаёт только версию своего релиза — никогда URL или контрольную сумму. Юнит раннера
  `kindevai-runner-update.service` скачивает этот релиз с `https://github.com/tr1gl1de/kindevai/releases`, сверяет
  SHA-256 с `SHA256SUMS`, сохраняет `ai-runner.prev`, подменяет бинарник и перезапускает раннер. Если новый агент не
  подключится за **2 минуты**, возвращается прежний бинарник. Результат (обновлён, откачен, ошибка) виден на
  странице сервера; ошибка до замены бинарника приходит за секунды, без перезапуска раннера.
- Пока у обновления нет итога (не дольше 45 минут), сервер показывает **Обновление до …**, а второе обновление этого
  сервера отклоняется (`409 agent_update_running`).
- Работает для раннеров, установленных или обновлённых этим `install.sh` на **Linux с systemd**: установщик добавляет
  юнит обновления, `--self-update=system|user` в `ExecStart` раннера и, для системной установки, правило polkit,
  которое разрешает пользователю `kindevai-runner` запускать только этот юнит. Для остальных агентов показывается
  команда `install.sh`.
- Происхождение сборки здесь не проверяется (для этого нужен `gh`): если оно обязательно, используйте
  `install.sh runner --upgrade --verify-attestation`.
- Чтобы отказаться, задайте `--self-update=` (пустое значение) в строке `ExecStart` раннера; объединение его сохранит
  (удалённый флаг вернулся бы из шаблона). Когда установщик добавляет флаг существующему раннеру, он об этом сообщает.
- Безопасность: при скачивании редиректы допускаются только на `github.com` и хосты релизных файлов GitHub. Если
  обновление прервано, пока ждёт новый агент (перезагрузка, OOM killer), раннер завершает его при следующем старте:
  новый агент подтверждается или возвращается прежний бинарник. Между попытками не меньше минуты.
- Пользователь раннера может сам запустить свой юнит обновления, но только до более нового официального релиза.
  Control Plane сверяет каждый присланный итог с отправленными запросами; итог, который он не запрашивал или который
  противоречит запросу, попадает в аудит с флагом `integrity` (`unsolicited`, `target_mismatch`,
  `agent_version_mismatch`).

### Включить CI-нагрузки на существующем раннере { #ci-workloads }

Серверы, добавленные через **Добавить сервер по SSH**, получают это автоматически. На существующем Linux-раннере с
Docker, от root:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sudo sh -s -- runner --ci-workloads
```

Установщик пишет правило polkit `/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules`, добавляет в файл сервиса
`--ci-workloads`, `SupplementaryGroups=docker`, `Restart=always`, `TimeoutStopSec=90s` и
`KINDEV_RUNNER_SHUTDOWN_GRACE=60s` (ваши флаги остаются, прежний файл — `kindevai-runner.service.bak`) и
перезапускает раннер.

## Откат

Старый `ai-platform` отказывается работать с базой, мигрированной новым (`database schema is newer`). Неудачное
обновление установщик откатывает сам; чтобы вернуться позже, восстановите [бэкап перед миграциями](#pre-migration-backup)
(или экспорт, сделанный перед обновлением) и запустите старый образ или бинарник.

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
