# Установка на сервер

Здесь мы поставим панель на небольшой сервер со своим адресом и сертификатом. Тогда её смогут открыть коллеги и ваши
машины. Понадобится минут 20.

Хотите просто попробовать на своём компьютере? Откройте [Попробовать за 10 минут](quick-start.md).

## Перед началом

- [ ] **Сервер** с Linux. Хватит 1 процессора и 1 ГБ памяти: агенты работают не на нём.
- [ ] **Docker с Compose** на этом сервере. Проверка: `docker compose version` печатает версию.
- [ ] **Доменное имя**, которое указывает на сервер, например `ai.example.com`. Его настраивают у регистратора домена:
      запись `A` с IP-адресом сервера.
- [ ] **Открытые порты 80 и 443** в файрволе сервера. Для сертификата нужны оба.

На сервере уже работает Caddy или nginx? Возьмите [другой вариант](installation-reference.md#variants).

## 1. Запустите панель { #start }

1. Найдите последнюю версию на [странице релизов](https://github.com/tr1gl1de/kindevai/releases), например `0.1.0`.
2. Зайдите на сервер и задайте три значения. Подставьте свои версию и адрес:

    ```bash
    export KINDEV_IMAGE_TAG=0.1.0
    export DOMAIN=ai.example.com
    export KINDEV_PUBLIC_URL=https://ai.example.com
    ```

3. Скачайте и запустите:

    ```bash
    git clone --branch v$KINDEV_IMAGE_TAG https://github.com/tr1gl1de/kindevai.git && cd kindevai
    docker compose --profile https pull
    docker compose --profile https up -d
    ```

4. Откройте в браузере `https://ai.example.com`.

| Значение | Что ввести | Пример | Где взять |
|---|---|---|---|
| `KINDEV_IMAGE_TAG` | Версия без `v` | `0.1.0` | [Страница релизов](https://github.com/tr1gl1de/kindevai/releases) |
| `DOMAIN` | Ваш адрес без `https://` | `ai.example.com` | Регистратор домена |
| `KINDEV_PUBLIC_URL` | Тот же адрес с `https://` | `https://ai.example.com` | Именно его используют машины и ссылки |

**Что вы увидите:** форму «Настройка Kindevai». В первый раз сертификат может выпускаться около минуты.

**Если не получилось:** [Адрес не открывается](troubleshooting.md#https).

!!! tip "Сохраните эти три значения"
    Они нужны каждой следующей команде `docker compose`. Допишите три строки `export` в конец файла `~/.profile`.

## 2. Создайте учётную запись владельца

1. Напечатайте на сервере одноразовый токен: `docker compose exec cp ai-platform setup-token`.
2. Заполните форму. Каждое поле объяснено здесь: [Попробовать за 10 минут, шаг 2](quick-start.md#owner).

**Что вы увидите:** мастер настройки.

## 3. Сохраните ключ шифрования

Панель шифрует ваши токены одним файлом-ключом. Без него резервная копия бесполезна. На сервере:

```bash
docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key
```

Уберите файл в надёжное место, например в менеджер паролей. Не храните его рядом с резервными копиями.

## 4. Защитите главную ветку на GitHub { #protect-main }

Сделайте это для **каждого репозитория**, в котором будут работать агенты. Kindevai никогда не пишет в `main` и `master`.
С этим правилом такую запись не пропустит и сам GitHub, даже если токен доступа утечёт.

![GitHub: настройки репозитория, Rules, Rulesets, New branch ruleset и значения полей](scheme:github-ruleset)

Откройте в репозитории на GitHub **Settings → Rules → Rulesets → New ruleset → New branch ruleset**:

1. **Enforcement status**: выберите **Active**.
2. **Bypass list**: добавьте только себя (или **Repository admin**). Приложение Kindevai не добавляйте никогда.
3. **Target branches**: добавьте `main` и `master`.
4. Отметьте **Restrict updates**, **Restrict deletions**, **Require a pull request before merging** и **Block force pushes**.
5. Нажмите **Create**.

**Что вы увидите:** правило с пометкой Active. Позже в Kindevai у репозитория будет написано, что `main/master` защищены
в GitHub.

## 5. Что дальше

1. [Подключите GitHub](github.md).
2. [Создайте первый проект](first-project.md).
3. [Добавьте машину](runners.md), на которой будут работать агенты. Возьмите другой компьютер, не этот небольшой сервер.
4. [Сделайте резервную копию](upgrading.md#backup) и повторяйте это регулярно.

??? info "Точные требования и другие способы установки"
    Требования, параметры установщика, nginx, Traefik, HAProxy и чек-лист для боевой установки — на странице
    [Установка: подробности](installation-reference.md).
