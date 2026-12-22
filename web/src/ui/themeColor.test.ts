// KIN-578: a theme picked in the user menu also colours the browser's bar, before the first paint too.
import { afterEach, beforeEach, describe, expect, it } from "vitest";
// oxlint-disable-next-line import/default -- Vite gives the file's text as the default export
import boot from "../../public/theme-boot.js?raw";
import { applyTheme, THEME_KEY } from "./theme";

const colours = () => [...document.querySelectorAll('meta[name="theme-color"]')].map((m) => m.getAttribute("content"));

beforeEach(() => {
  for (const [scheme, colour] of [["light", "#ffffff"], ["dark", "#242420"]]) {
    const meta = document.createElement("meta");
    Object.assign(meta, { name: "theme-color", content: colour, media: `(prefers-color-scheme: ${scheme})` });
    meta.setAttribute("media", `(prefers-color-scheme: ${scheme})`);
    document.head.append(meta);
  }
});
afterEach(() => {
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => m.remove());
  delete document.documentElement.dataset.theme;
  localStorage.clear();
});

describe("theme colour", () => {
  it("follows the chosen theme and returns to the system's", () => {
    applyTheme("dark");
    expect(colours()).toEqual(["#242420", "#242420"]);
    applyTheme("light");
    expect(colours()).toEqual(["#ffffff", "#ffffff"]);
    applyTheme("system");
    expect(colours()).toEqual(["#ffffff", "#242420"]);
  });

  it("is set before the first paint", () => {
    localStorage.setItem(THEME_KEY, "dark");
    // oxlint-disable-next-line typescript/no-implied-eval -- the classic script of index.html, run as the browser does
    new Function(boot)();
    expect(colours()).toEqual(["#242420", "#242420"]);
  });
});
