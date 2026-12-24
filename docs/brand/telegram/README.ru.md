# Оформление бота в Telegram

[English version](README.md) · [← Установка](../../guide/installation.ru.md)

По желанию оформите бота в стиле Kindevai. Эти настройки хранит BotFather, платформа их не меняет; файлы лежат в
`docs/brand/telegram/`:
- `/setuserpic` → ваш бот → отправьте `docs/brand/telegram/bot-avatar-640.png` как фото (Telegram обрезает его по
  кругу, знак остаётся внутри).
- `/setname` → `en.name` (`Kindevai`); `/setabouttext` → `en.short_description` и `/setdescription` → `en.description` из
  `docs/brand/telegram/bot-profile.json`.
- Фото Mini App: `/newapp` (шаг 2) просит картинку 640×360, позже — `/myapps` → ваш Mini App → **Edit Photo** (в некоторых версиях BotFather — в **Edit App**);
  отправьте `docs/brand/telegram/miniapp-photo-640x360.png`.
- BotFather задаёт тексты по умолчанию — для всех языков без собственных. Чтобы пользователи с русским Telegram
  видели русские, вызовите Bot API сами из корня репозитория (нужны `curl` и `jq`; токен попадает в curl через
  stdin и не остаётся ни в истории shell, ни в списке процессов; каждый вызов печатает `true`):

  ```bash
  read -rs BOT_TOKEN; P=docs/brand/telegram/bot-profile.json
  for f in Name:name ShortDescription:short_description Description:description; do
    printf 'url = "https://api.telegram.org/bot%s/setMy%s"\n' "$BOT_TOKEN" "${f%%:*}" |
      curl -sS -K - --data-urlencode language_code=ru \
        --data-urlencode "${f#*:}=$(jq -er ".ru.${f#*:}" "$P")" | jq -e .ok
  done
  ```
