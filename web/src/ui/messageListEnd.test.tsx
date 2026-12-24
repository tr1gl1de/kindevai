// KIN-633: who is at the end of a chat stays there whatever changes its size, and who scrolled up is never moved. The
// order in which a browser lays out, tells of a scroll and tells the size observers is in the test's hands here.
import { act, fireEvent, screen } from "@testing-library/react";
import { I18nextProvider } from "react-i18next";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { MessageList, type ChatMessage } from "./MessageList";

const talk: ChatMessage[] = [
  { id: "1", author: "user", text: "Why two steps?" },
  { id: "2", author: "agent", text: "Because the API goes first.", streaming: true },
];

let observers: (() => void)[] = [];
beforeEach(() => {
  observers = [];
  vi.stubGlobal("ResizeObserver", class {
    constructor(private readonly tell: () => void) {}
    observe() { if (!observers.includes(this.tell)) observers.push(this.tell); }
    disconnect() { observers = observers.filter((x) => x !== this.tell); }
  });
});
afterEach(() => vi.unstubAllGlobals());

/** A box that scrolls as a browser's does: a position past the end is cut to it when the box is laid out. */
async function chat() {
  const { i18n, rerender } = await renderWithI18n(<MessageList label="Chat" messages={talk} />);
  const el = screen.getByRole("log", { name: "Chat" });
  const box = { content: 3000, height: 1000 };
  let top = 0;
  let told = 0;
  let past = 0;
  const end = () => Math.max(0, box.content - box.height);
  Object.defineProperties(el, {
    scrollHeight: { configurable: true, get: () => box.content },
    clientHeight: { configurable: true, get: () => box.height },
    scrollTop: { configurable: true, get: () => top + past, set: (to: number) => { top = Math.min(Math.max(0, to), end()); } },
  });
  const c = {
    /** The layout changes: `height` of the list's box, `content` inside it. */
    lay({ height = 0, content = 0 }: Change) {
      box.height += height;
      box.content += content;
      top = Math.min(top, end());
    },
    tellScroll() {
      if (top !== told) { told = top; fireEvent.scroll(el); }
    },
    tellSize: () => act(() => observers.forEach((tell) => tell())),
    /** What a browser does in a frame, in its order. */
    frame() { c.tellScroll(); c.tellSize(); },
    draw: () => rerender(<I18nextProvider i18n={i18n}><MessageList label="Chat" messages={[...talk]} /></I18nextProvider>),
    /** Pulled past the end, as iOS allows; the box gives it back by itself. */
    pull(px: number) { past = px; },
    by(px: number) { el.scrollTop = top + px; },
    get top() { return top; },
    get toGo() { return end() - top; },
    get jump() { return screen.queryByRole("button", { name: "Jump to latest" }); },
    el,
  };
  c.frame();
  c.frame();
  expect(c.toGo).toBe(0);
  return c;
}
type Change = { height?: number; content?: number };

const changes: Record<string, Change> = {
  "keyboard opens": { height: -250 },
  "keyboard closes": { height: 250 },
  "tab bar comes": { height: -60 },
  "tab bar goes": { height: 60 },
  "banner comes": { height: -44 },
  "field grows": { height: -24 },
  "field empties": { height: 24 },
  "answer grows": { content: 180 },
  "late image": { content: 320 },
  "font arrives, lines fewer": { content: -70 },
  "bar and answer at once": { height: -60, content: 90 },
  "keyboard goes, fold closes": { height: 250, content: -120 },
};
const names = Object.keys(changes);

describe("at the end of a chat (KIN-633)", () => {
  // Between two changes: nothing (both in one frame, laid out in between), only the scroll told, only the size, both, a render.
  const between = { nothing: [], scroll: ["tellScroll"], size: ["tellSize"], frame: ["frame"], render: ["draw"] } as const;
  it.each(Object.keys(between) as (keyof typeof between)[])("stays there for any three changes in any order, told in between: %s", async (how) => {
    const c = await chat();
    for (const a of names) for (const b of names) for (const last of names) {
      // The box is one height again after the content was cut and grew without a word to anyone: nobody can tell that from a scroll.
      if (how === "nothing" && lostTrace([a, b, last])) continue;
      for (const name of [a, b, last]) {
        c.lay(changes[name]!);
        for (const step of between[how]) c[step]();
      }
      c.frame();
      c.frame();
      expect(c.toGo, `${a}, ${b}, ${last}`).toBe(0);
      expect(c.jump, `${a}, ${b}, ${last}`).toBeNull();
      // Back to the first sizes, quietly.
      const sum = (key: keyof Change) => [a, b, last].reduce((n, x) => n + (changes[x]![key] ?? 0), 0);
      c.lay({ height: -sum("height"), content: -sum("content") });
      c.frame();
      c.frame();
      expect(c.toGo).toBe(0);
    }
  });

  it("stays there when the box is back at its height before the size observer is told, and still lets a screen reader go up", async () => {
    const c = await chat();
    c.lay({ height: 60 });
    c.draw(); // placed in the taller box
    c.lay({ height: 100 });
    c.lay({ height: -160 }); // as high as the observer knows it
    c.tellScroll();
    expect(c.toGo).toBe(0);
    c.by(-120);
    c.tellScroll();
    expect(c.toGo).toBe(120);
    expect(c.jump).toBeInTheDocument();
  });

  // A fold inside a message shuts without the list being drawn, something measures the page, and the answer goes on.
  it.each([30, 120])("stays there when a fold shuts by %i px and the answer grows again before the size observer is told", async (px) => {
    const c = await chat();
    c.el.querySelector("article")!.setAttribute("data-shut", "");
    c.lay({ content: -px });
    await act(async () => {});
    c.lay({ content: 300 });
    c.frame();
    expect(c.toGo).toBe(0);
    expect(c.jump).toBeNull();
  });

  // Nobody can be told of it in between, and it looks just like a screen reader's scroll, which must count.
  it("known limit: loses the end when one script makes the box taller, measures it and puts it back", async () => {
    const c = await chat();
    c.lay({ height: 24 });
    c.lay({ height: -24 });
    c.frame();
    expect(c.toGo).toBe(24);
  });

  it("stays there when an answer grows while iOS lets the list spring back from past its end", async () => {
    const c = await chat();
    c.pull(20);
    c.draw();
    c.pull(0);
    c.lay({ content: 60 });
    c.frame();
    expect(c.toGo).toBe(0);
  });

  it("stays there when it is hidden and shown again", async () => {
    const c = await chat();
    c.lay({ height: -1000, content: -3000 }); // display: none
    c.frame();
    c.lay({ height: 1000, content: 3200 });
    c.frame();
    expect(c.toGo).toBe(0);
    expect(c.jump).toBeNull();
  });
});

/** All in one frame, a dip that leaves the box as it was. */
function lostTrace(three: string[]): boolean {
  let [height, content, least] = [0, 0, 0];
  for (const x of three) {
    height += changes[x]!.height ?? 0;
    content += changes[x]!.content ?? 0;
    least = Math.min(least, content - height);
  }
  return height === 0 && least < 0 && content - height > least;
}

describe("a reader who scrolled up in a chat (KIN-633)", () => {
  it.each([2, 5, 47, 300])("is not moved by what comes when %i px up", async (px) => {
    const c = await chat();
    c.by(-px);
    c.frame();
    const at = c.top;
    for (const name of ["answer grows", "late image", "tab bar comes", "banner comes", "answer grows"]) {
      c.lay(changes[name]!);
      c.frame();
      c.draw();
      expect(c.top, `after: ${name}`).toBe(at);
    }
    expect(c.jump).toBeInTheDocument(); // far enough by now
  });

  it("is offered no way back while the end is a few pixels away", async () => {
    const c = await chat();
    c.by(-5);
    c.frame();
    expect(c.jump).toBeNull();
  });

  // iOS goes on scrolling after the finger is gone: no touch any more, and the answer grows in between.
  it("is not caught by an answer that grows while the list glides on", async () => {
    const c = await chat();
    fireEvent.touchMove(c.el);
    let at = c.top;
    for (const px of [2, 6, 9, 5, 2, 1, 1]) {
      c.by(-px);
      at -= px;
      c.lay({ content: 30 });
      c.draw(); // before the browser has told of the scroll
      c.frame();
      expect(c.top).toBe(at);
    }
    expect(c.toGo).toBeGreaterThan(200);
  });

  it("gets away by less than a pixel a frame while an answer grows", async () => {
    const c = await chat();
    const at = c.top;
    for (let i = 0; i < 60; i++) {
      c.by(-0.7);
      c.lay({ content: 8 });
      c.draw();
      c.frame();
    }
    expect(c.top).toBeCloseTo(at - 42, 3);
    expect(c.jump).toBeInTheDocument();
  });

  it("is taken at their word when the scroll and an answer that grows come in one frame, without any input (a screen reader)", async () => {
    const c = await chat();
    c.by(-120);
    c.lay({ content: 40 });
    c.frame();
    expect(c.top).toBe(1880);
    expect(c.jump).toBeInTheDocument();
  });

  it.each([
    ["wheel", (el: HTMLElement) => fireEvent.wheel(el, { deltaY: -120 })],
    ["finger", (el: HTMLElement) => fireEvent.touchMove(el)],
    ["scrollbar", (el: HTMLElement) => fireEvent.pointerDown(el)],
    ["keys", (el: HTMLElement) => fireEvent.keyDown(el, { key: "PageUp" })],
    ["focus moved by the keyboard", (el: HTMLElement) => fireEvent.focusIn(el)],
  ])("is taken at their word when the box changes in the same frame: %s", async (_, input) => {
    const c = await chat();
    input(c.el);
    c.by(-120);
    c.lay({ height: -60 });
    c.frame();
    expect(c.top).toBe(1880);
    expect(c.jump).toBeInTheDocument();
  });

  it("is at the end again after scrolling there, and followed from then on", async () => {
    const c = await chat();
    c.by(-300);
    c.frame();
    expect(c.jump).toBeInTheDocument();
    c.by(280);
    c.frame();
    expect(c.jump).toBeNull();
    c.lay({ content: 200 });
    c.frame();
    expect(c.toGo).toBe(0);
  });

  it("stays at the line when the list is hidden and shown again", async () => {
    const c = await chat();
    c.by(-300);
    c.frame();
    c.lay({ height: -1000 });
    c.tellSize();
    c.lay({ height: 1000 });
    c.frame();
    expect(c.top).toBe(1700);
    expect(c.jump).toBeInTheDocument();
  });
});
