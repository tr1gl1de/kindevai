# Подключить своего агента по MCP

[English](mcp-connect.md) · Что может и не может агент, и лимиты: [MCP-доступ](mcp.ru.md)

Claude Code, Codex и любой другой MCP-клиент могут работать с вашими задачами в Kindevai по вашему токену. HTTP API
экрана описан в [MCP tokens — HTTP API contract](mcp-api.md) (на английском).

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
Смена и удаление пароля, а также «завершить другие сессии» удаляют и ваши токены. Запросы одного токена ограничены
по частоте и по числу одновременных: [лимиты](mcp.ru.md#правила).
