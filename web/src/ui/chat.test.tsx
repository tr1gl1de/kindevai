// KIN-429: the shared chat building blocks — the composer, the list of messages, a code block, folded activity and the
// actions of a message. What a real browser must show (keyboard, scrolling, the phone's keyboard) is in e2e/chat.e2e.ts.
import { act, fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { I18nextProvider } from "react-i18next";
import { afterEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { ActivityFold } from "./ActivityFold";
import { Composer } from "./Composer";
import { Markdown } from "./Markdown";
import { MessageActions } from "./MessageActions";
import { MessageList, type ChatMessage } from "./MessageList";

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

/** jsdom has no layout: the sizes a scrolling box would have. */
function layout(el: HTMLElement, box: { scrollHeight: number; clientHeight: number }) {
  Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => box.scrollHeight });
  Object.defineProperty(el, "clientHeight", { configurable: true, get: () => box.clientHeight });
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
});

describe("Composer", () => {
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
    expect(composer.style.getPropertyValue("--keyboard-inset")).toBe(`${window.innerHeight - 460}px`);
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

  it("goes to the bottom when the person sends, even from above and with the answer already begun", async () => {
    const { again } = await list(talk);
    const log = screen.getByRole("log", { name: "Chat" });
    layout(log, { scrollHeight: 900, clientHeight: 300 });
    log.scrollTop = 0;
    fireEvent.scroll(log);
    again([...talk, { id: "3", author: "user", text: "Mine" }, { id: "4", author: "agent", text: "", streaming: true }]);
    expect(log.scrollTop).toBe(900);
  });

  it("announces that the agent answers and then the answer once, never each streamed word", async () => {
    const at = (text: string, streaming: boolean): ChatMessage[] => [...talk, { id: "5", author: "agent", text, streaming }];
    const { again } = await list(talk);
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("");
    again(at("The", true));
    expect(status).toHaveTextContent("The agent is answering…");
    again(at("The plan **keeps**", true));
    expect(status).toHaveTextContent("The agent is answering…");
    expect(within(screen.getByRole("log")).getAllByRole("article")[2]).toHaveAttribute("aria-busy", "true");
    again(at("The plan **keeps** two steps.", false));
    expect(status).toHaveTextContent("Answer ready: The plan keeps two steps.");
    expect(screen.getByRole("log")).toHaveAttribute("aria-live", "off");
  });
});

describe("ActivityFold", () => {
  it("is one line until opened", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(
      <ActivityFold title="Thinking" summary="Reading the plan and the diff">
        <p>First I read the plan.</p>
      </ActivityFold>,
    );
    const fold = container.querySelector("details")!;
    expect(fold).not.toHaveAttribute("open");
    expect(screen.getByText("Reading the plan and the diff")).toBeInTheDocument();
    await user.click(screen.getByText("Thinking"));
    expect(fold).toHaveAttribute("open");
    expect(screen.getByText("First I read the plan.")).toBeVisible();
    await expectAccessible(container);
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
