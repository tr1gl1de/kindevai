# Обновление и бэкапы

Обновляйте в таком порядке: **резервная копия → панель → машины**. У панели и машин должна быть одна версия.

## 1. Сделайте резервную копию { #backup }

Нужны два файла: **копия данных** (делайте её регулярно) и **ключ шифрования** (достаточно один раз). Храните их в разных
местах: вместе они открывают все сохранённые токены.

=== "Docker"

    ```bash
    # ключ, только один раз
    docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key

    # копия данных
    f=backup-$(date +%F).tar.gz
    docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
    docker compose cp cp:/data/$f .
    docker run --rm -v kindevai_data:/data busybox rm /data/$f
    ```

=== "Установщик"

    ```bash
    ai-platform export --data-dir ~/.local/share/kindevai --out backup.tar.gz --key-out backup.key
    ```

    Ставили через `sudo`? Тогда папка — `/var/lib/kindevai`, а команда начинается с `sudo -u kindevai`. Файлы сохраняйте в
    папку, куда этот пользователь может писать.

**Что вы увидите:** в текущей папке появится файл `backup…tar.gz`. Панель всё это время работает.

## 2. Обновите панель { #upgrade }

=== "Docker"

    Найдите последнюю версию на [странице релизов](https://github.com/tr1gl1de/kindevai/releases) и подставьте её:

    ```bash
    export KINDEV_IMAGE_TAG=X.Y.Z
    docker compose --profile https pull && docker compose --profile https up -d
    ```

    Значения `DOMAIN` и `KINDEV_PUBLIC_URL` должны быть заданы, как раньше. Если своего адреса у панели нет, уберите
    `--profile https`. Запускали панель через `docker run`? Вот [нужные команды](upgrading-reference.md#upgrade).

=== "Установщик"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
    ```

    Ставили через `sudo`? Вместо `| sh -s --` напишите `| sudo sh -s --`.

**Что вы увидите:** примерно через полминуты панель снова откроется. Перед изменением базы данных она сама сохраняет копию.

**Если не получилось:** [Панель не запускается после обновления](troubleshooting.md#after-update).

## 3. Обновите машины { #update-agent }

Старые машины продолжают работать, но без новых функций. В списке **Серверы** они помечены: **Агент устарел**.

Откройте в меню **Серверы** и нажмите на машину.

![Карточка агента: 1 — кнопка «Обновить агент»](shot:server-update)

1. Нажмите **Обновить агент** и подтвердите.

**Что вы увидите:** новую версию через минуту-две. Если новая программа не выйдет на связь за 2 минуты, сама вернётся
прежняя.

Машин несколько? Кнопка **Обновить устаревшие агенты** в списке обновит все сразу.

**Кнопки нет?** Выполните команду на самой машине:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
```

## Вернуться к прежней версии

Если обновление не удалось, установщик сам возвращает старую версию. Чтобы вернуться позже, понадобится и старая база:
[Откат](upgrading-reference.md#roll-back).

## Восстановить копию или переехать на другой сервер

Шаги описаны в [подробностях](upgrading-reference.md#restore). Коротко: остановите старую панель, загрузите копию с ключом в
пустую папку, запустите новую.

??? info "Все параметры"
    Закрепить версию, посмотреть изменения без установки, как устроены автоматические копии и что делает установщик:
    [Обновление: подробности](upgrading-reference.md).
