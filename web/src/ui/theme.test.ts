// KIN-157: the user menu's Theme choice (System / Light / Dark), remembered per browser and applied before first paint.
import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it } from "vitest";
import { applyTheme, readTheme, saveTheme, THEME_KEY } from "./theme";

describe("theme choice", () => {
  afterEach(() => {
    window.localStorage.clear();
    delete document.documentElement.dataset.theme;
  });

  it("follows the system until the user picks light or dark", () => {
    expect(readTheme()).toBe("system");
    saveTheme("light");
    expect(window.localStorage.getItem(THEME_KEY)).toBe("light");
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(readTheme()).toBe("light");
    saveTheme("system");
    expect(window.localStorage.getItem(THEME_KEY)).toBeNull();
    expect(document.documentElement.dataset.theme).toBeUndefined();
  });

  it("ignores an unknown stored value", () => {
    window.localStorage.setItem(THEME_KEY, "red;}");
    expect(readTheme()).toBe("system");
    const el = document.createElement("div");
    applyTheme(readTheme(), el);
    expect(el.dataset.theme).toBeUndefined();
    applyTheme("dark", el);
    expect(el.dataset.theme).toBe("dark");
  });

  it("is applied before the first paint by a same-origin classic script in <head>", () => {
    const web = `${process.cwd()}/`; // vitest runs in web/
    const head = readFileSync(`${web}index.html`, "utf8").split("</head>")[0];
    expect(head).toMatch(/<script src="\/theme-boot\.js"><\/script>/);
    const boot = readFileSync(`${web}public/theme-boot.js`, "utf8");
    expect(boot).toContain(THEME_KEY);
    window.localStorage.setItem(THEME_KEY, "dark");
    new Function(boot)();
    expect(document.documentElement.dataset.theme).toBe("dark");
    delete document.documentElement.dataset.theme;
    window.localStorage.setItem(THEME_KEY, "x");
    new Function(boot)();
    expect(document.documentElement.dataset.theme).toBeUndefined();
  });
});
