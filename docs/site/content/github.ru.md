# GitHub App

Платформа работает с GitHub **только как GitHub App**, который создаёте вы. Она открывает пул-реквесты в `dev`,
следит за CI и вливает изменения — и технически не может писать в `main`/`master`.

## 1. Создайте App

1. В аккаунте или организации, которой принадлежат репозитории: **Settings → Developer settings → GitHub Apps → New
    GitHub App**. Заполните **GitHub App name** (любое свободное имя) и **Homepage URL** (адрес вашей панели).
2. Вебхук: **Active**, URL `https://ai.example.com/api/webhooks/github` и случайный секрет вебхука от 16 символов.
    Сохраните секрет: он понадобится в шаге 4 следующего раздела.
3. Права на репозиторий: только из таблицы ниже.
4. Подпишите App на события **Push**, **Pull request**, **Check suite** и **Check run**.
5. Оставьте **Only on this account** и нажмите **Create GitHub App**.

**Права на репозиторий — выдайте только эти:**

| Право | Доступ | Зачем |
|---|---|---|
| Contents | Read and write | push рабочих веток |
| Pull requests | Read and write | открывать и вливать пул-реквесты в `dev` |
| Checks | Read | следить за CI |
| Metadata | Read | обязательно |
| Administration | Read and write — **только** для [раннеров GitHub Actions](github-runners.md) | регистрация раннеров и метки |

!!! danger "Никогда не выдавайте *Workflows*"
    Агенты не должны менять `.github/workflows`. *Administration* использует только Control Plane, в отдельном
    токене на один репозиторий; агенты его никогда не получают.

## 2. Установите и подключите

1. Создайте **закрытый ключ** (private key): в настройках App
    ([github.com/settings/apps](https://github.com/settings/apps) → **Edit**; у организации — её **Settings → Developer
    settings → GitHub Apps**) откройте **Credentials → Key pairs** (не **Client secrets** — эта вкладка открывается первой)
    и нажмите **New key**. GitHub скачает файл `.pem`; client secret вместо него не подойдёт. В старом меню (и в старых
    версиях GitHub Enterprise Server) это кнопка **Generate a private key** внизу страницы **General**.
2. Скопируйте **App ID** со страницы **General** приложения (не Client ID).
3. Установите App (**Install App** в меню приложения) **только на репозитории**, с которыми работает платформа.
4. Панель → **Интеграции**: введите App ID, закрытый ключ и секрет вебхука, нажмите **Сохранить GitHub App**, затем
    **Проверить App**: должен появиться ответ «Вход выполнен как …». Оба секрета попадают в зашифрованное хранилище и
    доступны только на запись.
5. Для каждого проекта зарегистрируйте репозиторий как `owner/name`:
    - ветка интеграции `dev` (должна существовать; `main`/`master` веткой интеграции быть не могут);
    - **команда тестов**, например `make test` — раннер запускает её после каждой реализации;
    - CI, который сообщает **check runs** на пул-реквестах (GitHub Actions — да; устаревшие commit statuses не читаются).
6. Нажмите **Обновить**: платформа в фоне проверит, установлен ли App, ветку по умолчанию и защищены ли
   `main`/`master`.

!!! warning "Защитите `main`/`master`"
    Добавьте ruleset из раздела [Установка](installation.md#protect-main). Пока его нет, у репозитория висит
    предупреждение о незащищённых `main`/`master`.

## Добавить *Administration* позже { #administration }

Когда начнёте использовать [раннеры GitHub Actions](github-runners.md) с существующим App, добавьте **Administration:
Read and write** (настройки App → **Permissions & events**), затем одобрите новое право на **каждой установке**:
**Settings → Applications → Installed GitHub Apps** (у организации — её **Settings → GitHub Apps**) → App →
просмотреть и принять запрос. До этого регистрация раннеров падает с `permission_missing`;
остальное работает как раньше.

## Как используются токены

```mermaid
sequenceDiagram
  participant CP as Control Plane
  participant GH as GitHub
  participant R as Раннер
  CP->>GH: JWT → installation-токен (один репозиторий, минимум прав)
  Note over CP: в памяти ≤ 50 мин, не сохраняется и не логируется
  CP->>R: задание + короткоживущий токен (только при отправке)
  R->>GH: git fetch / push через credential helper (не argv, env или файлы)
  GH-->>CP: вебхук (проверка HMAC-SHA256) → inbox
  CP->>GH: открыть PR → dev, влить с ожидаемым SHA головы
```

- Вебхуки проверяются по `X-Hub-Signature-256` раньше всего остального; неподписанные или поддельные получают 401.
  Доставки для незарегистрированных репозиториев отбрасываются.
- Если вебхуки не доходят (локальная проба), статус CI всё равно приходит через сверку раз в минуту.
- **GitHub Enterprise Server**: `--github-api-url https://<host>/api/v3` у Control Plane и
  `--git-base-url https://<host>` у раннеров.
