// KIN-686: a tab that only just fits lay under the fade of the row's end, so the current tab's word was half gone.
import { render } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Tabs } from "./Tabs";

const TAB = 100;
const ROW = 390;
const ids = ["a", "b", "c", "d", "e", "f"];

afterEach(() => {
  vi.restoreAllMocks();
  delete (Element.prototype as { scrollTo?: unknown }).scrollTo; // jsdom has none
});

/** Six tabs of 100 px in a row of 390 px that has scrolled to `from`; gives where the row goes for the tab. */
function placed(selected: string, from: number, count = ids.length): number | undefined {
  let to: number | undefined;
  const size = (prop: "scrollWidth" | "clientWidth", value: number) => vi.spyOn(Element.prototype, prop, "get").mockReturnValue(value);
  size("scrollWidth", TAB * count);
  size("clientWidth", ROW);
  vi.spyOn(Element.prototype, "scrollLeft", "get").mockReturnValue(from);
  Element.prototype.scrollTo = ((o: ScrollToOptions) => void (to = o.left)) as typeof Element.prototype.scrollTo;
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const i = [...document.querySelectorAll("[role=tab]")].indexOf(this);
    return i < 0 ? new DOMRect(0, 0, ROW, 32) : new DOMRect(i * TAB - from, 0, TAB, 32);
  });
  render(<Tabs label="Parts" selected={selected} onSelect={() => {}} tabs={ids.slice(0, count).map((id) => ({ id, label: id, content: null }))} />);
  return to;
}

it.each<[id: string, from: number, count: number, to: number | undefined, why: string]>([
  ["d", 0, 6, 42, "cut off by the end"],
  ["d", 20, 6, 42, "whole, but under the fade of the end"],
  ["b", 90, 6, 68, "whole, but under the fade of the start"],
  ["c", 0, 6, undefined, "clear of the fade"],
  ["f", 210, 6, undefined, "the last one at the end of the row, where nothing fades"],
  ["a", 0, 6, undefined, "the first one at the start"],
])("tab %s in a row at %i px of %i tabs goes to %s: %s", (id, from, count, to) => {
  expect(placed(id, from, count)).toBe(to);
});
