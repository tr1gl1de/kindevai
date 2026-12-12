---
title: Kindevai
hide:
  - navigation
  - toc
---

# Kindevai { .kv-sr-only }

<div class="kv-hero" markdown>
![Kindevai](assets/lockup-light.svg#only-light)
![Kindevai](assets/lockup-dark.svg#only-dark)
<p class="kv-tagline">Коллективный интеллект. Индивидуальная забота.</p>
</div>

**Kindevai** — self-hosted платформа, которая превращает задачи YouTrack в изменения кода. Работу делают AI CLI
(Claude Code, Codex) на **ваших собственных раннерах** по **вашим правилам согласования**, и каждое изменение
приходит проверенным пул-реквестом в `dev` — никогда в `main`.

[Быстрый старт :material-rocket-launch:](quick-start.md){ .md-button .md-button--primary }
[Как это работает :material-cog-outline:](how-it-works.md){ .md-button }

## За 30 секунд

1. **Поставьте тег** задаче в YouTrack (`kindevai`) — или создайте задачу в панели.
2. **ИИ-планировщик** читает задачу и связанные статьи Knowledge Base и предлагает план с уровнем риска.
3. **Вы согласуете** рискованные планы (L2/L3); планы с низким риском (L0/L1) идут дальше по политике.
4. **Исполнитель** пишет код на раннере в изолированном git worktree; запускаются тесты репозитория;
   **независимый ревьюер** (по возможности другой CLI) проверяет diff.
5. Открывается **пул-реквест в `dev`**; красный CI возвращается агенту, зелёный вливается по политике или после
   вашего согласования. Ход работы виден в YouTrack и в Telegram.

## Архитектура

```mermaid
flowchart LR
  subgraph you["Вы"]
    B["Браузер / Telegram Mini App"]
  end
  subgraph cp["Control Plane — один Go-процесс, 1 vCPU / 1 ГБ"]
    API["HTTP API + веб-интерфейс"]
    DB[("SQLite (WAL)")]
    OB["Надёжные inbox / outbox"]
  end
  subgraph runners["Раннеры — ваши машины"]
    R1["ai-runner + AI CLI<br/>git worktrees, песочница"]
    R2["ai-runner --ci-workloads<br/>раннеры GitHub Actions"]
  end
  YT["YouTrack"]
  GH["GitHub (App)"]
  TG["Telegram"]
  B -- HTTPS --> API
  API --- DB
  API --- OB
  OB <--> YT
  OB <--> GH
  OB --> TG
  R1 -- "исходящий WSS" --> API
  R2 -- "исходящий WSS" --> API
  R1 -- "git push (короткоживущий токен)" --> GH
```

<div class="grid cards" markdown>

-   :material-server:{ .lg } **Control Plane**

    Один бинарник на Go со встроенным React-интерфейсом и SQLite в режиме WAL. Без PostgreSQL, Redis и очередей.
    Работает на VPS с 1 vCPU / 1 ГБ.

-   :material-robot-outline:{ .lg } **Раннеры**

    Go-демон на Linux, WSL2 или macOS. Сам подключается **наружу** к Control Plane по WSS — без входящих портов — и
    запускает AI CLI в git worktrees, на Linux — в строгой сетевой песочнице.

-   :material-shield-check-outline:{ .lg } **Ограждения**

    Политика согласований, проверка scope, независимое ревью, CI-гейт и жёсткий запрет записи в `main`/`master` в коде.

-   :material-cellphone:{ .lg } **Где угодно**

    Тот же интерфейс работает как Telegram Mini App; алерты и согласования приходят в Telegram. Английский и русский.

</div>

## Куда дальше

| Хочу… | Читать |
|---|---|
| Попробовать на своей машине за 5 минут | [Быстрый старт](quick-start.md) |
| Развернуть на сервере с HTTPS | [Установка](installation.md) |
| Добавить машину, которая делает работу | [Подключение раннеров](runners.md) |
| Понять процесс и модель безопасности | [Как это работает](how-it-works.md), [Модель безопасности](security.md) |
| Подключить GitHub, YouTrack, Telegram | [GitHub App](github.md), [Установка → YouTrack](installation.md#connect-youtrack), [Telegram](telegram.md) |
| Вести задачи на доске | [Канбан-доска](board.md) |
| Узнать, что застряло и что запустится дальше | [Блокеры и очередь агентов](blockers.md) |
| Держать раннеры GitHub Actions на своих серверах | [Раннеры GitHub Actions](github-runners.md) |
| Найти флаг или переменную | [Справочник настроек](configuration.md) |
| Обновить, сделать бэкап, восстановить | [Обновление и бэкапы](upgrading.md) |
| Решить проблему | [Проблемы и FAQ](troubleshooting.md) |

!!! note "Статус"
    Kindevai в активной разработке. Код и полный README — на [GitHub](https://github.com/tr1gl1de/kindevai); этот
    сайт — руководство оператора. Сайт собирается из ветки `dev`, поэтому самые новые возможности могут появиться в
    релизе чуть позже.
