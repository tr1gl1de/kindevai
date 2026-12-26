// KIN-677: a calm conversation — who and when once per turn, one quiet row for a group of tool calls, a composer with one
// line of help, a decision card without badges. The look itself (tone, lines, radii) is in test/calmChatStyles.test.ts.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { ToolCall } from "../api/types";
import { expectAccessible, renderWithI18n } from "../test/render";
import { ActivityFold } from "./ActivityFold";
import { Composer } from "./Composer";
import { DecisionCard } from "./DecisionCard";
import { MessageList, type ChatMessage } from "./MessageList";
import { ToolCallList } from "./ToolCalls";

const at = (minute: number) => `2026-12-17T09:${String(minute).padStart(2, "0")}:00Z`;
const says = (id: string, minute: number, over: Partial<ChatMessage> = {}): ChatMessage =>
  ({ id, author: "agent", text: `words ${id}`, by: { name: "Agent", at: at(minute) }, ...over });
/** The lines over the messages that are in sight, by message. */
const lines = () => screen.getAllByRole("article").map((a) => a.querySelector(".message-meta")?.textContent ?? "");

describe("who and when (criterion 2)", () => {
  it("is said over the first message of a turn, and read out for the others", async () => {
    const { container } = await renderWithI18n(<MessageList label="Chat" messages={[says("a", 0), says("b", 1), says("c", 2)]} />);
    const [first, ...rest] = lines();
    expect(first).toMatch(/^Agent · /);
    expect(rest).toEqual(["", ""]);
    const second = screen.getAllByRole("article")[1]!;
    expect(second).toHaveAttribute("data-follows");
    expect(second.querySelector(".visually-hidden time")).toHaveAttribute("datetime", at(1));
    await expectAccessible(container);
  });

  it("is said again after a pause, for another author, for another person and after an event", async () => {
    const person = (id: string, minute: number, name: string) => says(id, minute, { author: "user", by: { name, at: at(minute) } });
    await renderWithI18n(<MessageList label="Chat" messages={[
      says("a", 0), says("b", 5), person("c", 6, "You"), person("d", 6, "A colleague"), says("e", 7),
      { id: "n", author: "notice", text: "A new plan" }, says("f", 8),
    ]} />);
    expect(lines().map((l) => l.split(" · ")[0])).toEqual(["Agent", "Agent", "You", "A colleague", "Agent", "", "Agent"]);
  });

  it("keeps what is new in a message that goes on: what it is about", async () => {
    const about = (id: string, words: string) => says(id, 1, { by: { name: "You", at: at(1), about: words }, author: "user" });
    await renderWithI18n(<MessageList label="Chat" messages={[about("a", "question"), about("b", "question"), about("c", "instruction")]} />);
    expect(lines()[0]).toMatch(/ · question$/);
    expect(lines().slice(1)).toEqual(["", "instruction"]);
  });
});

describe("tool calls (criterion 2)", () => {
  const call = (id: string, status: ToolCall["status"] = "done"): ToolCall => ({ id, tool: "Bash", summary: `run ${id}`, status, at: at(0), durationMs: 1000 });

  it("are one shut row for a group, from two calls on", async () => {
    await renderWithI18n(<ToolCallList tools={{ calls: [call("a"), call("b")] }} />);
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(screen.getByRole("button", { name: /^Used 2 tools.*Bash run b$/ })).toHaveAttribute("aria-expanded", "false");
  });

  it.each([["en", /^Used 3 tools, 1 failed/], ["ru", /, с ошибкой: 1/]] as const)("say in words how many failed (%s)", async (lng, name) => {
    await renderWithI18n(<ToolCallList tools={{ calls: [call("a"), call("b", "failed"), call("c")] }} />, lng);
    expect(screen.getByRole("button", { name })).toBeInTheDocument();
  });

  it("are rows at once inside a fold that names them already", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<ActivityFold title="3 steps"><ToolCallList tools={{ calls: [call("a"), call("b"), call("c")] }} /></ActivityFold>);
    await user.click(screen.getByRole("button", { name: "3 steps" }));
    expect(within(screen.getByRole("list", { name: "Tool calls" })).getAllByRole("button", { name: /^Bash/ })).toHaveLength(3);
    expect(screen.queryByRole("button", { name: /Used/ })).toBeNull();
  });
});

describe("composer (criterion 3)", () => {
  const box = (props: Partial<Parameters<typeof Composer>[0]> = {}) => <Composer label="Message" value="" onChange={() => {}} onSend={() => {}} {...props} />;

  it("shows one thing under the text: the hint, with the keys read out only", async () => {
    await renderWithI18n(box({ hint: "The agent reads the task." }));
    const hint = document.querySelector(".composer-hint")!;
    expect(hint).toHaveAttribute("title", "The agent reads the task.");
    expect(within(hint as HTMLElement).getByText("Enter sends, Shift+Enter starts a new line.")).toHaveClass("visually-hidden");
    expect(screen.getByRole("textbox")).toHaveAccessibleDescription("Enter sends, Shift+Enter starts a new line. The agent reads the task.");
  });

  it.each([[false, true], [true, false]])("quiet: %s — Send is the main button: %s", async (quiet, main) => {
    await renderWithI18n(box({ quiet }));
    expect(screen.getByRole("button", { name: "Send" }).classList.contains("primary")).toBe(main);
  });
});

describe("decision card (criterion 4)", () => {
  const card = (props: Partial<Parameters<typeof DecisionCard>[0]> = {}) => (
    <DecisionCard heading="The agent asks you" question="Which path?" options={[{ id: "a", label: "Copy" }, { id: "b", label: "Alter" }]}
      recommended="a" state="open" canAnswer onAnswer={() => {}} {...props} />
  );

  it("recommends in plain words, still a part of the option's name", async () => {
    const { container } = await renderWithI18n(card());
    expect(screen.getByRole("button", { name: "Copy Recommended" })).toBeInTheDocument();
    expect(container.querySelector(".badge")).toBeNull();
  });

  it("marks the chosen option by a fill and by a check with the word; the state is a word, not a badge", async () => {
    const { container } = await renderWithI18n(card({ state: "answered", answer: "b" }));
    const chosen = screen.getByRole("listitem", { name: "Alter" });
    expect(chosen).toHaveAttribute("data-chosen");
    expect(within(chosen).getByText("Chosen").querySelector("svg")).not.toBeNull();
    expect(screen.getByText("Answered")).toBeInTheDocument();
    expect(container.querySelector(".badge")).toBeNull();
    await expectAccessible(container);
  });
});

describe("untrusted Markdown (criterion 5)", () => {
  it("stays text without a frame around the answer: no markup, no script address, no fetched image", async () => {
    const { container } = await renderWithI18n(<MessageList label="Chat" messages={[says("a", 0, {
      text: "<script>alert(1)</script> <img src=x onerror=alert(1)>\n\n[go](javascript:alert(1)) ![pixel](https://evil.example/p.png)\n\n[site](https://example.com)",
    })]} />);
    expect(container.querySelector("script, img, iframe, [onerror]")).toBeNull();
    expect(screen.getAllByRole("link").map((l) => l.getAttribute("href"))).toEqual(["https://example.com"]);
    expect(screen.getByRole("link").getAttribute("rel")).toMatch(/noopener/);
  });
});
