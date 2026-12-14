// KIN-333: the gallery is complete, readable in both languages, and draws states from the app's own rules.
import { readFileSync } from "node:fs";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { LAYERS } from "../test/layers";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Gallery } from "./Gallery";
import { drawStates } from "./states";

afterEach(() => {
  document.documentElement.removeAttribute("style");
  delete document.documentElement.dataset.theme;
});

describe("gallery", () => {
  it("shows every atom", () => {
    const code = readFileSync("src/gallery/Gallery.tsx", "utf8");
    expect(LAYERS.atom.filter((a) => !code.includes(`from "../ui/${a}"`))).toEqual([]);
  });

  it.each([["en", "Atoms"], ["ru", "Атомы"]] as const)("reads well in %s", async (lang, title) => {
    const { container } = await renderWithI18n(<Gallery />, lang);
    expect(screen.getByRole("heading", { level: 1, name: title })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("switches the theme, Telegram's colours included, and back", async () => {
    const root = document.documentElement;
    const user = userEvent.setup();
    await renderWithI18n(<Gallery />);
    await user.click(screen.getByRole("radio", { name: "Telegram dark" }));
    expect(root.dataset.theme).toBe("dark");
    expect(root.style.getPropertyValue("--tg-theme-bg-color")).toBe("#212121");
    await user.click(screen.getByRole("radio", { name: "Light" }));
    expect(root.dataset.theme).toBe("light");
    expect(root.style.getPropertyValue("--tg-theme-bg-color")).toBe("");
    await user.click(screen.getByRole("radio", { name: "System" }));
    expect(root.dataset.theme).toBeUndefined();
  });

  it("repeats the rules of a state for data-show, in their place", () => {
    const style = document.createElement("style");
    style.textContent = ".a:hover:not(:disabled) { color: red } .b { color: blue } @media screen { .c:focus-visible, .d:active { color: green } }";
    document.head.append(style);
    try {
      drawStates([style.sheet!]);
      const text = (rules: CSSRuleList) => [...rules].map((r) => ("selectorText" in r ? (r as CSSStyleRule).selectorText : "@"));
      expect(text(style.sheet!.cssRules)).toEqual([".a:hover:not(:disabled)", '.a[data-show~="hover"]:not(:disabled)', ".b", "@"]);
      expect(text((style.sheet!.cssRules[3] as CSSMediaRule).cssRules)).toEqual([".c:focus-visible, .d:active", '.c[data-show~="focus-visible"], .d[data-show~="active"]']);
    } finally {
      style.remove();
    }
  });
});
