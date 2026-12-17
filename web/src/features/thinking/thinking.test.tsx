import { fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AttemptThinking as Answer } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { AttemptThinking } from "./ThinkingBlock";
import { FOLLOW_MS, MAX_THINKING_CHARS, PEEK_MS } from "./useThinking";

const PATH = "/api/tasks/t1/steps/s1/attempts/2/thinking";
const answer = (a: Partial<Answer>): Answer => ({ state: "text", from: 0, next: 0, active: false, ...a });
const block = (p: { live?: boolean; agent?: string } = {}) =>
  <AttemptThinking taskId="t1" stepId="s1" fence={2} live={p.live ?? true} agent={p.agent ?? "claude"} />;

/** Every read gets the next answer, the last one again and again; returns the queries asked. */
function answers(...list: (Answer | number)[]) {
  const asked: string[] = [];
  server.use(http.get(PATH, ({ request }) => {
    const a = list[Math.min(asked.length, list.length - 1)]!;
    asked.push(new URL(request.url).search);
    return typeof a === "number" ? apiError(a, "internal") : json(a);
  }));
  return asked;
}

beforeEach(() => {
  window.localStorage.clear();
  vi.useFakeTimers({ shouldAdvanceTime: true });
  return () => vi.useRealTimers();
});

describe("AttemptThinking", () => {
  it("is folded at first and asks only whether the agent is thinking", async () => {
    const asked = answers(answer({ active: true, next: 5 }));
    await renderWithI18n(block());
    expect(await screen.findByText("thinking now")).toBeVisible();
    expect(screen.getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "false");
    await vi.advanceTimersByTimeAsync(PEEK_MS);
    await waitFor(() => expect(asked).toEqual(["?peek=1", "?peek=1"]));
    expect(screen.queryByRole("region", { name: "Thinking" })).toBeNull();
  });

  it("opens, follows from where it stopped and shows markup as text", async () => {
    const asked = answers(answer({ text: "<b>First</b>\n", next: 13 }), answer({ text: "second", from: 13, next: 19 }), answer({ from: 19, next: 19 }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    const region = await screen.findByRole("region", { name: "Thinking" });
    expect(region).toHaveTextContent("<b>First</b>");
    await vi.advanceTimersByTimeAsync(FOLLOW_MS);
    await waitFor(() => expect(region).toHaveTextContent("<b>First</b> second"));
    expect(asked.slice(0, 2)).toEqual(["?after=0", "?after=13"]);
    expect(region).toHaveAttribute("tabindex", "0");
    await expectAccessible(region.closest("div.thinking") as HTMLElement);
    expect(region.closest("[aria-live]")).toHaveAttribute("aria-live", "off"); // a stream does not flood a screen reader
  });

  it("shows a thought's title as one", async () => {
    answers(answer({ text: "**Reading the repository**\nIt has **two** callers", next: 50 }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    expect((await screen.findByText("Reading the repository")).tagName).toBe("STRONG");
    expect(screen.getByRole("region", { name: "Thinking" })).toHaveTextContent("It has **two** callers");
  });

  it("remembers in the browser whether it was open, and nothing else", async () => {
    answers(answer({ text: "a secret thought", next: 16 }));
    await renderWithI18n(block());
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await user.click(await screen.findByText("Thinking"));
    expect(await screen.findByText("a secret thought")).toBeVisible();
    expect({ ...window.localStorage }).toMatchObject({ "kindevai.thinking": "open" });
    expect(JSON.stringify({ ...window.localStorage })).not.toContain("secret");
    await user.click(screen.getByText("Thinking"));
    await waitFor(() => expect(window.localStorage.getItem("kindevai.thinking")).toBeNull());
  });

  it("says that nothing is kept once the attempt ended, and stops asking", async () => {
    const asked = answers(answer({ text: "a secret thought", next: 16 }), answer({ state: "ended" }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    expect(await screen.findByText("a secret thought")).toBeVisible();
    await vi.advanceTimersByTimeAsync(FOLLOW_MS);
    expect(await screen.findByText(/Thoughts are not stored/)).toBeVisible();
    expect(screen.queryByText("a secret thought")).toBeNull();
    await vi.advanceTimersByTimeAsync(5 * PEEK_MS);
    expect(asked).toHaveLength(2);
  });

  it.each([
    ["waiting", /Nothing yet/],
    ["hidden", /The model is thinking, but Claude Code does not show its thoughts/],
    ["none", /The machine sends no thoughts/],
  ] as const)("says plainly why there is no text: %s", async (state, words) => {
    answers(answer({ state }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    expect(await screen.findByText(words)).toBeVisible();
  });

  it("says when the reads fail, goes on and recovers", async () => {
    answers(500, 500, 500, answer({ text: "back", next: 4 }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    await vi.advanceTimersByTimeAsync(2 * PEEK_MS + 500);
    expect(await screen.findByText(/cannot be read/)).toBeVisible();
    await vi.advanceTimersByTimeAsync(PEEK_MS);
    expect(await screen.findByText("back")).toBeVisible();
    expect(screen.queryByText(/cannot be read/)).toBeNull();
  });

  it("shows nothing more to a reader who lost the access", async () => {
    const asked = answers(answer({ text: "a secret thought", next: 16 }), 404);
    window.localStorage.setItem("kindevai.thinking", "open");
    const { container } = await renderWithI18n(block());
    expect(await screen.findByText("a secret thought")).toBeVisible();
    await vi.advanceTimersByTimeAsync(FOLLOW_MS);
    await waitFor(() => expect(container).toBeEmptyDOMElement());
    await vi.advanceTimersByTimeAsync(3 * PEEK_MS);
    expect(asked).toHaveLength(2);
  });

  it("starts over when the part in between is gone, and says so", async () => {
    answers(answer({ text: "old part", next: 8 }), answer({ text: "new part", from: 500, next: 508 }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    const region = await screen.findByRole("region", { name: "Thinking" });
    await vi.advanceTimersByTimeAsync(FOLLOW_MS);
    await waitFor(() => expect(region).toHaveTextContent("The beginning is not shown: this is the last part only. new part"));
    expect(region).not.toHaveTextContent("old part");
  });

  it("does not ask while the page is hidden, and at once when it is seen again", async () => {
    const asked = answers(answer({ state: "waiting" }));
    await renderWithI18n(block());
    await waitFor(() => expect(asked).toHaveLength(1));
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    await vi.advanceTimersByTimeAsync(5 * PEEK_MS);
    expect(asked).toHaveLength(1);
    hidden.mockReturnValue(false);
    fireEvent(document, new Event("visibilitychange"));
    await waitFor(() => expect(asked).toHaveLength(2));
    hidden.mockRestore();
  });

  it("keeps a bounded part of a very talkative agent", async () => {
    let next = 0;
    server.use(http.get(PATH, () => {
      const from = next;
      next += 30_000;
      return json(answer({ text: "x".repeat(30_000), from, next }));
    }));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    const region = await screen.findByRole("region", { name: "Thinking" });
    await vi.advanceTimersByTimeAsync(6 * FOLLOW_MS);
    await waitFor(() => expect(region).toHaveTextContent(/The beginning is not shown/));
    expect(region.textContent.length).toBeLessThan(MAX_THINKING_CHARS + 100);
  });

  it("scrolls by itself only while the reader is at the end", async () => {
    let n = 0;
    server.use(http.get(PATH, () => json(answer({ text: `line ${n}\n`, from: 7 * n, next: 7 * ++n }))));
    window.localStorage.setItem("kindevai.thinking", "open");
    await renderWithI18n(block());
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const region = await screen.findByRole("region", { name: "Thinking" });
    Object.defineProperties(region, { scrollHeight: { value: 1000 }, clientHeight: { value: 200 } });
    await vi.advanceTimersByTimeAsync(FOLLOW_MS);
    await waitFor(() => expect(region.scrollTop).toBe(1000));
    region.scrollTop = 100;
    fireEvent.scroll(region);
    await vi.advanceTimersByTimeAsync(2 * FOLLOW_MS);
    expect(region.scrollTop).toBe(100);
    await user.click(screen.getByRole("button", { name: "To the latest thoughts" }));
    expect(region.scrollTop).toBe(1000);
    expect(region).toHaveFocus();
  });

  it("shows nothing for an agent without an AI, or when switched off; one line after the end, in Russian too", async () => {
    const asked = answers(answer({ state: "off" }));
    const { container, unmount } = await renderWithI18n(block({ agent: "mock" }));
    expect(container).toBeEmptyDOMElement();
    expect(asked).toHaveLength(0);
    unmount();
    const off = await renderWithI18n(block());
    await waitFor(() => expect(asked).toHaveLength(1));
    await waitFor(() => expect(off.container).toBeEmptyDOMElement());
    off.unmount();
    await renderWithI18n(block({ live: false }), "ru");
    expect(await screen.findByText(/Ход мыслей не сохраняется/)).toBeVisible();
    expect(asked).toHaveLength(1);
  });
});
