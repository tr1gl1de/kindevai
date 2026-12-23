// KIN-543: action cards under the chat lines and the live steps with the finish summary; EN and RU, axe, phone width.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import type { OrchestratorAction, ToolCalls } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { heldAnswer, json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { ProjectChat } from "./ProjectChat";
import { ProjectStream, safeHttps } from "./ProjectStream";

const old = "2026-12-16T10:00:00Z";
const act = (id: string, cursor: number, over: Partial<OrchestratorAction>): OrchestratorAction =>
  ({ id, cursor, type: "cancel_task", status: "applied", payloadHash: "h", payload: "{}", tasks: [], messageId: "m2", createdAt: old, ...over });

async function show(actions: OrchestratorAction[], locale: Locale = "en", ready?: () => Promise<void>) {
  server.use(
    http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [
      { id: "m2", cursor: 2, role: "assistant", text: "I did it.", createdAt: old },
      { id: "m1", cursor: 1, role: "user", authorId: "u1", text: "Please", createdAt: old },
    ] })),
    http.get("/api/projects/p1/orchestrator/actions", async () => {
      await ready?.();
      return json({ actions, nextBefore: 0 });
    }),
  );
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}><I18nextProvider i18n={i18n}><MemoryRouter><ProjectChat projectId="p1" userId="u1" /></MemoryRouter></I18nextProvider></QueryClientProvider>,
  );
}

// KIN-631: cards that come after their lines push the history out of place while it is being read.
it("shows the history together with its cards, not before them", async () => {
  const late = heldAnswer();
  server.use(http.get("/api/projects/p1/orchestrator/live", () => json({ running: false, toolsNext: 0 })));
  await show([act("a1", 1, { type: "cancel_task", status: "rejected", reason: "forbidden" })], "en", late.opened);
  await waitFor(() => expect(late.asked()).toBe(true));
  expect(screen.queryByText("I did it.")).toBeNull();
  late.open();
  await screen.findByText("I did it.");
  expect(screen.getByRole("list", { name: "Actions of the orchestrator" })).toBeInTheDocument();
});

it("shows the history without its cards when they are slow", async () => {
  const late = heldAnswer();
  await show([], "en", late.opened);
  expect(await screen.findByText("I did it.")).toBeInTheDocument();
  expect(late.asked()).toBe(true);
  late.open();
});

describe("held actions (KIN-539)", () => {
  it("shows Confirm and Dismiss for a held action and sends the tap", async () => {
    const taps: string[] = [];
    server.use(
      http.post("/api/projects/p1/orchestrator/actions/a1/confirm", () => { taps.push("confirm"); return json(act("a1", 1, { status: "pending_confirmation", tasks: [{ id: "t7", title: "Old export", state: "RUNNING" }] })); }),
      http.post("/api/projects/p1/orchestrator/actions/a1/dismiss", () => { taps.push("dismiss"); return json(act("a1", 1, { status: "dismissed" })); }),
    );
    const { container } = await show([act("a1", 1, { status: "pending_confirmation", reason: "needs_confirmation", proposal: {}, tasks: [{ id: "t7", title: "Old export", state: "RUNNING" }], payload: JSON.stringify({ taskId: "t7" }) })]);
    expect(await screen.findByText("Waiting for you")).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.click(screen.getByRole("button", { name: "Yes, cancel the task" }));
    await waitFor(() => expect(taps).toEqual(["confirm"]));
    await userEvent.click(screen.getByRole("button", { name: "Leave it as it is" }));
    await waitFor(() => expect(taps).toEqual(["confirm", "dismiss"]));
  });

  it("shows the result of an action and no buttons once it is decided; Russian too", async () => {
    await show([act("a2", 1, { type: "reorder", result: "skipped (not queued): KIN-3", payload: JSON.stringify({ taskIds: ["KIN-3"] }) })], "ru");
    expect(await screen.findByText(/Итог: skipped \(not queued\): KIN-3/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Подтвердить" })).toBeNull();
  });
});

describe("action cards (KIN-543)", () => {
  let restore = () => {};
  afterEach(() => restore());

  it("shows type, target task and status; a refusal says why; accessible on a phone", async () => {
    restore = stubViewport(375);
    const tasks = (id: string, title: string) => [{ id, title, state: "RUNNING" as const }];
    const { container } = await show([
      act("a1", 1, { type: "create_task", status: "pending_confirmation", proposal: { title: "Fix login", text: "<b>bold</b> body" } }),
      act("a2", 2, { type: "cancel_task", status: "rejected", reason: "forbidden", tasks: tasks("t7", "Old export") }),
      act("a3", 3, { type: "pause_task", status: "failed", reason: "execute_failed", tasks: tasks("t8", "Sync") }),
    ]);
    const list = await screen.findByRole("list", { name: "Actions of the orchestrator" });
    const cards = list.querySelectorAll<HTMLElement>(":scope > li");
    expect(cards).toHaveLength(3);
    expect(within(cards[0]!).getByText("The orchestrator proposes: create a task")).toBeInTheDocument();
    expect(within(cards[0]!).getByText("Fix login")).toBeInTheDocument();
    expect(within(cards[0]!).getByText("<b>bold</b> body")).toBeInTheDocument(); // text, never markup
    expect(within(cards[1]!).getByText("Refused")).toBeInTheDocument();
    expect(within(cards[1]!).getByText(/your role does not allow this/)).toBeInTheDocument();
    expect(within(cards[1]!).getByRole("link", { name: "Old export" })).toHaveAttribute("href", "/tasks/t7");
    expect(within(cards[2]!).getByText("Failed")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says that an interrupted action may have taken effect (KIN-592)", async () => {
    await show([act("a1", 1, { type: "cancel_task", status: "failed", reason: "interrupted", payload: '{"taskId":"KIN-7"}' })]);
    expect(await screen.findByText(/may or may not have taken effect/)).toBeInTheDocument();
  });

  it("puts no card under a line without actions", async () => {
    await show([act("a1", 1, { messageId: "other", payload: "not json" })]);
    await screen.findByText("I did it.");
    expect(screen.queryByRole("list", { name: "Actions of the orchestrator" })).toBeNull();
  });

  it("reads older actions while the oldest card is newer than the oldest line", async () => {
    const asked: (string | null)[] = [];
    server.use(
      http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [{ id: "m2", cursor: 2, role: "assistant", text: "I did it.", createdAt: "2026-12-10T10:00:00Z" }] })),
      http.get("/api/projects/p1/orchestrator/actions", ({ request }) => {
        const before = new URL(request.url).searchParams.get("before");
        asked.push(before);
        return json(before ? { actions: [act("a0", 1, { messageId: "m2", tasks: [{ id: "t1", title: "Older one", state: "COMPLETED" }] })], nextBefore: 0 } : { actions: [act("a1", 5, { messageId: "zz" })], nextBefore: 5 });
      }),
    );
    const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    render(<QueryClientProvider client={client}><I18nextProvider i18n={i18n}><MemoryRouter><ProjectChat projectId="p1" userId="u1" /></MemoryRouter></I18nextProvider></QueryClientProvider>);
    await screen.findByRole("link", { name: "Older one" });
    expect(asked).toContain("5");
  });

  it("speaks Russian", async () => {
    await show([act("a1", 1, { status: "rejected", reason: "task_not_in_project", payload: '{"taskId":"KIN-1"}' })], "ru");
    expect(await screen.findByText("Отклонено")).toBeInTheDocument();
    expect(screen.getByText(/задачи нет в этом проекте/)).toBeInTheDocument();
  });
});

describe("project stream (KIN-543)", () => {
  const tools: ToolCalls = { calls: [
    { id: "t1", tool: "Bash", summary: "go test ./...", status: "done", at: old, durationMs: 1200 },
    { id: "t2", tool: "Edit", summary: "main.go", status: "running", at: old },
  ] };
  const wrap = async (ui: React.ReactElement, locale: Locale = "en") => {
    const i18n = await createI18n({ lng: locale });
    await loadFullCatalogue(i18n);
    return render(<I18nextProvider i18n={i18n}><MemoryRouter>{ui}</MemoryRouter></I18nextProvider>);
  };

  it("folds the steps, names how many, notes a capped stream and shows the summary with the PR link", async () => {
    const { container } = await wrap(<ProjectStream tools={tools} capped running={false} summary={{ text: "Merged two tasks.", prUrl: "https://github.com/o/r/pull/9" }} />);
    expect(screen.getByRole("button", { name: /2 steps/ })).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText("The newest steps are shown; older ones were left out.")).toBeInTheDocument();
    expect(screen.getByText("Merged two tasks.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Open the pull request/ })).toHaveAttribute("href", "https://github.com/o/r/pull/9");
    await expectAccessible(container);
  });

  it("opens while running and links only https addresses", async () => {
    await wrap(<ProjectStream tools={tools} running summary={{ text: "x", prUrl: "javascript:alert(1)" }} />);
    expect(screen.getByRole("button", { name: /2 steps/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.queryByRole("link", { name: /pull request/ })).toBeNull();
    expect(screen.getByText("javascript:alert(1)")).toBeInTheDocument(); // shown as text, not linked
    for (const bad of ["javascript:alert(1)", "data:text/html,<b>x</b>", "http://github.com/o/r/pull/1", "https://evil.example/o/r/pull/1", "https://u:p@github.com/x"]) expect(safeHttps(bad)).toBeUndefined();
    expect(safeHttps("https://github.com/o/r/pull/1")).toBe("https://github.com/o/r/pull/1");
    expect(safeHttps("http://x.y")).toBeUndefined();
    expect(safeHttps(undefined)).toBeUndefined();
  });

  it("speaks Russian", async () => {
    await wrap(<ProjectStream tools={tools} running={false} summary={{ text: "Готово.", prUrl: "https://github.com/o/r/pull/2" }} />, "ru");
    expect(screen.getByRole("button", { name: /2 шага/ })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Открыть пул-реквест/ })).toBeInTheDocument();
  });
});
