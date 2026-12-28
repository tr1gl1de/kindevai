# Подключить своего агента по MCP

Claude Code, Codex и любой другой MCP-клиент могут работать с вашими задачами в Kindevai по вашему токену. HTTP API
экрана описан в [MCP tokens — HTTP API contract](https://github.com/tr1gl1de/kindevai/blob/dev/docs/guide/mcp-api.md) (на английском).

## 1. Создайте токен

В панели откройте меню пользователя (ваш логин справа вверху) → **Доступ по MCP** и нажмите **Создать токен**.
Название уже заполнено. Под **Настроить** можно изменить срок (по умолчанию 90 дней), сделать токен только для чтения
или ограничить выбранными проектами. При создании панель попросит подтвердить, что это вы.

Значение показывается **один раз**. Скопируйте готовый текст для своего клиента, прежде чем закрыть блок. Потерянное
значение прочитать нельзя: отзовите токен и создайте новый.

Адрес сервера — `https://<ваша панель>/mcp`; экран подставляет его сам. Ниже вместо него
`https://kindevai.example.com/mcp`, а вместо значения `YOUR_TOKEN`.

## 2. Подключите клиент

### Claude Code

```sh
claude mcp add --transport http --scope user kindevai 'https://kindevai.example.com/mcp' --header 'Authorization: Bearer YOUR_TOKEN'
```

`--scope user` делает сервер доступным во всех папках; токен Claude Code хранит в вашей пользовательской конфигурации.
Не используйте `--scope project`: заголовок попадёт в `.mcp.json` в репозитории. Проверка: `claude mcp list`.
Источник: [Claude Code, MCP](https://code.claude.com/docs/en/mcp).

### Codex

Codex читает токен из переменной окружения, поэтому в его конфигурации токена нет:

```sh
export KINDEVAI_MCP_TOKEN='YOUR_TOKEN'
codex mcp add kindevai --url 'https://kindevai.example.com/mcp' --bearer-token-env-var KINDEVAI_MCP_TOKEN
```

Или впишите сервер в `~/.codex/config.toml` сами:

```toml
[mcp_servers.kindevai]
url = "https://kindevai.example.com/mcp"
bearer_token_env_var = "KINDEVAI_MCP_TOKEN"
```

`export` действует только в этом терминале: держите переменную в профиле оболочки или менеджере секретов. Источники:
[Codex, MCP](https://learn.chatgpt.com/docs/extend/mcp),
[параметры `codex mcp add`](https://github.com/openai/codex/blob/main/codex-rs/cli/src/mcp_cmd.rs).

### Другой клиент

Клиенту с поддержкой MCP по Streamable HTTP нужны адрес и один заголовок, `Authorization: Bearer YOUR_TOKEN`.
Многие принимают такой фрагмент:

```json
{
  "mcpServers": {
    "kindevai": {
      "type": "http",
      "url": "https://kindevai.example.com/mcp",
      "headers": { "Authorization": "Bearer YOUR_TOKEN" }
    }
  }
}
```

Названия ключей у клиентов различаются: сверьтесь с их документацией.

Команды даны для POSIX-оболочки (Linux, macOS, WSL). В PowerShell переменная задаётся так:
`$env:KINDEVAI_MCP_TOKEN = 'YOUR_TOKEN'`.

## 3. Отзыв

В разделе **Доступ по MCP** перечислены ваши токены с последними символами и временем использования. **Отозвать**
закрывает доступ сразу.
Смена и удаление пароля, а также «завершить другие сессии» удаляют и ваши токены. Токен никогда не даёт больше,
чем можете вы сейчас, а его запросы ограничены по частоте и по числу одновременных.

## Что может ваш агент { #tools }

Панель даёт 24 операции. Токену только для чтения доступна первая группа; вторая требует токена с действиями.

| Токен | Операции |
|---|---|
| Любой | `list_projects`, `list_tasks`, `get_task`, `get_task_messages`, `list_running`, `list_waiting`: ваши проекты, задачи, их состояние и чаты, что идёт и что ждёт человека |
| Любой | `tracker_task`, `tracker_search`, `tracker_list`, `tracker_article`: задачи на встроенной доске или в подключённом проекте YouTrack и его база знаний |
| С действиями | `create_task`, `send_message`, `answer_question` (только для простых планов), `stop_task`, `continue_task` |
| С действиями | `tracker_create`, `tracker_comment`, `tracker_set_stage` (стадию, закрывающую задачу, не поставит), `start_task` |
| С действиями | `raise_task`, `pin_task`, `unpin_task`: порядок очереди (Owner или менеджер проекта) |
| Любой | `get_project_chat`: чат проекта с оркестратором, для Owner и администраторов проекта |
| С действиями | `ask_project`: поручение в этот чат свободным текстом; каждое предложенное изменение ждёт подтверждения человеком в панели |

## Чего он не может { #cannot }

Ни одна операция не сливает в `main` или `dev` и не подтверждает слияние, не согласует план, не отвечает на подтверждения,
не меняет права, участников, секреты, машины, интеграции и настройки и не создаёт токены. Это остаётся в панели. Токен
действует от вашего имени и читает то же, что и вы; то, что в YouTrack видят только некоторые, приходит с пометкой
`restricted`: не копируйте это туда, где читают другие. Написанное вашим агентом помечается `[via MCP: <имя токена>]`, а
каждый вызов записывается в [журнал аудита](security.md#mcp).
