# Вход в Claude Code и Codex

Агенты работают от **вашей** подписки или API-ключа. Вход выполняют один раз на каждой машине, в её терминале. Панель
этих данных не видит.

Программа ещё не установлена? Сначала поставьте на машину [Claude Code](https://code.claude.com/docs/en/setup) или
[Codex](https://developers.openai.com/codex/cli). Хватит одной. Если есть обе, одна пишет код, а другая его проверяет.

## Claude Code

1. На любом компьютере с браузером выполните:

    ```bash
    claude setup-token
    ```

    Откроется браузер. Подтвердите вход, и терминал напечатает токен. Он действует около года.

2. На машине выполните:

    ```bash
    ai-runner cli-login claude
    ```

3. Вставьте токен и нажмите ++enter++. При вставке на экране ничего не появится.

**Что вы увидите:** `Stored the Claude Code token in …`.

## Codex

=== "Подписка ChatGPT"

    ```bash
    ai-runner cli-login codex -- --device-auth
    ```

    Откройте напечатанную ссылку и введите код.

=== "API-ключ"

    Создайте ключ на [странице API-ключей OpenAI](https://platform.openai.com/api-keys). Затем:

    ```bash
    read -rs OPENAI_API_KEY && export OPENAI_API_KEY      # вставьте ключ, нажмите Enter
    printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key
    unset OPENAI_API_KEY
    ```

!!! warning "При строгом контроле сети лучше API-ключ"
    В [строгом режиме сети](network.md) вход через ChatGPT не может обновиться сам и через какое-то время перестаёт
    работать.

## Машина работает как системная служба?

Если вы устанавливали её через `sudo`, у неё свой пользователь и своя папка для входов. Тогда команды длиннее:

```bash
sudo -u kindevai-runner ai-runner cli-login claude --cli-home /var/lib/kindevai-runner-home
sudo -u kindevai-runner ai-runner cli-login codex --cli-home /var/lib/kindevai-runner-home -- --device-auth
sudo -u kindevai-runner ai-runner cli-login status --cli-home /var/lib/kindevai-runner-home
```

Для API-ключа Codex закончите вторую команду на `-- --with-api-key` и поставьте перед ней `printenv OPENAI_API_KEY |`. Папка
должна стоять **до** двух дефисов `--`. Установщик напечатал другую папку? Берите её.

## Проверьте результат

```bash
ai-runner cli-login status
```

| Что напечатано | Что это значит |
|---|---|
| `long-lived token, expires …` | Claude Code готов |
| `logged in …` | Codex готов |
| `interactive login …` | Работает, но недолго. Выполните `ai-runner cli-login claude` |
| `long-lived token EXPIRED on …` | Срок вышел: создайте новый токен и войдите снова |
| `not logged in` | Пройдите шаги выше. Для системной службы проверьте папку после `--cli-home` |
| `(not installed)` | Программа не найдена. [Что делать](troubleshooting.md#cli-missing) |

О новом входе панель узнаёт примерно за 15 секунд, перезапуск не нужен. На Mac это может занять до 5 минут.

Панель показывает, что нашлось на машине: **Раннеры** → имя машины → **Возможности**.

![Карточка «Возможности»: версии claude, codex, git и docker на машине](shot:runner-tools)

## Задача остановилась: «CLI агента не работает: лимит или вход»

1. Откройте **Машины → Раннеры** и нужную машину. В блоке **Лимиты CLI** видно, сколько подписки израсходовано и когда лимит
   обновится.
2. Дело в лимите? Подождите. После обновления задача продолжится сама.
3. Закончился вход? Выполните его на машине ещё раз. Затем откройте в панели **Агенты** и нажмите рядом с программой
   кнопку о том, что она снова готова.
