// KIN-567: what an element really gets once every rule of the app has had its say. direction.test.ts reads single
// declarations, so it cannot see a later or a stronger rule win over the one it reads.
import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { drawStates } from "../gallery/states";
import { Button, IconButton } from "../ui/Button";
import { baseCss } from "./baseCss";

let sheet: HTMLStyleElement;
beforeEach(() => {
  sheet = document.createElement("style");
  sheet.textContent = baseCss();
  document.head.append(sheet);
  drawStates([sheet.sheet!]);
});
afterEach(() => sheet.remove());

const read = (el: Element) => {
  const s = getComputedStyle(el);
  return { color: s.getPropertyValue("color"), background: s.getPropertyValue("background-color") || s.getPropertyValue("background"), ring: s.getPropertyValue("box-shadow") };
};

const style = (name: string) => read(screen.getByRole("button", { name }));
/** What a plain element gets from these declarations: the tokens resolved the same way. */
const plain = (css: string) => {
  const el = document.createElement("i");
  el.style.cssText = css;
  document.body.append(el);
  const got = read(el);
  el.remove();
  return got;
};

describe("the switches of the header", () => {
  it("off is muted, on is a raised thumb with a ring, hovered or not", () => {
    render(
      <div className="button-track">
        <IconButton label="Off" icon={null} aria-pressed={false} />
        <IconButton label="On" icon={null} aria-pressed />
        <IconButton label="On, hovered" icon={null} aria-pressed data-show="hover" />
        <Button variant="ghost" aria-pressed={false}>Word</Button>
      </div>,
    );
    const off = plain("color: var(--muted)").color;
    const on = plain("color: var(--text); background: var(--thumb); box-shadow: inset 0 0 0 1px var(--muted), var(--shadow-thumb)");
    expect(off).not.toBe(on.color);
    expect([style("Off").color, style("Word").color]).toEqual([off, off]);
    expect(on.ring).not.toBe("");
    expect([style("On"), style("On, hovered")]).toEqual([on, on]);
  });
});

describe("the title of a thing in a list", () => {
  it("is plain at rest and underlined under the pointer, in the gallery too", () => {
    render(<><a href="#a" className="row-link">Rest</a><a href="#b" className="row-link" data-show="hover">Hovered</a></>);
    const line = (name: string) => { const s = getComputedStyle(screen.getByRole("link", { name })); return s.getPropertyValue("text-decoration") || s.getPropertyValue("text-decoration-line"); };
    expect(line("Rest")).toContain("none");
    expect(line("Hovered")).not.toContain("none");
  });
});
