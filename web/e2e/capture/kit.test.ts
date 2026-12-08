import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  CHARCOAL,
  HONEY,
  esc,
  fillNotice,
  heroFile,
  heroHtml,
  heroes,
  miniApp,
  miniAppHtml,
  palette,
  telegramHtml,
  variants,
  type Assets,
  type Notice,
} from "./kit";

// KIN-166: the presentation kit's own helpers (run by `make test`, not by Playwright).

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../..");
const golden = JSON.parse(
  readFileSync(path.join(repo, "internal/alerts/domain/testdata/demo-capture-notice.golden.json"), "utf8"),
) as Record<"en" | "ru", Notice>;

const assets: Assets = {
  lockup: { light: "data:image/svg+xml;base64,TElHSFQ=", dark: "data:image/svg+xml;base64,REFSSw==" },
  avatar: "data:image/svg+xml;base64,QVZBVEFS",
  fontCss: "@font-face{font-family:\"Nunito Sans Variable\";src:url(data:font/woff2;base64,Rk9OVA==)}",
};

describe("the kit's shots", () => {
  it("cover the hero screens the issue names, in light and dark, English and Russian", () => {
    expect(heroes.map((h) => h.key)).toEqual(["overview", "task-merged", "runner-limits", "approvals"]);
    expect(miniApp.paths).toHaveLength(2);
    expect(variants).toEqual([
      { theme: "light", lang: "en" },
      { theme: "light", lang: "ru" },
      { theme: "dark", lang: "en" },
      { theme: "dark", lang: "ru" },
    ]);
    expect(heroFile("overview", "dark", "ru")).toBe("overview-dark-ru.png");
  });

  it("have a caption in both languages", () => {
    for (const c of [...heroes.map((h) => h.caption), miniApp.caption]) {
      expect(c.en.trim()).not.toBe("");
      expect(c.ru).toMatch(/[а-яё]/i);
    }
  });
});

describe("frames", () => {
  it("put a shot on the brand ground with the theme's lockup and a Honey accent", () => {
    const light = heroHtml(assets, "light", "en", "Caption", "data:image/png;base64,U0hPVA==");
    expect(light).toContain(palette.light.ground);
    expect(light).toContain(assets.lockup.light);
    expect(light).toContain(HONEY);
    expect(light).toContain("Collective intelligence. Individual care.");
    const dark = heroHtml(assets, "dark", "ru", "Подпись", "data:image/png;base64,U0hPVA==");
    expect(dark).toContain(palette.dark.ground);
    expect(dark).toContain(assets.lockup.dark);
    expect(dark).toContain("Коллективный интеллект. Индивидуальная забота.");
  });

  it("load nothing from the network: every asset is embedded", () => {
    const pages = [
      heroHtml(assets, "light", "en", "x", "data:image/png;base64,AA=="),
      miniAppHtml(assets, "dark", "ru", "x", ["data:image/png;base64,AA==", "data:image/png;base64,AA=="]),
      telegramHtml(assets, "en", golden.en),
      telegramHtml(assets, "ru", golden.ru, "data:image/png;base64,AA=="),
    ];
    for (const html of pages) {
      expect(html).not.toMatch(/(?:src|href)="(?!data:)/);
      expect(html).not.toMatch(/url\((?!data:)/);
      expect(html).toContain(CHARCOAL);
    }
  });

  it("escape text", () => {
    expect(esc(`<b a="1">&'`)).toBe("&lt;b a=&quot;1&quot;&gt;&amp;&#39;");
    expect(heroHtml(assets, "light", "en", "<script>", "data:,")).not.toContain("<script>");
  });
});

describe("the Telegram notification", () => {
  it("is the bot's own message (golden file checked by the Go renderer) with the run's values", () => {
    const n = fillNotice(golden.en, { title: "Show a receipt link after payment", project: "Acme Payments", pr: 105 });
    expect(n.text).toBe(
      "Show a receipt link after payment\nProject: Acme Payments\n• Merged into dev: the task is done.\n• Pull request #105 opened into dev.",
    );
    expect(n.button).toBe("Open task");
    const ru = fillNotice(golden.ru, { title: "T", project: "P", pr: 7 });
    expect(ru.text).not.toMatch(/\{(title|project|pr)\}/);
    expect(ru.button).toBe("Открыть задачу");
  });

  it("shows the message with its button, then the opened Mini App", () => {
    const chat = telegramHtml(assets, "en", fillNotice(golden.en, { title: "T", project: "P", pr: 1 }));
    expect(chat).toContain('id="open"');
    expect(chat).toContain("Open task");
    const opened = telegramHtml(assets, "en", golden.en, "data:image/png;base64,T1BFTg==");
    expect(opened).toContain("data:image/png;base64,T1BFTg==");
    expect(opened).not.toContain('id="open"');
  });
});

describe("the kit's README", () => {
  it("lists every shot and the recording, in English and Russian, and the root READMEs link it", () => {
    for (const file of ["README.md", "README.ru.md"]) {
      const doc = readFileSync(path.join(repo, "docs", "demo", file), "utf8");
      for (const key of [...heroes.map((h) => h.key), miniApp.key]) expect(doc, file).toContain(`\`${key}-*.png\``);
      expect(doc, file).toContain("core-flow-en.webm");
      expect(doc, file).toContain("make demo-capture");
      expect(readFileSync(path.join(repo, file), "utf8"), `root ${file}`).toContain(`(docs/demo/${file})`);
    }
  });
});
