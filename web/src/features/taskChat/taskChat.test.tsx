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
import { ApiError } from "../../api/client";
import { gather, LIVE_POLL_MS, liveDelay, MAX_LIVE_BACKOFF_MS } from "./api";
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

  it("an empty chat greets and offers questions; a card fills the composer, the round Send sends it", async () => {
    const asked: { text: string }[] = [];
    server.use(
      http.get(base, () => json(chat())),
      http.post(`${base}/messages`, async ({ request }) => {
        asked.push((await request.json()) as { text: string });
        const q = question(turn("QUEUED"));
        return json({ message: q, wait: null }, 202);
      }),
    );
    const { container } = await show();
    const user = userEvent.setup();
    expect(await screen.findByText("What would you like to know about this task?")).toBeInTheDocument();
    const cards = screen.getByRole("list", { name: "Questions to start with" });
    expect(within(cards).getAllByRole("button")).toHaveLength(3);
    await expectAccessible(container);
    await user.click(within(cards).getByRole("button", { name: /What is left/ }));
    const box = screen.getByRole("textbox", { name: "Your question to the agent" });
    expect(box).toHaveValue("What is left to do on this task?");
    expect(box).toHaveFocus();
    expect(asked).toHaveLength(0); // a card never sends by itself
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(asked).toHaveLength(1));
    expect(asked[0]!.text).toBe("What is left to do on this task?");
  });

  it("KIN-582: a suggestion never replaces typed words: the cards go while the field has any", async () => {
    server.use(http.get(base, () => json(chat())));
    await show();
    const user = userEvent.setup();
    await screen.findByRole("list", { name: "Questions to start with" });
    await user.type(screen.getByRole("textbox", { name: "Your question to the agent" }), "mine");
    expect(screen.queryByRole("list", { name: "Questions to start with" })).toBeNull();
  });

  it("greets in Russian; a reader who cannot ask gets no cards", async () => {
    server.use(http.get(base, () => json(chat({ canAsk: false }))));
    await show("ru");
    expect(await screen.findByText(/Спросите агента об этой задаче/)).toBeInTheDocument();
    expect(screen.queryByText("Что вы хотите узнать об этой задаче?")).toBeNull();
    expect(screen.queryByRole("list", { name: "С чего начать" })).toBeNull();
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
    const head = screen.getByRole("button", { name: /Thinking/ });
    expect(head).toHaveAttribute("aria-expanded", "false");
    const fold = head.closest(".activity-fold") as HTMLElement;
    expect(within(fold).getByText("Looking at the cache.", { selector: "p" })).toBeInTheDocument();
    await expectAccessible(container);
    expect(await screen.findByText("reads", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(reads[0]).toBe("?after=0&thinkingAfter=0&toolsAfter=0");
    expect(reads[1]).toBe("?after=8&thinkingAfter=21&toolsAfter=0");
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

describe("task chat tool calls (KIN-497)", () => {
  it("shows the running turn's tool calls live and the stored answer's calls under it, as text", async () => {
    const running = question(turn("RUNNING"));
    let state = chat({ messages: [running], active: running.turn! });
    let n = 0;
    server.use(
      http.get(base, () => json(state)),
      http.get(`${base}/turns/c1/live`, () => {
        n += 1;
        const live: TaskChatLive = n === 1
          ? { turn: turn("RUNNING"), answer: { state: "waiting", from: 0, next: 0 }, thinking: { state: "off", from: 0, next: 0, active: false },
              tools: { calls: [{ tool: "Bash", summary: "rg cache", input: '{"command":"rg cache"}', status: "running", at }] } }
          : { turn: turn("ANSWERED"), answer: { state: "ended", from: 0, next: 0 }, thinking: { state: "off", from: 0, next: 0, active: false } };
        if (n > 1) {
          state = chat({ messages: [question(turn("ANSWERED")), { ...answer, tools: { calls: [
            { tool: "Bash", summary: "rg cache", input: '{"command":"rg cache"}', output: "<img src=x onerror=alert(1)>", status: "done", at, durationMs: 1200 },
          ] } }] });
        }
        return json(live);
      }),
    );
    const { container } = await show();
    expect(await screen.findByRole("button", { name: /Bash.*In progress.*rg cache/ })).toBeInTheDocument();
    await expectAccessible(container);
    const done = await screen.findByRole("button", { name: /Bash.*Done.*1 sec.*rg cache/ }, { timeout: 4000 });
    await userEvent.setup().click(done);
    expect(screen.getAllByLabelText("Output")[0]!.textContent).toBe("<img src=x onerror=alert(1)>");
    expect(container.querySelector("img")).toBeNull();
    await expectAccessible(container);
  });

  it("merges the live reads' calls by id and carries the tool cursor (gather, KIN-540)", () => {
    const idle: TaskChatLive = { turn: turn("RUNNING"), answer: { state: "waiting", from: 0, next: 0 }, thinking: { state: "off", from: 0, next: 0, active: false } };
    const one = gather(undefined, { ...idle, toolsNext: 7, tools: { calls: [{ id: "a", tool: "Read", at, status: "running" }, { id: "b", tool: "Bash", at, status: "running" }] } });
    expect(one.toolsAfter).toBe(7);
    const two = gather(one, { ...idle, toolsNext: 9, tools: { calls: [{ id: "a", tool: "Read", at, status: "done" }, { id: "c", tool: "Edit", at, status: "running" }] } });
    expect(two.tools?.calls.map((c) => `${c.id}:${c.status}`)).toEqual(["a:done", "b:running", "c:running"]);
    expect(two.toolsAfter).toBe(9);
    const quiet = gather(two, { ...idle, toolsNext: 9 });
    expect(quiet.tools).toEqual(two.tools);
    expect(quiet.toolsAfter).toBe(9);
  });

  it("asks the tool calls on from the cursor of the last read (reconnect)", async () => {
    const running = question(turn("RUNNING"));
    server.use(
      http.get(base, () => json(chat({ messages: [running], active: running.turn! }))),
      http.get(`${base}/turns/c1/live`, ({ request }) => {
        const after = new URL(request.url).searchParams.get("toolsAfter");
        const live: TaskChatLive = { turn: turn("RUNNING"), answer: { state: "waiting", from: 0, next: 0 }, thinking: { state: "off", from: 0, next: 0, active: false },
          toolsNext: after === "0" ? 41 : 42, tools: after === "0" ? { calls: [{ id: "a", tool: "Read", at, status: "running" }] } : undefined };
        asks.push(after ?? "");
        return json(live);
      }),
    );
    const asks: string[] = [];
    await show();
    await waitFor(() => expect(asks.length).toBeGreaterThan(1), { timeout: 4000 });
    expect(asks.slice(0, 3)).toEqual(["0", "41", "42"].slice(0, Math.min(3, asks.length)));
  });
});

describe("task chat review (KIN-421 phase 2)", () => {
  it("one question per submission: a double Enter sends one POST; a failed try keeps its key, new text gets a new one", async () => {
    const keys: string[] = [];
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    server.use(
      http.get(base, () => json(chat())),
      http.post(`${base}/messages`, async ({ request }) => {
        const body = (await request.json()) as { text: string; requestKey: string };
        keys.push(body.requestKey);
        if (keys.length === 1) return HttpResponse.json({ error: "internal", message: "x" }, { status: 500 });
        if (keys.length === 2) await held;
        const q = question(turn("QUEUED"), { text: body.text });
        return json({ message: q, wait: null }, 202);
      }),
    );
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Your question to the agent" });
    await fill(user, box, "Why?");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("alert")).toBeInTheDocument(); // the server failed: the text stays
    expect(box).toHaveValue("Why?");
    await user.keyboard("{Enter}{Enter}");
    await waitFor(() => expect(keys).toHaveLength(2));
    expect(keys[1]).toBe(keys[0]); // the same submission tried again
    release();
    await waitFor(() => expect(box).toHaveValue(""));
    expect(keys).toHaveLength(2); // the second Enter sent nothing
    await fill(user, box, "And how?");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(keys).toHaveLength(3));
    expect(keys[2]).not.toBe(keys[0]);
  });

  it("asks a finished answer's question again once, keeps the draft and says when the hourly cap is reached", async () => {
    const asked: string[] = [];
    server.use(
      http.get(base, () => json(chat({ messages: [question(turn("ANSWERED")), answer] }))),
      http.post(`${base}/messages`, async ({ request }) => {
        asked.push(((await request.json()) as { text: string }).text);
        return HttpResponse.json({ error: "rate_limited", message: "x", code: "hourly_message_limit", limit: 30, retryAfterSec: 120 }, { status: 429 });
      }),
    );
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Your question to the agent" });
    await fill(user, box, "A draft");
    await user.dblClick(await screen.findByRole("button", { name: "Retry answer" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("You reached the limit of 30 messages an hour. Try again in 2 min.");
    expect(asked).toEqual(["Why is the cache here?"]);
    expect(box).toHaveValue("A draft");
  });

  it("a FAILED question is sent again with the server's retry, not as a new question", async () => {
    let retried = 0;
    let asked = 0;
    server.use(
      http.get(base, () => json(retried
        ? chat({ messages: [question(turn("QUEUED", { number: 2 }))], active: turn("QUEUED", { number: 2 }) })
        : chat({ messages: [question(turn("FAILED"))] }))),
      http.post(`${base}/messages/m1/retry`, () => {
        retried += 1;
        return json({ message: question(turn("QUEUED", { number: 2 })), wait: null }, 202);
      }),
      http.post(`${base}/messages`, () => {
        asked += 1;
        return json({}, 202);
      }),
    );
    await show();
    const user = userEvent.setup();
    await user.dblClick(await screen.findByRole("button", { name: "Send again" }));
    await waitFor(() => expect(retried).toBe(1));
    expect(await screen.findByText("Waiting for a machine to answer…")).toBeInTheDocument();
    expect(retried).toBe(1);
    expect(asked).toBe(0);
  });

  it("backs off after a refused live read and goes on once it is allowed again", async () => {
    const running = question(turn("RUNNING"));
    let n = 0;
    server.use(
      http.get(base, () => json(chat({ messages: [running], active: running.turn! }))),
      http.get(`${base}/turns/c1/live`, () => {
        n += 1;
        if (n === 1) return HttpResponse.json({ error: "rate_limited", message: "x" }, { status: 429 });
        return json<TaskChatLive>({ turn: turn("RUNNING"), answer: { state: "text", text: "Later.", from: 0, next: 6 },
          thinking: { state: "off", from: 0, next: 0, active: false } });
      }),
    );
    await show();
    expect(await screen.findByText("Later.")).toBeInTheDocument();
    expect(n).toBe(2);
  });

  it("liveDelay: once a second, doubling after failures up to 10 s or Retry-After, none once ended or not allowed", () => {
    const limited = new ApiError(429, "rate_limited");
    expect(liveDelay(false, null, 0)).toBe(LIVE_POLL_MS);
    expect(liveDelay(false, limited, 1)).toBe(2000);
    expect(liveDelay(false, limited, 2)).toBe(4000);
    expect(liveDelay(false, limited, 6)).toBe(MAX_LIVE_BACKOFF_MS);
    expect(liveDelay(false, new ApiError(429, "rate_limited", undefined, undefined, { retryAfterSec: 7 }), 1)).toBe(7000);
    expect(liveDelay(false, new Error("network"), 1)).toBe(2000);
    expect(liveDelay(false, new ApiError(404, "not_found"), 1)).toBe(false);
    expect(liveDelay(false, new ApiError(403, "forbidden"), 1)).toBe(false);
    expect(liveDelay(true, null, 0)).toBe(false);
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
