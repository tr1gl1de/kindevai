/* eslint-disable no-underscore-dangle -- xterm's private internals: it has no public way to style cells (KIN-205) */
import { describe, expect, it, vi } from "vitest";
import { styleCellsThroughCssom } from "./cellStyles";

// KIN-205: xterm 6's DOM renderer gives truecolor cells their colours with setAttribute("style", …)
// (DomRendererRowFactory._addStyle); the CSP (no 'unsafe-inline') refuses style attributes, so the colours were lost
// and the browser logged an error per cell. The same declarations through the CSSOM are not subject to the CSP.

/** xterm's row factory as it ships: the only place xterm writes a style attribute. */
class RowFactory {
  _addStyle(el: HTMLElement, style: string) {
    el.setAttribute("style", `${el.getAttribute("style") || ""}${style};`);
  }
}

function terminalWith(factory: unknown) {
  return { _core: { _renderService: { _renderer: { value: { _rowFactory: factory } } } } };
}

describe("styleCellsThroughCssom", () => {
  it("applies a truecolor cell's colours without writing a style attribute", () => {
    class Factory extends RowFactory {}
    const factory = new Factory();
    expect(styleCellsThroughCssom(terminalWith(factory))).toBe(true);
    const span = document.createElement("span");
    const setAttribute = vi.spyOn(span, "setAttribute");
    factory._addStyle(span, "color:#ff7900");
    factory._addStyle(span, "background-color:#2e5bff");
    expect(setAttribute).not.toHaveBeenCalled();
    expect(span.style.color).toBe("rgb(255, 121, 0)");
    expect(span.style.backgroundColor).toBe("rgb(46, 91, 255)");
  });

  it("covers every row factory of that class, a renderer created later included", () => {
    class Factory extends RowFactory {}
    styleCellsThroughCssom(terminalWith(new Factory()));
    styleCellsThroughCssom(terminalWith(new Factory())); // a second terminal: no double patching
    const span = document.createElement("span");
    const setAttribute = vi.spyOn(span, "setAttribute");
    new Factory()._addStyle(span, "color:#010203");
    expect(setAttribute).not.toHaveBeenCalled();
    expect(span.style.color).toBe("rgb(1, 2, 3)");
  });

  it("changes nothing when xterm's internals are not the expected ones", () => {
    expect(styleCellsThroughCssom({})).toBe(false);
    expect(styleCellsThroughCssom(terminalWith({}))).toBe(false);
    expect(styleCellsThroughCssom(null)).toBe(false);
  });
});
