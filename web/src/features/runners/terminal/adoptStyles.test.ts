import { describe, expect, it } from "vitest";
import { adoptInlineStyles } from "./adoptStyles";

// The CSP blocks xterm's runtime <style> elements; their rules are mirrored into adopted stylesheets instead.
describe("adoptInlineStyles", () => {
  it("mirrors <style> elements under the root, follows their changes and removes them on cleanup", async () => {
    if (!("adoptedStyleSheets" in document)) return; // jsdom without constructable stylesheets: nothing to adopt
    const root = document.createElement("div");
    document.body.append(root);
    const style = document.createElement("style");
    style.textContent = ".a { color: red; }";
    root.append(style);
    const stop = adoptInlineStyles(root);
    const rules = () => document.adoptedStyleSheets.flatMap((s) => [...s.cssRules].map((r) => r.cssText));
    expect(rules()).toEqual([".a { color: red; }"]);
    style.textContent = ".b { color: blue; }";
    await Promise.resolve();
    expect(rules()).toEqual([".b { color: blue; }"]);
    stop();
    expect(document.adoptedStyleSheets).toEqual([]);
    root.remove();
  });
});
