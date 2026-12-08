import { describe, expect, it } from "vitest";
import { openWithoutInlineStyles } from "./adoptStyles";

const rules = () => document.adoptedStyleSheets.flatMap((s) => [...s.cssRules].map((r) => r.cssText));

// KIN-203: xterm.js creates <style> elements at runtime; the CSP (no 'unsafe-inline') refuses them and the browser
// logs an error for each one. While xterm opens, a style element it asks for is an inert placeholder instead, whose
// rules apply through adopted (constructable) stylesheets, which the CSP does not restrict.
describe("openWithoutInlineStyles", () => {
  it("puts no <style> element in the document and applies the rules through adopted stylesheets", async () => {
    const root = document.createElement("div");
    document.body.append(root);
    let created: HTMLElement | undefined;
    const stop = openWithoutInlineStyles(root, () => {
      // What xterm does in Terminal.open: create a style element, attach it, fill it.
      created = document.createElement("style");
      root.append(created);
      created.textContent = ".a { color: red; }";
    });
    expect(document.querySelectorAll("style")).toHaveLength(0);
    expect(created).toBeDefined();
    expect(created!.hidden).toBe(true);
    await Promise.resolve();
    expect(rules()).toEqual([".a { color: red; }"]);
    created!.textContent = ".b { color: blue; }"; // a theme or size change rewrites the rules
    await Promise.resolve();
    expect(rules()).toEqual([".b { color: blue; }"]);
    stop();
    expect(rules()).toEqual([]);
    root.remove();
  });

  it("restores document.createElement after open, also when open throws", () => {
    const root = document.createElement("div");
    expect(() =>
      openWithoutInlineStyles(root, () => {
        throw new Error("boom");
      }),
    ).toThrow("boom");
    expect(Object.hasOwn(document, "createElement")).toBe(false);
    expect(document.createElement("style")).toBeInstanceOf(HTMLStyleElement);
    expect(document.createElement("div")).toBeInstanceOf(HTMLDivElement);
  });

  it("leaves other elements alone while xterm opens", () => {
    const root = document.createElement("div");
    let div: HTMLElement | undefined;
    const stop = openWithoutInlineStyles(root, () => {
      div = document.createElement("DIV");
    });
    expect(div).toBeInstanceOf(HTMLDivElement);
    stop();
  });
});
