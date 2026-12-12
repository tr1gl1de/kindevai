# GitHub App

Платформа работает с GitHub **только как GitHub App**, который создаёте вы. Она открывает пул-реквесты в `dev`,
следит за CI и вливает изменения — и технически не может писать в `main`/`master`.

## 1. Создайте App

**GitHub → Settings → Developer settings → GitHub Apps → New GitHub App**

| Настройка | Значение |
|---|---|
| Webhook URL | `https://ai.example.com/api/webhooks/github` |
| Webhook secret | случайный, от 16 символов |
| События | **Push**, **Pull request**, **Check suite**, **Check run** |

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

1. Сгенерируйте **приватный ключ**: в настройках App ([github.com/settings/apps](https://github.com/settings/apps) → **Edit**;
   у организации — её **Settings → Developer settings → GitHub Apps**) откройте **Credentials → Key pairs** (не
   **Client secrets** — эта вкладка открывается первой) и нажмите **New key**. В старом меню (и в старых версиях
   GitHub Enterprise Server) это кнопка **Generate a private key** внизу страницы **General**. GitHub скачает файл
   `.pem`; client secret вместо него не подойдёт.
2. Установите App (**Install App** в меню приложения) **только на те репозитории**, в которых работает платформа.
3. Панель → **Интеграции**: введите App ID (число на странице **General** приложения, не Client ID),
   приватный ключ и секрет вебхука. Оба секрета попадают в зашифрованное
   хранилище и доступны только на запись.
4. Для каждого проекта зарегистрируйте репозиторий как `owner/name`:
    - ветка интеграции `dev` (должна существовать; `main`/`master` веткой интеграции быть не могут);
    - **команда тестов**, например `make test` — раннер запускает её после каждой реализации;
    - CI, который сообщает **check runs** на пул-реквестах (GitHub Actions — да; устаревшие commit statuses не читаются).
5. Нажмите **Обновить**: платформа в фоне проверит, установлен ли App, ветку по умолчанию и защищены ли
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
