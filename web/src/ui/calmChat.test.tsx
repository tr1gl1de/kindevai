// KIN-677: a calm conversation — who and when once per turn, one quiet row for a group of tool calls, a composer with one
// line of help, a decision card without badges. The look itself (tone, lines, radii) is in test/calmChatStyles.test.ts.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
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
  ({ id, author: "agent", text: `words ${id}`, by: { id: "agent", name: "Agent", at: at(minute) }, ...over });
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
    expect(second.querySelector(".message-when time")).toHaveAttribute("datetime", at(1));
    await expectAccessible(container);
  });

  it("is said again after a pause, for another author, for another person and after an event", async () => {
    const person = (id: string, minute: number, name: string) => says(id, minute, { author: "user", by: { id: name, name, at: at(minute) } });
    await renderWithI18n(<MessageList label="Chat" messages={[
      says("a", 0), says("b", 5), person("c", 6, "You"), person("d", 6, "A colleague"), says("e", 7),
      { id: "n", author: "notice", text: "A new plan" }, says("f", 8),
    ]} />);
    expect(lines().map((l) => l.split(" · ")[0])).toEqual(["Agent", "Agent", "You", "A colleague", "Agent", "", "Agent"]);
  });

  it("starts a new turn when a message is about something else, or about nothing any more", async () => {
    const about = (id: string, words?: string) => says(id, 1, { by: { id: "agent", name: "Agent", at: at(1), about: words } });
    await renderWithI18n(<MessageList label="Chat" messages={[about("a", "plan 2"), about("b", "plan 2"), about("c", "plan 3"), about("d")]} />);
    expect(lines()[0]).toMatch(/^Agent · .* · plan 2$/);
    expect(lines()[1]).toBe("");
    expect(lines()[2]).toMatch(/^Agent · .* · plan 3$/);
    expect(lines()[3]).toMatch(/^Agent · [^·]+$/);
  });

  it("compares a subject drawn as an element by its key", async () => {
    const about = (id: string, key: string) => says(id, 1, { by: { id: "agent", name: "Agent", at: at(1), about: <b>{key}</b>, aboutKey: key } });
    await renderWithI18n(<MessageList label="Chat" messages={[about("a", "r2"), about("b", "r2"), about("c", "r3")]} />);
    expect(lines().map((l) => l !== "")).toEqual([true, false, true]);
  });

  it("never joins two people who are shown under one name", async () => {
    const colleague = (id: string, who: string) => says(id, 1, { author: "user", by: { id: who, name: "A colleague", at: at(1) } });
    await renderWithI18n(<MessageList label="Chat" messages={[colleague("a", "u1"), colleague("b", "u2"), colleague("c", "u2")]} />);
    expect(lines().map((l) => l !== "")).toEqual([true, true, false]);
  });

  it("measures a turn from its first message, not from the one before", async () => {
    await renderWithI18n(<MessageList label="Chat" messages={[says("a", 0), says("b", 3), says("c", 6), says("d", 9)]} />);
    expect(lines().map((l) => l !== "")).toEqual([true, false, true, false]);
  });
});

describe("tool calls (criterion 2)", () => {
  const call = (id: string, status: ToolCall["status"] = "done"): ToolCall => ({ id, tool: "Bash", summary: `run ${id}`, status, at: at(0), durationMs: 1000 });

  it("are one shut row for a group, from two calls on", async () => {
    await renderWithI18n(<ToolCallList tools={{ calls: [call("a"), call("b")] }} />);
    expect(screen.getAllByRole("button")).toHaveLength(1);
    expect(screen.getByRole("button", { name: /^Used 2 tools.*Bash run b$/ })).toHaveAttribute("aria-expanded", "false");
  });

  it.each([["en", /^Used 3 tools ?1 failed/], ["ru", /с ошибкой: 1/]] as const)("say in words how many failed (%s)", async (lng, name) => {
    await renderWithI18n(<ToolCallList tools={{ calls: [call("a"), call("b", "failed"), call("c")] }} />, lng);
    const row = screen.getByRole("button", { name });
    // Its own mark, apart from the title, which may be cut.
    const mark = row.querySelector(".activity-fold-failed")!;
    expect(mark).toHaveTextContent(lng === "en" ? "1 failed" : "с ошибкой: 1");
    expect(mark.querySelector("svg")).not.toBeNull();
    expect(row.closest(".activity-fold")).toHaveAttribute("data-status", "failed");
  });

  it("open a group with a failure once nothing runs, and leave it as the reader puts it", async () => {
    const user = userEvent.setup();
    const list = (...calls: ToolCall[]) => <I18nextProvider i18n={i18n}><ToolCallList tools={{ calls }} /></I18nextProvider>;
    const { rerender, i18n } = await renderWithI18n(<ToolCallList tools={{ calls: [call("a", "failed"), call("b", "running")] }} />);
    const group = () => screen.getByRole("button", { name: /^Used/ });
    expect(group()).toHaveAttribute("aria-expanded", "false");
    expect(group()).toHaveAccessibleName(/1 failed/); // told while the next one runs too
    rerender(list(call("a", "failed"), call("b")));
    expect(group()).toHaveAttribute("aria-expanded", "true");
    await user.click(group());
    rerender(list(call("a", "failed"), call("b"), call("c", "running")));
    rerender(list(call("a", "failed"), call("b"), call("c")));
    expect(group()).toHaveAttribute("aria-expanded", "false");
  });

  it("keep an open row and the focus in it when a second call makes them a group", async () => {
    const user = userEvent.setup();
    const { rerender, i18n } = await renderWithI18n(<ToolCallList tools={{ calls: [call("a", "running")] }} />);
    const row = screen.getByRole("button", { name: /^Bash/ });
    await user.click(row);
    expect(row).toHaveFocus();
    rerender(<I18nextProvider i18n={i18n}><ToolCallList tools={{ calls: [call("a"), call("b", "running")] }} /></I18nextProvider>);
    expect(screen.getByRole("button", { name: /^Used 2 tools/ })).toHaveAttribute("aria-expanded", "true");
    expect(row).toBeVisible();
    expect(row).toHaveFocus();
    expect(row).toHaveAttribute("aria-expanded", "true");
  });

  it("become a shut group when the reader was not in the first one", async () => {
    const { rerender, i18n } = await renderWithI18n(<ToolCallList tools={{ calls: [call("a", "running")] }} />);
    rerender(<I18nextProvider i18n={i18n}><ToolCallList tools={{ calls: [call("a"), call("b", "running")] }} /></I18nextProvider>);
    expect(screen.getByRole("button", { name: /^Used 2 tools/ })).toHaveAttribute("aria-expanded", "false");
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
