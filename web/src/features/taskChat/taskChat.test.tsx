// KIN-421: the task chat — ask, the wait reason, the streamed answer with the thinking folded, retry, stop, edit and
// resend, the fresh session, the limits; EN and RU, axe, phone width.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import type { TaskChat as Chat, TaskChatLive, TaskChatMessage, TaskChatTurn } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { gather } from "./api";
import { TaskChat } from "./TaskChat";

const base = "/api/tasks/t1/chat";
const at = "2026-12-16T10:00:00Z";
const turn = (state: TaskChatTurn["state"], extra: Partial<TaskChatTurn> = {}): TaskChatTurn =>
  ({ id: "c1", state, number: 1, createdAt: at, updatedAt: at, ...extra });
const question = (t: TaskChatTurn, extra: Partial<TaskChatMessage> = {}): TaskChatMessage =>
  ({ id: "m1", role: "user", author: "u1", text: "Why is the cache here?", createdAt: at, turn: t, ...extra });
const answer: TaskChatMessage = {
  id: "a1", role: "assistant", author: "agent/claude", text: "Because **reads** repeat.", replyTo: "m1", agent: "claude", model: "opus",
  usage: { inputTokens: 10, outputTokens: 5, cacheReadTokens: 0, cacheWriteTokens: 0, costUsd: 0.0123, turns: 1 }, workMs: 12_000, createdAt: at,
};
const chat = (over: Partial<Chat> = {}): Chat => ({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000, ...over });

async function show(locale: Locale = "en", canManage = false) {
  server.use(http.get("/api/auth/me", () => json(owner)));
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <TaskChat taskId="t1" canManage={canManage} />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

describe("task chat (KIN-421)", () => {
  let restore = () => {};
  afterEach(() => restore());

  it("asks with a request key, says why the question waits and stops it", async () => {
    let state = chat();
    const asked: unknown[] = [];
    let cancelled = "";
    server.use(
      http.get(base, () => json(state)),
      http.post(`${base}/messages`, async ({ request }) => {
        asked.push(await request.json());
        const q = question(turn("QUEUED"));
        state = chat({ messages: [q], active: q.turn!, wait: { code: "no_runner" } });
        return json({ message: q, wait: state.wait }, 202);
      }),
      http.post(`${base}/messages/m1/cancel`, () => {
        cancelled = "m1";
        const q = question(turn("CANCELLED"));
        state = chat({ messages: [q] });
        return json(q.turn);
      }),
    );
    const { container } = await show();
    const user = userEvent.setup();
    expect(await screen.findByText(/Ask the agent about this task/)).toBeInTheDocument();
    await expectAccessible(container);
    const box = screen.getByRole("textbox", { name: "Your question to the agent" });
    await fill(user, box, "Why is the cache here?");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(asked).toHaveLength(1));
    expect(asked[0]).toMatchObject({ text: "Why is the cache here?", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) as unknown });
    expect(await screen.findByText(/no machine of this project is online/)).toBeInTheDocument();
    expect(box).toHaveValue("");
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(cancelled).toBe("m1"));
    expect(await screen.findByText("Stopped.")).toBeInTheDocument();
  });

  it("streams the answer with the thinking folded, then shows the stored one with time, cost and a fresh session", async () => {
    const running = question(turn("RUNNING"));
    let state = chat({ messages: [running], active: running.turn! });
    const reads: string[] = [];
    let n = 0;
    server.use(
      http.get(base, () => json(state)),
      http.get(`${base}/turns/c1/live`, ({ request }) => {
        reads.push(new URL(request.url).search);
        n += 1;
        const live: TaskChatLive = n === 1
          ? { turn: turn("RUNNING"), answer: { state: "text", text: "Because ", from: 0, next: 8 },
              thinking: { state: "text", text: "Looking at the cache.", from: 0, next: 21, active: true } }
          : { turn: turn("ANSWERED"), answer: { state: "ended", from: 8, next: 8 }, thinking: { state: "ended", from: 21, next: 21, active: false } };
        if (n > 1) state = chat({ messages: [question(turn("ANSWERED")), { ...answer, freshSession: true }] });
        return json(live);
      }),
    );
    const { container } = await show();
    expect(await screen.findByText("Because")).toBeInTheDocument();
    const fold = screen.getByText("Thinking").closest("details")!;
    expect(fold).not.toHaveAttribute("open");
    expect(within(fold).getByText("Looking at the cache.", { selector: "p" })).toBeInTheDocument();
    await expectAccessible(container);
    expect(await screen.findByText("reads", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(reads[0]).toBe("?after=0&thinkingAfter=0");
    expect(reads[1]).toBe("?after=8&thinkingAfter=21");
    expect(screen.getByText("claude · opus · took 12 sec · $0.0123")).toBeInTheDocument();
    expect(screen.getByText(/Answered in a fresh session/)).toBeInTheDocument();
    expect(screen.queryByText("Thinking")).toBeNull();
  });

  it("sends a failed question again and edits the last one back into the composer", async () => {
    const failed = question(turn("FAILED", { reason: "no answer within 5m0s; send it again" }));
    let retried = false;
    server.use(
      http.get(base, () => json(chat({ messages: [failed] }))),
      http.post(`${base}/messages/m1/retry`, () => {
        retried = true;
        return json({ message: question(turn("QUEUED", { number: 2 })), wait: null }, 202);
      }),
    );
    const { container } = await show();
    const user = userEvent.setup();
    expect(await screen.findByText("No answer came.")).toBeInTheDocument();
    expect(screen.getByText("Technical details")).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "Edit and resend" }));
    expect(screen.getByRole("textbox", { name: "Your question to the agent" })).toHaveValue("Why is the cache here?");
    expect(screen.getByRole("textbox", { name: "Your question to the agent" })).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Send again" }));
    await waitFor(() => expect(retried).toBe(true));
  });

  it("says when the hourly limit is reached and when the question is too long", async () => {
    server.use(
      http.get(base, () => json(chat({ maxMessageChars: 10 }))),
      http.post(`${base}/messages`, () => HttpResponse.json({ error: "rate_limited", message: "x", code: "hourly_message_limit", limit: 30, retryAfterSec: 600 }, { status: 429 })),
    );
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Your question to the agent" });
    await fill(user, box, "Far too long a question");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent("The question is longer than 10 characters.");
    await user.clear(box);
    await fill(user, box, "Short?");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("You reached the limit of 30 messages an hour. Try again in 10 min."));
    expect(box).toHaveValue("Short?");
  });

  it("in Russian on a phone: the wait reason with the detail folded, read-only for a non-member", async () => {
    restore = stubViewport(320);
    const q = question(turn("QUEUED"), { author: "u2" });
    server.use(http.get(base, () => json(chat({ messages: [q], active: q.turn!, wait: { code: "busy", detail: "r1: 2 of 2" }, canAsk: false }))));
    const { container } = await show("ru");
    expect(await screen.findByText(/все машины, которые могут ответить, заняты/)).toBeInTheDocument();
    expect(screen.getByText("Технические подробности")).toBeInTheDocument();
    expect(screen.getByText("Спрашивать агента могут только участники проекта. Чат можно читать.")).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).toBeNull();
    await expectAccessible(container);
  });

  it("offers Stop only to the asker or a manager", async () => {
    const q = question(turn("QUEUED"), { author: "u2" });
    server.use(http.get(base, () => json(chat({ messages: [q], active: q.turn! }))));
    await show();
    expect(await screen.findByText("Waiting for a machine to answer…")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop" })).toBeNull();
  });
});

describe("gather (KIN-420 cursors)", () => {
  it("appends what follows on and starts anew when the older part is gone", () => {
    const r = (text: string, from: number, next: number): TaskChatLive => ({ turn: turn("RUNNING"), answer: { state: "text", text, from, next },
      thinking: { state: "off", from: 0, next: 0, active: false } });
    const one = gather(undefined, r("Hel", 0, 3));
    const two = gather(one, r("lo", 3, 5));
    expect(two.answer).toBe("Hello");
    expect(two.thinkingOn).toBe(false);
    const cut = gather(two, r("world", 90, 95));
    expect(cut.answer).toBe("world");
    expect(cut.after).toBe(95);
  });
});
