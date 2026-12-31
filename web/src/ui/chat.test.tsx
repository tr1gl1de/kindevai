// KIN-429: the shared chat building blocks — the composer, the list of messages, a code block, folded activity and the
// actions of a message. What a real browser must show (keyboard, scrolling, the phone's keyboard) is in e2e/chat.e2e.ts.
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { I18nextProvider } from "react-i18next";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createI18n } from "../i18n";
import { expectAccessible, renderWithI18n } from "../test/render";
import { ActivityFold } from "./ActivityFold";
import { Composer } from "./Composer";
import { Markdown } from "./Markdown";
import { MessageActions } from "./MessageActions";
import { moveUpIcon } from "./icons";
import { SETTLE_MS } from "./settle";
import { ChatWelcome, MessageList, type ChatMessage } from "./MessageList";

/** A composer that keeps its own text, as a screen would. */
function Box({ onSend = () => {}, initial = "", ...rest }: Partial<Parameters<typeof Composer>[0]> & { initial?: string }) {
  const [value, setValue] = useState(initial);
  return (
    <Composer label="Message" value={value} onChange={setValue}
      onSend={(text) => {
        onSend(text);
        setValue("");
      }} {...rest} />
  );
}

/** A screen touched by a finger (or not): the only media query the composer asks. */
function stubPointer(coarse: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: coarse && query === "(pointer: coarse)", addEventListener: () => {}, removeEventListener: () => {} }));
  return () => vi.unstubAllGlobals();
}

/** jsdom has no layout: the sizes a scrolling box would have. */
function layout(el: HTMLElement, box: { scrollHeight: number; clientHeight: number }) {
  Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => box.scrollHeight });
  Object.defineProperty(el, "clientHeight", { configurable: true, get: () => box.clientHeight });
}

/** The reader scrolls a chat from its end to `top`, with a wheel. */
function scrollUp(log: HTMLElement, top: number) {
  log.scrollTop = log.scrollHeight;
  fireEvent.scroll(log);
  fireEvent.wheel(log);
  log.scrollTop = top;
  fireEvent.scroll(log);
}

const file = (name: string) => new File(["x"], name, { type: "text/plain" });

describe("CodeBlock in Markdown", () => {
  it("names the language of a fenced block and copies its code", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(<Markdown text={"Run it:\n\n```sh\nmake test\n```"} />);
    const block = screen.getByText("make test").closest(".code-block") as HTMLElement;
    expect(within(block).getByText("sh")).toBeInTheDocument();
    const copy = within(block).getByRole("button", { name: "Copy code" });
    expect(copy).toHaveAccessibleDescription("sh");
    await user.click(copy);
    expect(await navigator.clipboard.readText()).toBe("make test");
    await expectAccessible(container);
  });

  it("calls a block without a language plain code, and keeps folded blocks folded", async () => {
    await renderWithI18n(<Markdown text={"```\nls\n```\n\n```json\n{}\n```"} fold={{ json: "Plan as JSON" }} />);
    expect(within(screen.getByText("ls").closest(".code-block") as HTMLElement).getByText("Code")).toBeInTheDocument();
    const fold = screen.getByText("Plan as JSON").closest("details") as HTMLElement;
    expect(fold).not.toHaveAttribute("open");
    expect(within(fold).getByRole("button", { name: "Copy code", hidden: true })).toBeInTheDocument();
  });

  it("names only plain languages: a long or hostile one is plain code", async () => {
    const long = "a".repeat(40);
    await renderWithI18n(<Markdown text={["```c++", "x", "```", "", "```" + long, "y", "```", "", "```<img/src=x>", "z", "```"].join("\n")} />);
    const label = (code: string) => within(screen.getByText(code).closest(".code-block") as HTMLElement).getByText(/./, { selector: ".code-block-language" });
    expect(label("x")).toHaveTextContent("c++");
    expect(label("y")).toHaveTextContent("Code");
    expect(label("z")).toHaveTextContent("Code");
  });

  it("folds only the languages it was given, never one named after an object's own keys", async () => {
    const { container } = await renderWithI18n(<Markdown text={"```constructor\na\n```\n\n```__proto__\nb\n```\n\n```json\n{}\n```"} fold={{ json: "Plan as JSON" }} />);
    expect(container.querySelectorAll("details")).toHaveLength(1);
    expect(screen.getByText("a").closest("details")).toBeNull();
    expect(screen.getByText("b").closest("details")).toBeNull();
  });
});

describe("Composer", () => {
  it("gives the screen's list of suggestions every key first, and names it and its current option", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    const taken: string[] = [];
    const suggest = (open: boolean) => ({
      open,
      id: "list",
      activeId: "list-b",
      // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- a listbox whose keys the field takes
      list: open ? <div id="list" role="listbox" aria-label="Words"><div id="list-b" role="option" aria-selected="true" tabIndex={-1}>b</div></div> : null,
      onKeyDown: (e: { key: string }) => {
        taken.push(e.key);
        return open && e.key !== "x";
      },
    });
    const { container, rerender, i18n } = await renderWithI18n(<Box onSend={onSend} suggest={suggest(true)} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    expect(box).toHaveAttribute("aria-controls", "list");
    expect(box).toHaveAttribute("aria-activedescendant", "list-b");
    expect(box).toHaveAttribute("aria-autocomplete", "list");
    await user.type(box, "x{Enter}");
    expect(taken).toEqual(["x", "Enter"]);
    expect(box).toHaveValue("x"); // a key the list leaves is typed; the one it takes neither sends nor starts a line
    expect(onSend).not.toHaveBeenCalled();
    await expectAccessible(container);
    rerender(<I18nextProvider i18n={i18n}><Box onSend={onSend} initial="x" suggest={suggest(false)} /></I18nextProvider>);
    expect(box).not.toHaveAttribute("aria-controls");
    expect(box).not.toHaveAttribute("aria-activedescendant");
    await user.type(box, "{Enter}");
    expect(onSend).toHaveBeenCalledWith("x");
  });

  it("sends with Enter and starts a new line with Shift+Enter", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    const { container } = await renderWithI18n(<Box onSend={onSend} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    await user.type(box, "Why{Shift>}{Enter}{/Shift}this way?");
    expect(box).toHaveValue("Why\nthis way?");
    expect(onSend).not.toHaveBeenCalled();
    await user.keyboard("{Enter}");
    expect(onSend).toHaveBeenCalledWith("Why\nthis way?");
    expect(box).toHaveValue("");
    await expectAccessible(container);
  });

  it("sends nothing empty, and nothing while a word is still being composed (IME)", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    await renderWithI18n(<Box onSend={onSend} initial="   " />);
    const box = screen.getByRole("textbox", { name: "Message" });
    await user.click(box);
    await user.keyboard("{Enter}");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(onSend).not.toHaveBeenCalled();
    fireEvent.change(box, { target: { value: "にほん" } });
    fireEvent.keyDown(box, { key: "Enter", isComposing: true });
    fireEvent.keyDown(box, { key: "Enter", keyCode: 229 });
    expect(onSend).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(onSend).toHaveBeenCalledWith("にほん");
  });

  it("sends with Enter where there is a mouse and a keyboard, and says so under the field (KIN-577)", async () => {
    await renderWithI18n(<Box hint="The agent reads the task." />);
    const box = screen.getByRole("textbox", { name: "Message" });
    expect(box).toHaveAttribute("enterkeyhint", "send");
    expect(box).toHaveAccessibleDescription("Enter sends, Shift+Enter starts a new line. The agent reads the task.");
  });

  it.each([
    ["on a touch screen", true, false, "Enter adds a line."],
    ["in the Mini App on a phone", true, true, "Enter adds a line."],
    ["in the Mini App on a computer", false, true, "Enter adds a line, Ctrl/⌘+Enter sends."],
  ])("%s Enter starts a line and only the button sends (KIN-577)", async (_, coarse, miniApp, hint) => {
    const restore = stubPointer(coarse);
    if (miniApp) document.documentElement.dataset.tg = "";
    try {
      const user = userEvent.setup();
      const onSend = vi.fn<(text: string) => void>();
      const { container } = await renderWithI18n(<Box onSend={onSend} />);
      const box = screen.getByRole("textbox", { name: "Message" });
      expect(box).toHaveAttribute("enterkeyhint", "enter");
      expect(box).toHaveAccessibleDescription(hint);
      await user.type(box, "Why{Enter}this way?");
      expect(box).toHaveValue("Why\nthis way?");
      expect(onSend).not.toHaveBeenCalled();
      await user.click(screen.getByRole("button", { name: "Send" }));
      expect(onSend).toHaveBeenCalledWith("Why\nthis way?");
      await expectAccessible(container);
    } finally {
      delete document.documentElement.dataset.tg;
      restore();
    }
  });

  it("says once, politely, that the text is close to its limit, and that it passed it (KIN-577)", async () => {
    const view = (props: { counter?: string; near?: boolean; over?: boolean }) =>
      <I18nextProvider i18n={i18n}><Composer label="Message" value="x" onChange={() => {}} onSend={() => {}} {...props} /></I18nextProvider>;
    const { rerender, i18n } = await renderWithI18n(<Composer label="Message" value="x" onChange={() => {}} onSend={() => {}} near={false} />);
    const said = () => document.querySelector("output")!.textContent;
    expect(said()).toBe("");
    expect(said()).toBe(""); // mounted before there is anything to say
    rerender(view({ counter: "About 90 characters left", near: true }));
    expect(said()).toBe("Close to the limit");
    expect(screen.getByRole("textbox")).toHaveAccessibleDescription(/About 90 characters left/);
    rerender(view({ counter: "About 80 characters left", near: true }));
    expect(said()).toBe("Close to the limit"); // unchanged, so not said again
    rerender(view({ counter: "Too long", near: true, over: true }));
    expect(said()).toBe("Over the limit");
  });

  it.each([false, true])("sends with Ctrl+Enter and Cmd+Enter everywhere (touch: %s), never a word still being composed", async (touch) => {
    const restore = stubPointer(touch);
    try {
      const onSend = vi.fn<(text: string) => void>();
      await renderWithI18n(<Box onSend={onSend} initial="ok" />);
      const box = screen.getByRole("textbox", { name: "Message" });
      fireEvent.keyDown(box, { key: "Enter", ctrlKey: true, isComposing: true });
      fireEvent.keyDown(box, { key: "Enter", metaKey: true, keyCode: 229 });
      expect(onSend).not.toHaveBeenCalled();
      fireEvent.keyDown(box, { key: "Enter", ctrlKey: true });
      expect(onSend).toHaveBeenCalledTimes(1);
      fireEvent.change(box, { target: { value: "again" } });
      fireEvent.keyDown(box, { key: "Enter", metaKey: true });
      expect(onSend).toHaveBeenLastCalledWith("again");
    } finally {
      restore();
    }
  });

  it("on a touch screen a tap on the composer's buttons leaves the focus, and so the keyboard and the layout, alone (KIN-577)", async () => {
    const restore = stubPointer(true);
    try {
      await renderWithI18n(<Box initial="words" />);
      const box = screen.getByRole("textbox", { name: "Message" });
      const send = screen.getByRole("button", { name: "Send" });
      expect(fireEvent.mouseDown(send)).toBe(true); // nothing focused: nothing to keep
      box.focus();
      expect(fireEvent.mouseDown(send)).toBe(false);
      expect(fireEvent.mouseDown(box)).toBe(true); // the caret is still placed by a tap
    } finally {
      restore();
    }
  });

  it("keeps the room of the field while it is measured, so that a list above does not lose its place", async () => {
    const held: string[] = [];
    const tall = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(72);
    const inner = vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(function (this: Element) {
      if (this instanceof HTMLTextAreaElement && this.style.height === "auto") held.push(this.parentElement!.style.minHeight);
      return 48;
    });
    try {
      await renderWithI18n(<Box onSend={() => {}} initial="text" />);
      expect(held.length).toBeGreaterThan(0);
      expect(new Set(held)).toEqual(new Set(["72px"]));
      expect(screen.getByRole("textbox", { name: "Message" }).parentElement!.style.minHeight).toBe("");
    } finally {
      tall.mockRestore();
      inner.mockRestore();
    }
  });

  it("a press meant for Send does not stop the answer: Stop that has just taken its place waits a moment", async () => {
    const onStop = vi.fn<() => void>();
    const { rerender, i18n } = await renderWithI18n(<Composer label="Message" value="x" onChange={() => {}} onSend={() => {}} onStop={onStop} />);
    rerender(<I18nextProvider i18n={i18n}><Composer label="Message" value="x" onChange={() => {}} onSend={() => {}} onStop={onStop} streaming /></I18nextProvider>);
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(onStop).not.toHaveBeenCalled();
    await new Promise((done) => setTimeout(done, SETTLE_MS + 50));
    fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(onStop).toHaveBeenCalledOnce();
  });

  it("offers Stop instead of Send while the answer streams, and keeps the draft", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    const onStop = vi.fn<() => void>();
    await renderWithI18n(<Box onSend={onSend} onStop={onStop} streaming initial="next question" />);
    expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
    await user.click(screen.getByRole("textbox", { name: "Message" }));
    await user.keyboard("{Enter}");
    expect(onSend).not.toHaveBeenCalled();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("next question");
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(onStop).toHaveBeenCalledOnce();
  });

  it("grows with its text up to the height the stylesheet allows", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Box />);
    const box = screen.getByRole("textbox", { name: "Message" });
    layout(box, { scrollHeight: 120, clientHeight: 44 });
    await user.type(box, "a");
    expect(box.style.height).toBe("120px");
  });

  it("takes files by paste, drop and its button only when attachments are on", async () => {
    const user = userEvent.setup();
    const onFiles = vi.fn<(files: File[]) => void>();
    const { unmount } = await renderWithI18n(<Box />);
    expect(screen.queryByLabelText("Attach files")).toBeNull();
    fireEvent.paste(screen.getByRole("textbox", { name: "Message" }), { clipboardData: { files: [file("a.txt")], getData: () => "" } });
    unmount();

    await renderWithI18n(<Box attachments={{ onFiles }} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    fireEvent.paste(box, { clipboardData: { files: [file("a.txt")], getData: () => "" } });
    expect(onFiles).toHaveBeenLastCalledWith([expect.objectContaining({ name: "a.txt" })]);
    fireEvent.drop(box.closest(".composer")!, { dataTransfer: { files: [file("b.txt")], types: ["Files"] } });
    expect(onFiles).toHaveBeenLastCalledWith([expect.objectContaining({ name: "b.txt" })]);
    await user.upload(screen.getByLabelText("Attach files"), file("c.txt"));
    expect(onFiles).toHaveBeenLastCalledWith([expect.objectContaining({ name: "c.txt" })]);
    expect(onFiles).toHaveBeenCalledTimes(3);
  });

  it("stays above the phone's keyboard", async () => {
    const viewport = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 });
    vi.stubGlobal("visualViewport", viewport);
    await renderWithI18n(<Box />);
    const composer = screen.getByRole("textbox", { name: "Message" }).closest(".composer") as HTMLElement;
    expect(composer.style.getPropertyValue("--keyboard-inset")).toBe("0px");
    act(() => {
      viewport.height = 460;
      viewport.dispatchEvent(new Event("resize"));
    });
    await act(() => new Promise(requestAnimationFrame));
    expect(composer.style.getPropertyValue("--keyboard-inset")).toBe(`${window.innerHeight - 460}px`);
  });

  it("stays where it is when the page is pinch-zoomed, and never rises past half the screen", async () => {
    const viewport = Object.assign(new EventTarget(), { height: window.innerHeight, offsetTop: 0, scale: 1 });
    vi.stubGlobal("visualViewport", viewport);
    await renderWithI18n(<Box />);
    const composer = screen.getByRole("textbox", { name: "Message" }).closest(".composer") as HTMLElement;
    const inset = async (change: Partial<typeof viewport>) => {
      Object.assign(viewport, change);
      viewport.dispatchEvent(new Event("resize"));
      viewport.dispatchEvent(new Event("scroll"));
      await act(() => new Promise(requestAnimationFrame));
      return composer.style.getPropertyValue("--keyboard-inset");
    };
    expect(await inset({ height: window.innerHeight / 2, scale: 2 })).toBe("0px");
    expect(await inset({ height: 10, scale: 1 })).toBe(`${Math.round(window.innerHeight / 2)}px`);
  });

  it("pastes text, not the picture Excel or Word adds to it", async () => {
    const onFiles = vi.fn<(files: File[]) => void>();
    await renderWithI18n(<Box attachments={{ onFiles }} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    const event = fireEvent.paste(box, { clipboardData: { files: [file("table.png")], getData: (type: string) => (type === "text/plain" ? "a\tb" : "") } });
    expect(event).toBe(true); // not prevented: the browser pastes the text
    expect(onFiles).not.toHaveBeenCalled();
  });

  it("takes a pasted screenshot, and a copied image or file whose address or name comes along as text", async () => {
    const onFiles = vi.fn<(files: File[]) => void>();
    await renderWithI18n(<Box attachments={{ onFiles }} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    const paste = (files: File[], data: Record<string, string> = {}) =>
      fireEvent.paste(box, { clipboardData: { files, types: [...Object.keys(data), "Files"], getData: (type: string) => data[type] ?? "" } });

    expect(paste([file("image.png")])).toBe(false); // a screenshot: the file alone
    expect(onFiles).toHaveBeenLastCalledWith([expect.objectContaining({ name: "image.png" })]);
    // "Copy image" in a browser: the picture, its address as text and as HTML without words.
    expect(paste([file("cat.png")], { "text/plain": "https://example.com/cat.png", "text/html": '<img src="https://example.com/cat.png" alt="">' })).toBe(false);
    expect(onFiles).toHaveBeenLastCalledWith([expect.objectContaining({ name: "cat.png" })]);
    // A file copied in a file manager: its name, or its path, as text.
    expect(paste([file("report.pdf")], { "text/plain": "report.pdf" })).toBe(false);
    expect(paste([file("a.txt"), file("b.txt")], { "text/plain": "/home/me/a.txt\nC:\\docs\\b.txt\n" })).toBe(false);
    expect(onFiles).toHaveBeenLastCalledWith([expect.objectContaining({ name: "a.txt" }), expect.objectContaining({ name: "b.txt" })]);
    expect(onFiles).toHaveBeenCalledTimes(4);
  });

  it("pastes the text of a cell or a paragraph even when it is an address, and plain text as before", async () => {
    const onFiles = vi.fn<(files: File[]) => void>();
    await renderWithI18n(<Box attachments={{ onFiles }} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    const paste = (files: File[], data: Record<string, string>) =>
      fireEvent.paste(box, { clipboardData: { files, types: [...Object.keys(data), ...(files.length ? ["Files"] : [])], getData: (type: string) => data[type] ?? "" } });

    // Excel: one cell that holds an address, with the cell as rich text and as a picture.
    expect(paste([file("cell.png")], { "text/plain": "https://example.com/a", "text/rtf": "{\\rtf1 https://example.com/a}", "text/html": "<table><tr><td>https://example.com/a</td></tr></table>" })).toBe(true);
    // Word without rich text on the clipboard: HTML with words is still a text.
    expect(paste([file("para.png")], { "text/plain": "https://example.com/a", "text/html": "<p>https://example.com/a</p>" })).toBe(true);
    // Words beside a picture that is not named by them.
    expect(paste([file("shot.png")], { "text/plain": "see shot.png" })).toBe(true);
    expect(paste([], { "text/plain": "just words" })).toBe(true);
    expect(onFiles).not.toHaveBeenCalled();
  });

  it("keeps the drop look while the files move over its own parts", async () => {
    await renderWithI18n(<Box attachments={{ onFiles: () => {} }} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    const composer = box.closest(".composer") as HTMLElement;
    fireEvent.dragOver(composer, { dataTransfer: { types: ["Files"], files: [] } });
    expect(composer).toHaveClass("drag-over");
    // jsdom has no DragEvent, so its init would drop relatedTarget: a mouse event of the same type carries it.
    const leave = (to: Element) => fireEvent(composer, new MouseEvent("dragleave", { bubbles: true, relatedTarget: to }));
    leave(box);
    expect(composer).toHaveClass("drag-over");
    leave(document.body);
    expect(composer).not.toHaveClass("drag-over");
  });

  it("measures its height again when its width changes", async () => {
    const watched: ResizeObserverCallback[] = [];
    vi.stubGlobal("ResizeObserver", class {
      constructor(callback: ResizeObserverCallback) {
        watched.push(callback);
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    });
    await renderWithI18n(<Box initial="a long question" />);
    const box = screen.getByRole("textbox", { name: "Message" });
    layout(box, { scrollHeight: 96, clientHeight: 44 });
    act(() => watched.forEach((cb) => cb([{ target: box, contentRect: { width: 200 } } as unknown as ResizeObserverEntry], {} as ResizeObserver)));
    expect(box.style.height).toBe("96px");
  });

  it("reads in Russian", async () => {
    await renderWithI18n(<Box attachments={{ onFiles: () => {} }} />, "ru");
    expect(screen.getByRole("button", { name: "Отправить" })).toBeInTheDocument();
    expect(screen.getByLabelText("Прикрепить файлы")).toBeInTheDocument();
  });
});

afterEach(() => vi.unstubAllGlobals());

const talk: ChatMessage[] = [
  { id: "1", author: "user", text: "Why **two** steps?" },
  { id: "2", author: "agent", text: "Because the API goes **first**." },
];

/** Renders the list; `again` renders it with other messages, in the same i18n. */
async function list(messages: ChatMessage[]) {
  const { i18n, rerender, ...rest } = await renderWithI18n(<MessageList label="Chat" messages={messages} />);
  const again = (next: ChatMessage[]) => rerender(<I18nextProvider i18n={i18n}><MessageList label="Chat" messages={next} /></I18nextProvider>);
  return { again, ...rest };
}

describe("MessageList", () => {
  it("is a log: the person's words as typed, the agent's as Markdown, each with its author", async () => {
    const { container } = await renderWithI18n(<MessageList label="Chat about the task" messages={talk} />);
    const log = screen.getByRole("log", { name: "Chat about the task" });
    const [mine, theirs] = within(log).getAllByRole("article");
    expect(mine).toHaveAccessibleName("You");
    expect(mine).toHaveTextContent("Why **two** steps?");
    expect(theirs).toHaveAccessibleName("Agent");
    expect(within(theirs!).getByText("first").tagName).toBe("STRONG");
    await expectAccessible(container);
  });

  it("follows the newest message, and offers to jump to it when scrolled up, without taking the focus", async () => {
    const user = userEvent.setup();
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    const box = { scrollHeight: 1000, clientHeight: 300 };
    layout(log, box);
    log.scrollTop = 700;
    fireEvent.scroll(log);
    box.scrollHeight = 1200;
    again([...talk, { id: "3", author: "user", text: "And then?" }]);
    expect(log.scrollTop).toBe(1200);

    log.scrollTop = 100;
    fireEvent.scroll(log);
    box.scrollHeight = 1500;
    again([...talk, { id: "3", author: "user", text: "And then?" }, { id: "4", author: "agent", text: "Tests." }]);
    expect(log.scrollTop).toBe(100);
    const jump = screen.getByRole("button", { name: "Jump to latest" });
    expect(document.activeElement).toBe(document.body);
    await user.click(jump);
    expect(log.scrollTop).toBe(1500);
    fireEvent.scroll(log);
    expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
    expect(log).toHaveFocus();
  });

  it("fades the top edge only while something lies above it", async () => {
    await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 1000, clientHeight: 300 });
    expect(log).not.toHaveAttribute("data-scrolled");
    log.scrollTop = 120;
    fireEvent.scroll(log);
    expect(log).toHaveAttribute("data-scrolled");
    log.scrollTop = 0;
    fireEvent.scroll(log);
    expect(log).not.toHaveAttribute("data-scrolled");
  });

  it("goes to the bottom when the person sends, even from above and with the answer already begun", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 900, clientHeight: 300 });
    scrollUp(log, 0);
    again([...talk, { id: "3", author: "user", text: "Mine" }, { id: "4", author: "agent", text: "", streaming: true }]);
    expect(log.scrollTop).toBe(900);
  });

  it("stays at its end when the content grows before the browser tells of the list's own scroll there", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 900, clientHeight: 300 });
    again([...talk]); // the list goes to its end: 900
    layout(log, { scrollHeight: 1500, clientHeight: 300 });
    fireEvent.scroll(log);
    expect(log).toHaveAttribute("data-scrolled");
    again([...talk]);
    expect(log.scrollTop).toBe(1500);
    expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
  });

  it("stays at its end when the box gets lower again before the browser tells of the scroll it made while taller (KIN-632)", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    const box = { scrollHeight: 1000, clientHeight: 300 };
    layout(log, box);
    log.scrollTop = 700;
    fireEvent.scroll(log);
    box.clientHeight = 360; // the composer empties: the list gets taller, and places itself with the message
    again([...talk]);
    log.scrollTop = 640; // where the browser keeps the taller box: at its end, within the content
    box.clientHeight = 300; // the phone's tab bar comes back before that scroll is told of
    fireEvent.scroll(log);
    expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
    again([...talk]);
    expect(log.scrollTop).toBe(1000);
  });

  it("takes the reader's first scroll after the box changed its height for theirs (KIN-632)", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    const box = { scrollHeight: 1000, clientHeight: 300 };
    layout(log, box);
    log.scrollTop = 700;
    fireEvent.scroll(log);
    box.clientHeight = 240;
    again([...talk]); // the list has answered the lower box: at its end, 1000
    log.scrollTop = 100;
    fireEvent.scroll(log);
    expect(screen.getByRole("button", { name: "Jump to latest" })).toBeInTheDocument();
    box.clientHeight = 200;
    again([...talk]);
    expect(log.scrollTop).toBe(100);
  });

  it("a message that waited and has now gone does not pull a reader back from above", async () => {
    const pending: ChatMessage = { id: "unsent", author: "user", text: "Mine", pending: true };
    const mine: ChatMessage = { id: "3", author: "user", text: "Mine" };
    const { again } = await list([...talk, pending]);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 900, clientHeight: 300 });
    scrollUp(log, 0);
    again([...talk, mine, pending]); // the server's copy is there a moment before the waiting one goes
    again([...talk, mine]);
    expect(log.scrollTop).toBe(0);
    again([...talk, mine, { id: "4", author: "user", text: "Another" }]);
    expect(log.scrollTop).toBe(900);
  });

  it("announces that the agent answers and then the answer once, never each streamed word", async () => {
    const at = (text: string, streaming: boolean): ChatMessage[] => [...talk, { id: "5", author: "agent", text, streaming }];
    const { again } = await list(talk);
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("");
    again(at("The", true));
    await waitFor(() => expect(status).toHaveTextContent("The agent is answering…"));
    again(at("The plan **keeps**", true));
    expect(status).toHaveTextContent("The agent is answering…");
    expect(within(screen.getByRole("log")).getAllByRole("article")[2]).toHaveAttribute("aria-busy", "true");
    again(at("The plan **keeps** two steps. Both are in one pull request.", false));
    await waitFor(() => expect(status).toHaveTextContent(/^Answer ready: The plan keeps two steps\.$/));
    expect(screen.getByRole("log")).toHaveAttribute("aria-live", "off");
  });

  it("announces what a working line says, and again when that changes (KIN-582)", async () => {
    const at = (words: string): ChatMessage[] => [...talk, { id: "w", author: "agent", text: words, status: words, streaming: true }];
    const { again } = await list(talk);
    const status = screen.getByRole("status");
    again(at("Waiting for a machine"));
    await waitFor(() => expect(status).toHaveTextContent("Waiting for a machine"));
    again(at("The orchestrator is working"));
    await waitFor(() => expect(status).toHaveTextContent("The orchestrator is working"));
  });

  it("announces a retried answer again, even with the same words, and keeps a long one short", async () => {
    const at = (text: string, streaming: boolean): ChatMessage[] => [...talk, { id: "5", author: "agent", text, streaming }];
    const { again } = await list(at("Same answer.", false));
    const status = screen.getByRole("status");
    again(at("", true));
    await waitFor(() => expect(status).toHaveTextContent("The agent is answering…"));
    again(at("Same answer.", false));
    await waitFor(() => expect(status).toHaveTextContent("Answer ready: Same answer."));
    again(at("", true));
    await waitFor(() => expect(status).toHaveTextContent("The agent is answering…"));
    again(at("Same answer.", false));
    await waitFor(() => expect(status).toHaveTextContent("Answer ready: Same answer."));

    again(at("", true));
    again(at(`${"word ".repeat(60)}end`, false));
    await waitFor(() => expect(status).toHaveTextContent(/^Answer ready: (word ){10,}.*…$/));
    expect(status.textContent!.length).toBeLessThanOrEqual("Answer ready: ".length + 101);
  });
});

describe("a feed of several voices (KIN-435)", () => {
  const colleague = (id: string, text: string): ChatMessage => ({ id, author: "user", other: true, authorName: "A colleague", text, say: `A colleague: ${text}` });

  it("tells all that came with one read in one announcement, and not what was loaded above", async () => {
    const { again } = await list(talk);
    const status = screen.getByRole("status");
    const more: ChatMessage[] = [...talk, colleague("3", "Mind the cents."), { id: "4", author: "notice", text: "Merged", body: <p>Merged</p>, say: "Merged into dev" }];
    again(more);
    await waitFor(() => expect(status).toHaveTextContent("A colleague: Mind the cents. Merged into dev"));
    again([colleague("0", "Long ago"), ...more]);
    await new Promise((r) => setTimeout(r, 300));
    expect(status).not.toHaveTextContent("Long ago");
  });

  it("does not take the reader to the end for a colleague's message, nor for an own old one loaded above", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 900, clientHeight: 300 });
    scrollUp(log, 0);
    again([{ id: "0", author: "user", text: "Mine, long ago" }, ...talk, colleague("3", "Mind the cents.")]);
    expect(log.scrollTop).toBe(0);
    expect(screen.getByRole("button", { name: "Jump to latest" })).toBeInTheDocument();
  });

  it("a line that comes in above one that still stands at the end is news: it is said, and the person's own takes the list down", async () => {
    const step: ChatMessage = { id: "s", author: "notice", text: "Steps of the last run" };
    const waits: ChatMessage = { id: "w", author: "notice", text: "Waits", say: "The merge waits", tail: true };
    const a: ChatMessage = { id: "a", author: "agent", text: "Hello." };
    const { rerender } = await renderWithI18n(<MessageList label="Chat" messages={[a, step, waits]} />);
    const i18n = await createI18n({ lng: "en" });
    const show = (messages: ChatMessage[]) => rerender(<I18nextProvider i18n={i18n}><MessageList label="Chat" messages={messages} /></I18nextProvider>);
    const log = screen.getByRole("log", { name: "Chat" });
    Object.defineProperties(log, { scrollHeight: { value: 1000, configurable: true }, clientHeight: { value: 200, configurable: true } });
    scrollUp(log, 100);
    expect(await screen.findByRole("button", { name: "Jump to latest" })).toBeInTheDocument();
    const theirs: ChatMessage = { id: "c", author: "user", other: true, authorName: "A colleague", text: "Look", say: "A colleague: Look" };
    const late: ChatMessage = { ...theirs, id: "l", text: "Long ago", say: "A colleague: Long ago", old: true };
    show([a, late, theirs, step, waits]);
    expect(await screen.findByText("A colleague: Look")).toBeInTheDocument();
    expect(log.scrollTop).toBe(100);
    show([a, late, theirs, { id: "m", author: "user", text: "Mine" }, step, waits]);
    expect(log.scrollTop).toBe(1000);
    expect(screen.queryByRole("button", { name: "Jump to latest" })).toBeNull();
  });

  it("keeps the line being read where it is when older ones are loaded above it", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 2000, clientHeight: 300 });
    let above = 0;
    const lines = within(log).getAllByRole("article");
    lines.forEach((line, i) => {
      line.getBoundingClientRect = () => new DOMRect(0, above + i * 400 - log.scrollTop, 100, 380);
    });
    log.querySelector(".message-list-content")!.getBoundingClientRect = () => new DOMRect(0, -log.scrollTop, 100, 2000);
    scrollUp(log, 450);
    above = 600; // what the older lines take
    again([{ id: "0", author: "agent", text: "Long ago" }, ...talk]);
    expect(log.scrollTop).toBe(1050);
    // The reader scrolls on (Home, a wheel): drawn again before the browser tells of it, the list does not pull them back.
    log.scrollTop = 300;
    again([{ id: "0", author: "agent", text: "Long ago, edited" }, ...talk]);
    expect(log.scrollTop).toBe(300);
  });

  it("stays at its end when its box gets smaller, though the browser tells of an earlier scroll only then", async () => {
    await list(talk);
    const log = screen.getByRole("log");
    const box = { scrollHeight: 900, clientHeight: 700 };
    layout(log, box);
    log.scrollTop = 200;
    fireEvent.scroll(log);
    box.clientHeight = 300; // the task's files came under the chat
    fireEvent.scroll(log);
    expect(screen.queryByRole("button", { name: "Jump to latest" })).not.toBeInTheDocument();
    scrollUp(log, 100);
    expect(screen.getByRole("button", { name: "Jump to latest" })).toBeInTheDocument();
  });

  it("shows what stands before the first message inside the list", async () => {
    await renderWithI18n(<MessageList label="Chat" messages={talk} before={<button type="button">Earlier</button>} />);
    expect(within(screen.getByRole("log")).getByRole("button", { name: "Earlier" })).toBeInTheDocument();
  });
});

describe("a composer that says what it does (KIN-435)", () => {
  it("names Send by its action and describes the field with what the message will do", async () => {
    const onSend = vi.fn<(text: string) => void>();
    const { container } = await renderWithI18n(<Box onSend={onSend} sendLabel="Ask" effect={<p>The agent will answer.</p>} />);
    const box = screen.getByRole("textbox", { name: "Message" });
    expect(box).toHaveAccessibleDescription(expect.stringContaining("The agent will answer."));
    await userEvent.type(box, "Why?");
    await userEvent.click(screen.getByRole("button", { name: "Ask" }));
    expect(onSend).toHaveBeenCalledWith("Why?");
    expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
    await expectAccessible(container);
  });
});

describe("ActivityFold in a chat", () => {
  it("is one line until opened", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(
      <ActivityFold title="Thinking" summary="Reading the plan and the diff">
        <p>First I read the plan.</p>
      </ActivityFold>,
    );
    const button = screen.getByRole("button", { name: /Thinking/ });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("Reading the plan and the diff")).toBeInTheDocument();
    await user.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("First I read the plan.")).toBeVisible();
    await expectAccessible(container);
  });
});

describe("ActivityFold in a streaming message", () => {
  it("stays open while the answer streams and after it ends under the same id", async () => {
    const user = userEvent.setup();
    const at = (text: string, streaming: boolean): ChatMessage[] => [
      { id: "a", author: "agent", text, streaming, activity: <ActivityFold title="Thinking" status={streaming ? "running" : "done"}><p>{text}</p></ActivityFold> },
    ];
    const { rerender, i18n } = await renderWithI18n(<MessageList label="Chat" messages={at("one", true)} />);
    await user.click(screen.getByRole("button", { name: /Thinking/ }));
    const again = (next: ChatMessage[]) => rerender(<I18nextProvider i18n={i18n}><MessageList label="Chat" messages={next} /></I18nextProvider>);
    again(at("one two", true));
    again(at("one two three", false));
    expect(screen.getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "true");
  });
});

describe("MessageActions", () => {
  it("copies the message, edits and resends the question, retries the answer", async () => {
    const user = userEvent.setup();
    const onEdit = vi.fn<() => void>();
    const onRetry = vi.fn<() => void>();
    const { container } = await renderWithI18n(
      <>
        <MessageActions text="Why two steps?" onEdit={onEdit} />
        <MessageActions text="Because." onRetry={onRetry} />
      </>,
    );
    const [question, answer] = screen.getAllByRole("group", { name: "Message actions" });
    await user.click(within(question!).getByRole("button", { name: "Copy message" }));
    expect(await navigator.clipboard.readText()).toBe("Why two steps?");
    await user.click(within(question!).getByRole("button", { name: "Edit and resend" }));
    expect(onEdit).toHaveBeenCalledOnce();
    expect(within(question!).queryByRole("button", { name: "Retry answer" })).toBeNull();
    await user.click(within(answer!).getByRole("button", { name: "Retry answer" }));
    expect(onRetry).toHaveBeenCalledOnce();
    expect(within(answer!).queryByRole("button", { name: "Edit and resend" })).toBeNull();
    await expectAccessible(container);
  });
});

// KIN-430: what the plan chat and the workbench talk need of the same parts.
describe("the shared chat in the plan discussion and the talk (KIN-430)", () => {
  it("names who wrote a message, shows a line about it, words given as they are, what is under them and a notice", async () => {
    const messages: ChatMessage[] = [
      { id: "1", author: "user", authorName: "A colleague", meta: <span>About revision 1</span>, text: "Split it",
        under: <ul aria-label="Attachments"><li>notes.md</li></ul> },
      { id: "2", author: "agent", text: "**raw**", body: <p>Words without code</p> },
      { id: "3", author: "notice", text: "Revision 2", body: <p>Revision 2 was created.</p> },
    ];
    const { container } = await renderWithI18n(<MessageList label="Chat" messages={messages} />);
    const [theirs, answer, notice] = within(screen.getByRole("log", { name: "Chat" })).getAllByRole("article");
    expect(theirs).toHaveAccessibleName("A colleague");
    expect(within(theirs!).getByText("About revision 1")).toBeInTheDocument();
    expect(within(theirs!).getByRole("list", { name: "Attachments" })).toBeInTheDocument();
    expect(answer).toHaveTextContent("Words without code");
    expect(answer).not.toHaveTextContent("raw");
    expect(notice).toHaveAccessibleName("Notice");
    expect(notice).toHaveClass("message-notice");
    expect(notice).toHaveTextContent("Revision 2 was created.");
    await expectAccessible(container);
  });

  it("sends an empty text when files may go alone, and describes the attach button with its limits", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    await renderWithI18n(<Box onSend={onSend} sendEmpty attachments={{ onFiles: () => {}, hint: "Up to 5 files" }} />);
    expect(screen.getByLabelText("Attach files")).toHaveAccessibleDescription("Up to 5 files");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(onSend).toHaveBeenCalledWith("");
  });

  it("keeps Send plain on a page whose main button is its next step (KIN-277)", async () => {
    const { unmount } = await renderWithI18n(<Box />);
    expect(screen.getByRole("button", { name: "Send" })).toHaveClass("primary");
    unmount();
    await renderWithI18n(<Box quiet />);
    expect(screen.getByRole("button", { name: "Send" })).not.toHaveClass("primary");
  });

  it("owner's sample (18.12.2026): pill actions in a named group, a round Send named by its word; Enter and the button send", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    const pill = vi.fn<() => void>();
    const { container } = await renderWithI18n(<Box onSend={onSend} attachments={{ onFiles: () => {} }}
      actions={<button type="button" className="button button-sm composer-pill" onClick={pill}>Options</button>} />);
    const group = screen.getByRole("group", { name: "Message options" });
    expect(within(group).getByText("Attach files").closest("label")).toHaveClass("composer-attach", "icon-button");
    await user.click(within(group).getByRole("button", { name: "Options" }));
    expect(pill).toHaveBeenCalledOnce();
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toHaveClass("composer-send", "icon-button");
    await user.type(screen.getByRole("textbox", { name: "Message" }), "First{Enter}");
    await user.type(screen.getByRole("textbox", { name: "Message" }), "Second");
    await user.click(send);
    expect(onSend.mock.calls).toEqual([["First"], ["Second"]]);
    await expectAccessible(container);
  });

  it("has no options group when there is nothing to offer, and a round Stop while the answer streams", async () => {
    await renderWithI18n(<Box streaming onStop={() => {}} />);
    expect(screen.queryByRole("group")).toBeNull();
    expect(screen.getByRole("button", { name: "Stop" })).toHaveClass("composer-send");
    expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
  });

  it("names the options group in Russian", async () => {
    await renderWithI18n(<Box attachments={{ onFiles: () => {} }} />, "ru");
    expect(screen.getByRole("group", { name: "Параметры сообщения" })).toBeInTheDocument();
  });

  it("shows no empty bubble for files sent without words", async () => {
    await renderWithI18n(<MessageList label="Chat" messages={[{ id: "f", author: "user", text: "", under: <p>shot.png</p> }]} />);
    const mine = screen.getByRole("article", { name: "You" });
    expect(mine.querySelector(".message-bubble")).toBeNull();
    expect(mine).toHaveTextContent("shot.png");
  });

  it("while a message is on its way: Send waits and says so, and what is typed meanwhile stays", async () => {
    const user = userEvent.setup();
    const onSend = vi.fn<(text: string) => void>();
    await renderWithI18n(<Composer label="Message" value="more" onChange={() => {}} onSend={onSend} sending />);
    const send = screen.getByRole("button", { name: /Sending/ });
    expect(send).toBeDisabled();
    expect(send).toHaveAttribute("aria-busy", "true");
    await user.type(screen.getByRole("textbox", { name: "Message" }), "{Enter}");
    expect(onSend).not.toHaveBeenCalled();
  });

  it("calls a notice so in Russian", async () => {
    await renderWithI18n(<MessageList label="Чат" messages={[{ id: "n", author: "notice", text: "x" }]} />, "ru");
    expect(screen.getByRole("article")).toHaveAccessibleName("Уведомление");
  });
});

describe("ChatWelcome", () => {
  const suggestions = [
    { id: "a", title: "Why this way", text: "Why did you do it this way?", icon: moveUpIcon },
    { id: "b", title: "What is left", text: "What is left?", icon: moveUpIcon },
  ];

  it("greets with cards of questions that only put their words into the composer", async () => {
    const user = userEvent.setup();
    const onPick = vi.fn<(text: string) => void>();
    const { container } = await renderWithI18n(
      <ChatWelcome title="Hello" text="Ask about the task." suggestions={suggestions} suggestionsLabel="To start with" onPick={onPick} />);
    expect(screen.getByText("Hello")).toBeInTheDocument();
    const cards = screen.getByRole("list", { name: "To start with" });
    expect(within(cards).getAllByRole("listitem")).toHaveLength(2);
    await user.click(within(cards).getByRole("button", { name: /Why this way/ }));
    expect(onPick).toHaveBeenCalledWith("Why did you do it this way?");
    await expectAccessible(container);
  });

  it("offers no cards when nothing can be asked", async () => {
    await renderWithI18n(<ChatWelcome text="Read only." suggestions={suggestions} />);
    expect(screen.getByText("Read only.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });
});
