import { test, type Locator, type Page } from "@playwright/test";
import { writeFileSync } from "node:fs";
import { conceptAt } from "./page";

// An expert walk, not a test with people: the same five jobs in today's app and in both variants at 1440 x 900, by the shortest way
// we know. It counts clicks, the pointer's way between them, scrolling and views; `leaves` is a trip to GitHub, counted by hand.
interface Sum {
  clicks: number;
  way: number;
  scroll: number;
  views: number;
  leaves: number;
}

class Walk {
  sum: Sum = { clicks: 0, way: 0, scroll: 0, views: 1, leaves: 0 };
  private at = { x: 720, y: 450 };
  private readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }
  /** How far the thing is from being in view, in whatever scrolls. */
  async see(target: Locator) {
    const it = target.first();
    await it.waitFor();
    await this.page.waitForTimeout(800); // data that still loads, and the 600 ms guard of a decision
    const before = (await it.boundingBox())!;
    await it.scrollIntoViewIfNeeded();
    const after = (await it.boundingBox())!;
    this.sum.scroll += Math.round(Math.abs(after.y - before.y));
    return after;
  }
  async click(target: Locator) {
    const box = await this.see(target);
    const to = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
    this.sum.way += Math.round(Math.hypot(to.x - this.at.x, to.y - this.at.y));
    this.at = to;
    const from = this.page.url();
    this.sum.clicks++;
    await target.first().click();
    await this.page.waitForTimeout(400);
    if (this.page.url() !== from) this.sum.views++;
  }
}

type Job = (w: Walk, p: Page) => Promise<void>;
const JOBS: Record<string, { now: Job; a: Job; b: Job }> = {
  "1. Утро: продолжить вчерашнюю проверку": {
    now: async (w, p) => w.click(p.getByRole("link", { name: /Проверить слияние.*Backfill/ })),
    a: async (w, p) => w.click(p.getByRole("link", { name: "Продолжить" })),
    b: async (w, p) => void (await w.see(p.getByRole("heading", { level: 1, name: /Backfill/ }))),
  },
  "2. Новая задача: от начала до запуска плана": {
    now: async (w, p) => {
      await w.click(p.getByRole("link", { name: "Задачи", exact: true }));
      await w.click(p.getByRole("main").getByRole("button", { name: "Новая задача" }));
      await p.getByLabel("Название").fill("Показывать комиссию до оплаты");
      await w.click(p.getByRole("button", { name: "Создать задачу" }));
      await w.see(p.getByRole("button", { name: /план/i }));
      w.sum.clicks++; // the plan's button: not pressed, so the demo's data stay as they are
    },
    a: newTask,
    b: newTask,
  },
  "3. Агент работает: что делает сейчас и что уже изменил": {
    now: async (w, p) => {
      await w.click(p.getByRole("main").getByRole("link", { name: "Add Apple Pay to checkout" }));
      await w.click(p.getByRole("tab", { name: "Шаги" }));
      await w.click(p.getByRole("main").getByText(/Попытка 1 .*/).last());
      w.sum.leaves = 1; // the text of the changes is only on GitHub
    },
    a: async (w, p) => {
      await w.click(p.getByRole("navigation", { name: "Открытые задачи" }).getByRole("link", { name: "Add Apple Pay to checkout" }));
      await w.see(p.getByText("Кнопка в списке способов оплаты"));
      await w.see(p.getByRole("heading", { name: "src/checkout/PaymentMethods.tsx" }));
    },
    b: async (w, p) => {
      await w.click(p.getByRole("region", { name: "Что происходит" }).getByRole("link", { name: /Add Apple Pay/ }));
      await w.see(p.getByText("Кнопка в списке способов оплаты"));
      await w.see(p.getByRole("heading", { name: "src/checkout/PaymentMethods.tsx" }));
    },
  },
  "4. Проверка: прочесть изменения и решить": {
    now: async (w, p) => {
      await w.click(p.getByRole("link", { name: /Проверить слияние.*Backfill/ }));
      await w.click(p.getByRole("link", { name: "Открыть задачу" }));
      await w.see(p.getByRole("link", { name: /PR #178/ }));
      w.sum.clicks++; // the pull request on GitHub
      w.sum.leaves = 1;
      await p.goBack();
      await w.see(p.getByRole("button", { name: /^Одобрить/ }));
      w.sum.clicks++;
    },
    a: async (w, p) => {
      await w.click(p.getByRole("link", { name: "Продолжить" }));
      await w.click(p.getByLabel("Просмотрено").last());
      await w.click(p.getByRole("button", { name: "Слить в dev" }));
    },
    b: async (w, p) => {
      await w.click(p.getByLabel("Просмотрено").last());
      await w.click(p.getByRole("button", { name: "Слить в dev" }));
    },
  },
  "5. Почему стоит: найти причину и сдвинуть с места": {
    now: async (w, p) => {
      await w.click(p.getByRole("link", { name: /^Блокеры/ }));
      await w.click(p.getByRole("link", { name: "Settle payouts in the merchant's currency", exact: true }));
      await w.see(p.getByText("GitHub отклонил слияние"));
      w.sum.clicks++; // the pull request on GitHub: the conflict is resolved there
      w.sum.leaves = 1;
    },
    a: async (w, p) => {
      await w.click(p.getByRole("main").getByRole("link", { name: /Settle payouts.*Не слилось/ }));
      await w.click(p.getByRole("button", { name: "Объединить оба правила" }));
    },
    b: async (w, p) => {
      await w.click(p.getByRole("region", { name: "Что происходит" }).getByRole("link", { name: /Settle payouts/ }));
      await w.click(p.getByRole("button", { name: "Объединить оба правила" }));
    },
  },
};

async function newTask(w: Walk, p: Page) {
  await w.click(p.getByRole("link", { name: "Новая задача" }));
  await p.getByLabel("Название").fill("Показывать комиссию до оплаты");
  await w.click(p.getByRole("button", { name: "Создать задачу" }));
  await w.click(p.getByRole("button", { name: "Составить план" }));
}

test("counts the five jobs", async ({ browser, baseURL }) => {
  test.setTimeout(240_000);
  const context = await browser.newContext({ baseURL, viewport: { width: 1440, height: 900 }, locale: "ru", reducedMotion: "reduce" });
  await context.request.post("/api/auth/login", { data: { login: "demo", password: "kindevai-demo" } });
  await context.addInitScript(() => localStorage.setItem("kindevai.locale", "ru"));
  const rows: string[] = ["| Дело | Что считаем | Сейчас | А | Б |", "|---|---|---|---|---|"];
  const total = { now: zero(), a: zero(), b: zero() };
  for (const [name, job] of Object.entries(JOBS)) {
    const got = {} as Record<"now" | "a" | "b", Sum>;
    for (const who of ["now", "a", "b"] as const) {
      const page = await context.newPage();
      await page.goto(who === "now" ? "/" : conceptAt(who, "/"));
      const walk = new Walk(page);
      await job[who](walk, page);
      got[who] = walk.sum;
      for (const k of KEYS) total[who][k] += walk.sum[k];
      await page.close();
    }
    for (const k of KEYS) rows.push(`| ${k === "clicks" ? name : ""} | ${WORDS[k]} | ${got.now[k]} | ${got.a[k]} | ${got.b[k]} |`);
  }
  for (const k of KEYS) rows.push(`| ${k === "clicks" ? "**Всего**" : ""} | ${WORDS[k]} | ${total.now[k]} | ${total.a[k]} | ${total.b[k]} |`);
  console.log(rows.join("\n"));
  if (process.env.CONCEPT_WALK) writeFileSync(process.env.CONCEPT_WALK, rows.join("\n") + "\n");
  await context.close();
});

const WORDS = { clicks: "клики", way: "путь мыши, px", scroll: "прокрутка, px", views: "экраны", leaves: "уходы на GitHub" } as const;
const KEYS = Object.keys(WORDS) as (keyof Sum)[];
function zero(): Sum {
  return { clicks: 0, way: 0, scroll: 0, views: 0, leaves: 0 };
}
