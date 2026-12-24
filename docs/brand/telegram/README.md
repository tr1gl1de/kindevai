# Telegram bot look

[Русская версия](README.ru.md) · [← Installation](../../guide/installation.md)

Optionally give the bot the Kindevai look. BotFather keeps these settings, so the platform never changes them;
the files are in `docs/brand/telegram/`:
- `/setuserpic` → your bot → send `docs/brand/telegram/bot-avatar-640.png` as a photo (Telegram crops it to a
  circle; the mark stays inside).
- `/setname` → `en.name` (`Kindevai`); `/setabouttext` → `en.short_description` and `/setdescription` → `en.description` from
  `docs/brand/telegram/bot-profile.json`.
- Mini App photo: `/newapp` (step 2) asks for a 640×360 image, later `/myapps` → your Mini App → **Edit Photo** (in some BotFather versions under **Edit App**);
  send `docs/brand/telegram/miniapp-photo-640x360.png`.
- BotFather sets the default texts, shown in every language without its own. To show the Russian ones to users
  with Russian Telegram, run the Bot API yourself from the repository root (needs `curl` and `jq`; the token goes
  to curl through stdin, so it stays out of the shell history and the process list; each call prints `true`):

  ```bash
  read -rs BOT_TOKEN; P=docs/brand/telegram/bot-profile.json
  for f in Name:name ShortDescription:short_description Description:description; do
    printf 'url = "https://api.telegram.org/bot%s/setMy%s"\n' "$BOT_TOKEN" "${f%%:*}" |
      curl -sS -K - --data-urlencode language_code=ru \
        --data-urlencode "${f#*:}=$(jq -er ".ru.${f#*:}" "$P")" | jq -e .ok
  done
  ```
