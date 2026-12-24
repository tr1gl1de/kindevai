// KIN-542: the project chat — history restore, send, older pages, error and empty states; EN and RU, axe, phone width.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ProjectChatMessage, ProjectChatPage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { apiError, heldAnswer, json, server } from "../../test/msw";
import { expectAccessible, fill } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { awaitingAnswer, oldestFirst } from "./api";
import { ProjectChat } from "./ProjectChat";

const base = "/api/projects/p1/orchestrator/messages";
const old = "2026-12-16T10:00:00Z";
const msg = (id: string, cursor: number, role: ProjectChatMessage["role"], text: string, over: Partial<ProjectChatMessage> = {}): ProjectChatMessage =>
  ({ id, cursor, role, text, createdAt: old, ...(role === "user" ? { authorId: "u1" } : {}), ...over });
const page = (messages: ProjectChatMessage[], nextBefore = 0): ProjectChatPage => ({ messages, nextBefore });

async function show(locale: Locale = "en") {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  const view = render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <ProjectChat projectId="p1" userId="u1" />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return { ...view, client };
}

describe("project chat (KIN-542)", () => {
  let restore = () => {};
  afterEach(() => restore());

  it("restores the history, oldest first, on a phone width, and is accessible", async () => {
    restore = stubViewport(375);
    server.use(http.get(base, () => json(page([msg("m2", 2, "assistant", "Done: three tasks."), msg("m1", 1, "user", "Plan the release")]))));
    const { container } = await show();
    expect(await screen.findByText("Plan the release")).toBeInTheDocument();
    expect(screen.getByText("Done: three tasks.")).toBeInTheDocument();
    const text = container.textContent ?? "";
    expect(text.indexOf("Plan the release")).toBeLessThan(text.indexOf("Done: three tasks."));
    await expectAccessible(container);
  });

  it("shows the empty state", async () => {
    server.use(http.get(base, () => json(page([]))));
    await show();
    expect(await screen.findByText(/Write in your own words/)).toBeInTheDocument();
  });

  it("sends free text, clears the field and shows the line", async () => {
    let list = page([]);
    const sent: unknown[] = [];
    server.use(
      http.get(base, () => json(list)),
      http.post(base, async ({ request }) => {
        sent.push(await request.json());
        const m = msg("m1", 1, "user", "What is blocked?", { createdAt: new Date().toISOString() });
        list = page([m]);
        return json(m, 201);
      }),
    );
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    await fill(user, box, "What is blocked?");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(sent).toEqual([{ text: "What is blocked?", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) as unknown }]));
    expect(await screen.findByText("Waiting for the answer…")).toBeInTheDocument();
    await waitFor(() => expect(box).toHaveValue(""));
  });

  it("keeps the text and says why when sending fails", async () => {
    server.use(http.get(base, () => json(page([]))), http.post(base, () => apiError(500, "internal")));
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    await fill(user, box, "Keep me");
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(box).toHaveValue("Keep me");
  });

  it("refuses an empty message without a request", async () => {
    let posts = 0;
    server.use(http.get(base, () => json(page([]))), http.post(base, () => { posts++; return HttpResponse.json({}, { status: 201 }); }));
    await show();
    const user = userEvent.setup();
    await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    await user.keyboard("{Tab}");
    await user.click(screen.getByRole("button", { name: /send/i }));
    expect(await screen.findByText("Write a message first.")).toBeInTheDocument();
    expect(posts).toBe(0);
  });

  it("a colleague's message comes in like an answer: said once, and the reader stays where they are", async () => {
    let list = page([msg("m1", 1, "user", "Plan the release")]);
    server.use(http.get(base, () => json(list)));
    const { client } = await show();
    await screen.findByText("Plan the release");
    const log = screen.getByRole("log");
    Object.defineProperties(log, { scrollHeight: { value: 900, configurable: true }, clientHeight: { value: 300, configurable: true } });
    log.scrollTop = 600; // the end, and from there a few pixels up with the wheel (KIN-633)
    fireEvent.scroll(log);
    fireEvent.wheel(log);
    log.scrollTop = 590;
    fireEvent.scroll(log);
    list = page([msg("m2", 2, "user", "Ship it on Friday", { authorId: "u2" }), ...list.messages]);
    await act(() => client.invalidateQueries({ queryKey: ["project-chat"] }));
    await screen.findByText("Ship it on Friday");
    expect(await screen.findAllByText(/: Ship it on Friday$/)).toHaveLength(1);
    expect(log.scrollTop).toBe(590);
  });

  it("loads older messages with the cursor", async () => {
    const asked: (string | null)[] = [];
    server.use(http.get(base, ({ request }) => {
      const before = new URL(request.url).searchParams.get("before");
      asked.push(before);
      return json(before ? page([msg("m1", 1, "user", "Earlier question")]) : page([msg("m2", 2, "assistant", "Latest answer")], 2));
    }));
    await show();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show older messages" }));
    expect(await screen.findByText("Earlier question")).toBeInTheDocument();
    expect(asked).toContain("2");
  });

  it("KIN-635: the button for older messages heads the log, shows it is reading, and leaves the focus in the log", async () => {
    const older = heldAnswer();
    server.use(http.get(base, async ({ request }) => {
      if (!new URL(request.url).searchParams.get("before")) return json(page([msg("m2", 2, "assistant", "Latest answer")], 2));
      await older.opened();
      return json(page([msg("m1", 1, "user", "Earlier question")]));
    }));
    await show();
    const log = await screen.findByRole("log", { name: /./ });
    const button = await within(log).findByRole("button", { name: "Show older messages" });
    await userEvent.setup().click(button);
    await waitFor(() => expect(button).toHaveAttribute("aria-busy", "true"));
    older.open();
    expect(await within(log).findByText("Earlier question")).toBeInTheDocument();
    await waitFor(() => expect(button).not.toBeInTheDocument());
    await waitFor(() => expect(log).toHaveFocus());
  });

  // The older page is put above what is being read: the button, on top of it, is out of view then (WCAG 2.4.11).
  it("KIN-635: with more still to read, the focus goes to the log, not to the button above the view", async () => {
    server.use(http.get(base, ({ request }) => {
      const before = new URL(request.url).searchParams.get("before");
      return json(before ? page([msg("m2", 2, "user", "Earlier question")], 1) : page([msg("m3", 3, "assistant", "Latest answer")], 2));
    }));
    await show();
    const log = await screen.findByRole("log", { name: /./ });
    await userEvent.setup().click(await within(log).findByRole("button", { name: "Show older messages" }));
    expect(await within(log).findByText("Earlier question")).toBeInTheDocument();
    expect(within(log).getByRole("button", { name: "Show older messages" })).toBeInTheDocument();
    await waitFor(() => expect(log).toHaveFocus());
  });

  it("says the chat is unavailable for someone who may not use it (404)", async () => {
    server.use(http.get(base, () => apiError(404, "not_found")));
    await show();
    expect(await screen.findByText(/Only project managers/)).toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    server.use(http.get(base, () => json(page([]))));
    await show("ru");
    expect(await screen.findByText(/Напишите своими словами/)).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Сообщение оркестратору" })).toBeInTheDocument();
  });

  it("waits only for a recent unanswered question", () => {
    const now = Date.parse("2026-12-16T10:01:00Z");
    expect(awaitingAnswer([msg("1", 1, "user", "q")], now)).toBe(true);
    expect(awaitingAnswer([msg("1", 1, "user", "q"), msg("2", 2, "assistant", "a")], now)).toBe(false);
    expect(awaitingAnswer([msg("1", 1, "user", "q")], now + 3 * 60_000)).toBe(false);
    expect(oldestFirst([page([msg("b", 2, "user", "b")]), page([msg("a", 1, "user", "a")])]).map((m) => m.id)).toEqual(["a", "b"]);
  });

  it("says nothing about the limit until the text comes close to it, then in words how much is left (KIN-577)", async () => {
    server.use(http.get(base, () => json(page([]))));
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    expect(box).not.toHaveAccessibleDescription(/byte|left|8000/);
    await fill(user, box, "a".repeat(7000));
    expect(screen.queryByText(/left|too long/i)).toBeNull();
    await user.clear(box);
    await fill(user, box, "a".repeat(7900));
    expect(screen.getByText("About 100 characters left")).toBeInTheDocument();
    // Two bytes a letter: half as many of them fit.
    await user.clear(box);
    await fill(user, box, "ж".repeat(3900));
    expect(screen.getByText("About 100 characters left")).toBeInTheDocument();
    await user.clear(box);
    await fill(user, box, "ж".repeat(4050));
    expect(screen.getByText(/^Too long by about 50 characters/)).toBeInTheDocument();
  });

  it("counts the limit in UTF-8 bytes, as the server does", async () => {
    let posts = 0;
    server.use(http.get(base, () => json(page([]))), http.post(base, () => { posts++; return HttpResponse.json({}, { status: 201 }); }));
    await show();
    const user = userEvent.setup();
    const box = await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    // 4001 Cyrillic letters are 4001 characters but 8002 bytes: refused, though under 8000 characters.
    await fill(user, box, "ж".repeat(4001));
    await user.keyboard("{Enter}");
    expect(await screen.findByText(/The message is too long/)).toBeInTheDocument();
    expect(posts).toBe(0);
  });

  it("stops waiting when the wait runs out, without any other change", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const at = new Date(Date.now() - 119_000).toISOString();
      server.use(http.get(base, () => json(page([msg("m1", 1, "user", "Question", { createdAt: at })]))));
      await show();
      expect(await screen.findByText("Waiting for the answer…")).toBeInTheDocument();
      await act(async () => { await vi.advanceTimersByTimeAsync(3000); });
      await waitFor(() => expect(screen.queryByText("Waiting for the answer…")).toBeNull());
    } finally {
      vi.useRealTimers();
    }
  });
});
