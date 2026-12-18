// KIN-543: action cards under the chat lines and the live steps with the finish summary; EN and RU, axe, phone width.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import type { OrchestratorAction, ToolCalls } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { actionFields } from "./ActionCards";
import { ProjectChat } from "./ProjectChat";
import { ProjectStream, safeHttps } from "./ProjectStream";

const old = "2026-12-16T10:00:00Z";
const act = (id: string, cursor: number, over: Partial<OrchestratorAction>): OrchestratorAction =>
  ({ id, cursor, type: "cancel_task", status: "applied", payloadHash: "h", payload: "{}", messageId: "m2", createdAt: old, ...over });

async function show(actions: OrchestratorAction[], locale: Locale = "en") {
  server.use(
    http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [
      { id: "m2", cursor: 2, role: "assistant", text: "I did it.", createdAt: old },
      { id: "m1", cursor: 1, role: "user", authorId: "u1", text: "Please", createdAt: old },
    ] })),
    http.get("/api/projects/p1/orchestrator/actions", () => json({ actions, nextBefore: 0 })),
  );
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}><I18nextProvider i18n={i18n}><MemoryRouter><ProjectChat projectId="p1" userId="u1" /></MemoryRouter></I18nextProvider></QueryClientProvider>,
  );
}

describe("action cards (KIN-543)", () => {
  let restore = () => {};
  afterEach(() => restore());

  it("shows type, target task and status; a refusal says why; accessible on a phone", async () => {
    restore = stubViewport(375);
    const { container } = await show([
      act("a1", 1, { type: "create_task", payload: JSON.stringify({ type: "create_task", title: "Fix login", text: "<b>bold</b> body" }) }),
      act("a2", 2, { type: "cancel_task", status: "rejected", reason: "forbidden", payload: JSON.stringify({ taskId: "KIN-7" }) }),
      act("a3", 3, { type: "pause_task", status: "failed", reason: "execute_failed", payload: JSON.stringify({ taskId: "KIN-8" }) }),
    ]);
    const list = await screen.findByRole("list", { name: "Actions of the orchestrator" });
    const cards = within(list).getAllByRole("listitem");
    expect(cards).toHaveLength(3);
    expect(within(cards[0]!).getByText("Create a task")).toBeInTheDocument();
    expect(within(cards[0]!).getByText("Fix login")).toBeInTheDocument();
    expect(within(cards[0]!).getByText("<b>bold</b> body")).toBeInTheDocument(); // text, never markup
    expect(within(cards[0]!).getByText("Done")).toBeInTheDocument();
    expect(within(cards[1]!).getByText("Refused")).toBeInTheDocument();
    expect(within(cards[1]!).getByText(/your role does not allow this/)).toBeInTheDocument();
    expect(within(cards[1]!).getByRole("link", { name: "Open task KIN-7" })).toHaveAttribute("href", "/tasks/KIN-7");
    expect(within(cards[2]!).getByText("Failed")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("puts no card under a line without actions and ignores a payload that is not an object", async () => {
    await show([act("a1", 1, { messageId: "other", payload: "not json" })]);
    await screen.findByText("I did it.");
    expect(screen.queryByRole("list", { name: "Actions of the orchestrator" })).toBeNull();
    expect(actionFields("[1]")).toEqual({});
    expect(actionFields('{"taskId": 5}').taskId).toBeUndefined();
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
    expect(safeHttps("http://x.y")).toBeUndefined();
    expect(safeHttps(undefined)).toBeUndefined();
  });

  it("speaks Russian", async () => {
    await wrap(<ProjectStream tools={tools} running={false} summary={{ text: "Готово.", prUrl: "https://e.com/p" }} />, "ru");
    expect(screen.getByRole("button", { name: /2 шага/ })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Открыть запрос на слияние/ })).toBeInTheDocument();
  });
});
