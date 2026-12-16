// KIN-333: the gallery is complete, readable in both languages, and draws states from the app's own rules.
import { readFileSync } from "node:fs";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { LAYERS } from "../test/layers";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Gallery } from "./Gallery";
import { drawStates } from "./states";

afterEach(() => {
  history.replaceState(null, "", "/");
  document.documentElement.removeAttribute("style");
  delete document.documentElement.dataset.theme;
  delete document.documentElement.dataset.density;
});

describe("gallery", () => {
  it.each([["atom", "Atoms"], ["molecule", "Molecules"], ["organism", "Organisms"]] as const)("shows every %s", (layer, page) => {
    const code = readFileSync(`src/gallery/${page}.tsx`, "utf8");
    expect(LAYERS[layer].filter((a) => !code.includes(`from "../ui/${a}"`))).toEqual([]);
  });

  it.each([
    ["en", "atoms", "Atoms"], ["ru", "atoms", "Атомы"], ["en", "molecules", "Molecules"], ["ru", "molecules", "Молекулы"],
    ["en", "icons", "Icons"], ["ru", "icons", "Иконки"], ["en", "navigation", "Navigation"], ["ru", "navigation", "Навигация"], ["en", "organisms", "Organisms"], ["ru", "organisms", "Организмы"],
  ] as const)("reads well in %s: %s", async (lang, layer, title) => {
    history.replaceState(null, "", `?layer=${layer}`);
    const { container } = await renderWithI18n(<MemoryRouter><Gallery /></MemoryRouter>, lang);
    expect(screen.getByRole("heading", { level: 1, name: title })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("finds an icon by its meaning in either language", async () => {
    history.replaceState(null, "", "?layer=icons");
    const user = userEvent.setup();
    await renderWithI18n(<MemoryRouter><Gallery /></MemoryRouter>);
    const find = screen.getByRole("textbox", { name: "Find an icon by its meaning" });
    await user.type(find, "ветка");
    expect(screen.getByText("branchIcon")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Icons found: 1");
    await user.clear(find);
    await user.type(find, "zzz");
    expect(screen.getByText(/^No icon has this meaning/)).toBeInTheDocument();
  });

  it("names every section in the menu without words, for a screen reader too", async () => {
    history.replaceState(null, "", "?layer=navigation");
    await renderWithI18n(<MemoryRouter><Gallery /></MemoryRouter>);
    const rail = screen.getByRole("navigation", { name: /^Icons alone/ });
    expect(within(rail).getAllByRole("link").map((a) => a.textContent)).toEqual(
      ["Overview", "Waiting for you", "Board", "Tasks", "Projects", "Machines", "GitHub runners", "Agents", "Settings"],
    );
  });

  it("switches the theme, Telegram's colours included, and back", async () => {
    const root = document.documentElement;
    const user = userEvent.setup();
    await renderWithI18n(<MemoryRouter><Gallery /></MemoryRouter>);
    await user.click(screen.getByRole("radio", { name: "Telegram dark" }));
    expect(root.dataset.theme).toBe("dark");
    expect(root.style.getPropertyValue("--tg-theme-bg-color")).toBe("#212121");
    await user.click(screen.getByRole("radio", { name: "Light" }));
    expect(root.dataset.theme).toBe("light");
    expect(root.style.getPropertyValue("--tg-theme-bg-color")).toBe("");
    await user.click(screen.getByRole("radio", { name: "System" }));
    expect(root.dataset.theme).toBeUndefined();
  });

  it("opens another layer and keeps it in the address", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<MemoryRouter><Gallery /></MemoryRouter>);
    await user.click(screen.getByRole("radio", { name: "Molecules" }));
    expect(screen.getByRole("heading", { level: 1, name: "Molecules" })).toBeInTheDocument();
    expect(location.search).toBe("?layer=molecules");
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

  // KIN-431
  it("switches the density to compact and back", async () => {
    const root = document.documentElement;
    const user = userEvent.setup();
    await renderWithI18n(<MemoryRouter><Gallery /></MemoryRouter>);
    expect(root.dataset.density).toBeUndefined();
    await user.click(screen.getByRole("radio", { name: "Compact" }));
    expect(root.dataset.density).toBe("compact");
    await user.click(screen.getByRole("radio", { name: "Comfortable" }));
    expect(root.dataset.density).toBeUndefined();
  });

  it("defines compact density as tokens that keep touch targets", () => {
    const css = readFileSync("src/styles/tokens.css", "utf8");
    expect(css).toMatch(/@media \(pointer: fine\)\s*{\s*\[data-density="compact"\]/);
    expect(css).toContain("--control-h: 32px");
  });
});
