// KIN-705: a report's progress and its files stand in the chat's messages, with preview and download (contract of KIN-704).
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Artifact, OrchestratorAction, OrchestratorReport, ProjectChatMessage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { REPORT_POLL_MS } from "./api";
import { OrchestratorChat } from "./OrchestratorChat";

const at = "2026-12-28T10:00:00Z";
const report = (state: OrchestratorReport["state"], over: Partial<OrchestratorReport> = {}): OrchestratorReport => ({ id: "rep1", state, ...over });
const file = { id: "f1", name: "business-logic.md", size: 2048, kind: "markdown" as const, contentType: "text/markdown" };
const stored: Artifact = { ...file, sha256: "ab", stepId: "report_rep1", fence: 1, inline: true, createdAt: at };
const line = (id: string, cursor: number, over: Partial<ProjectChatMessage>): ProjectChatMessage =>
  ({ id, cursor, role: "system", code: "report_done", text: "Report ready.", createdAt: at, params: { untrusted: { title: "Business logic" } }, ...over });

interface Setup {
  projectId?: string | null;
  files?: Artifact[];
  actions?: OrchestratorAction[];
  lng?: Locale;
}

async function show(messages: ProjectChatMessage[], { projectId = "p1", files = [stored], actions = [], lng = "en" }: Setup = {}) {
  const base = projectId === null ? "/api/orchestrator" : `/api/projects/${projectId}/orchestrator`;
  server.use(
    http.get(`${base}/messages`, () => json({ nextBefore: 0, messages: [...messages].reverse() })),
    http.get(`${base}/actions`, () => json({ nextBefore: 0, actions })),
    http.get(`${base}/live`, () => json({ running: false, toolsNext: 0 })),
    http.get("/api/projects/p1/files", () => json({ files })),
    http.get("/api/blockers", () => json({ generatedAt: at, blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
    http.get("/api/projects", () => json([{ id: "p1", name: "Shop", myRole: "owner" }])),
  );
  const i18n = await createI18n({ lng });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={createQueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter><OrchestratorChat projectId={projectId} userId="u1" /></MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

const log = () => screen.findByRole("log");

describe("a report's file in its message", () => {
  it("downloads by a button and previews as Markdown", async () => {
    server.use(http.get("/api/projects/p1/files/f1", () => new HttpResponse("# Rules of the shop", { headers: { "Content-Type": "text/plain" } })));
    const view = await show([line("m1", 1, { report: report("done"), files: [file] })]);
    const chat = await log();
    const download = await within(chat).findByRole("link", { name: "Download business-logic.md" });
    expect(download).toHaveAttribute("href", "/api/projects/p1/files/f1");
    expect(download).toHaveAttribute("download", "business-logic.md");
    expect(within(chat).getByText("Report ready")).toBeInTheDocument();
    expect(within(chat).getByText("Business logic")).toBeInTheDocument();
    await expectAccessible(view.container);
    await userEvent.click(within(chat).getByRole("button", { name: "business-logic.md" }));
    const dialog = await screen.findByRole("dialog", { name: "business-logic.md" });
    expect(await within(dialog).findByRole("heading", { name: "Rules of the shop" })).toBeInTheDocument();
    // A project's file has no external links and is not deleted by hand (KIN-699).
    expect(within(dialog).queryByRole("button", { name: /share link|delete/i })).not.toBeInTheDocument();
  });

  it("says that a removed file is gone and keeps the feed", async () => {
    await show([line("m1", 1, { report: report("done"), files: [file] }), line("m2", 2, { role: "user", code: undefined, text: "thanks", params: undefined })], { files: [] });
    const chat = await log();
    expect(await within(chat).findByText("business-logic.md is no longer available.")).toBeInTheDocument();
    expect(within(chat).queryByRole("link", { name: /Download/ })).not.toBeInTheDocument();
    expect(within(chat).getByText("thanks")).toBeInTheDocument();
  });

  it("offers to read the list again when it could not be read", async () => {
    await show([line("m1", 1, { report: report("done"), files: [file] })]);
    server.use(http.get("/api/projects/p1/files", () => json({ error: "internal", message: "x" }, 500)));
    const chat = await log();
    expect(await within(chat).findByRole("button", { name: /retry|try again/i })).toBeInTheDocument();
  });
});

describe("the state of a report", () => {
  it.each([
    ["queued", "Report in the queue"],
    ["running", "Writing the report"],
    ["done", "Report ready"],
    ["failed", "Report failed"],
    ["stopped", "Report stopped"],
  ] as const)("%s is said in words", async (state, words) => {
    await show([line("m1", 1, { report: report(state) })]);
    expect(await within(await log()).findByText(words)).toBeInTheDocument();
  });

  it.each([
    ["timeout", /ran out of time/],
    ["budget", /token limit/],
    ["changed_files", /changed files/],
    ["checkout_failed", /could not get the code/],
    ["something_new", /went wrong/],
  ])("a failure says why: %s", async (error, why) => {
    await show([line("m1", 1, { report: report("failed", { error }) })]);
    expect(await within(await log()).findByText(why)).toBeInTheDocument();
  });

  it("says in Russian why it waits", async () => {
    await show([line("m1", 1, { report: report("queued", { error: "no_reading_agent" }) })], { lng: "ru" });
    const chat = await log();
    expect(await within(chat).findByText("Отчёт в очереди")).toBeInTheDocument();
    expect(within(chat).getByText(/Claude/)).toBeInTheDocument();
  });

  it("stops a running report", async () => {
    const stopped: string[] = [];
    server.use(http.post("/api/projects/p1/orchestrator/reports/:id/stop", ({ params }) => {
      stopped.push(String(params.id));
      return new HttpResponse(null, { status: 204 });
    }));
    await show([line("m1", 1, { report: report("running") })]);
    const chat = await log();
    await userEvent.click(await within(chat).findByRole("button", { name: "Stop the report “Business logic”" }));
    await waitFor(() => expect(stopped).toEqual(["rep1"]));
    // The button is disabled while it works and goes with the report: the focus stays on what it was about.
    expect(within(chat).getByRole("group", { name: "Writing the report" })).toHaveFocus();
  });

  describe("as it moves on", () => {
    afterEach(() => vi.useRealTimers());

    /** The chat answers `running` until `end()`, then `done`: what the next read brings. */
    async function moving() {
      let state: OrchestratorReport["state"] = "running";
      const view = await show([line("m1", 1, { report: report("running") })]);
      server.use(http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [line("m1", 1, { report: report(state) })] })));
      const chat = await log();
      await within(chat).findByText("Writing the report");
      return { view, chat, end: () => { state = "done"; } };
    }
    const said = (container: HTMLElement) => [...container.querySelectorAll("output.visually-hidden")].map((o) => o.textContent);
    const stopButton = (chat: HTMLElement) => within(chat).getByRole("button", { name: "Stop the report “Business logic”" });

    it("is read again soon, shown and announced, and the focus on Stop stays on the card", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      const { view, chat, end } = await moving();
      stopButton(chat).focus();
      end();
      await vi.advanceTimersByTimeAsync(REPORT_POLL_MS + 100);
      expect(await within(chat).findByText("Report ready")).toBeInTheDocument();
      expect(within(chat).queryByRole("button", { name: /Stop the report/ })).not.toBeInTheDocument();
      expect(said(view.container)).toContain("Report ready");
      expect(within(chat).getByRole("group", { name: "Report ready" })).toHaveFocus();
    });

    it("takes a stop that came too late for no error", async () => {
      const { chat, end } = await moving();
      server.use(http.post("/api/projects/p1/orchestrator/reports/rep1/stop", () => {
        end();
        return json({ error: "not_running", message: "over" }, 409);
      }));
      await userEvent.click(stopButton(chat));
      expect(await within(chat).findByText("Report ready")).toBeInTheDocument();
      expect(within(chat).queryByRole("alert")).not.toBeInTheDocument();
    });

    it("drops the error of a failed stop once the report is over", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      const { chat, end } = await moving();
      server.use(http.post("/api/projects/p1/orchestrator/reports/rep1/stop", () => json({ error: "internal", message: "x" }, 500)));
      await userEvent.click(stopButton(chat));
      expect(await within(chat).findByRole("alert")).toBeInTheDocument();
      end();
      await vi.advanceTimersByTimeAsync(REPORT_POLL_MS + 100);
      expect(await within(chat).findByText("Report ready")).toBeInTheDocument();
      expect(within(chat).queryByRole("alert")).not.toBeInTheDocument();
    });
  });

  it("is shown once, on the newest message about the report", async () => {
    await show([line("m1", 1, { code: "report_started", report: report("done") }), line("m2", 2, { report: report("done"), files: [file] })]);
    const chat = await log();
    expect(await within(chat).findByRole("link", { name: "Download business-logic.md" })).toBeInTheDocument();
    expect(within(chat).getAllByText("Report ready")).toHaveLength(1);
    expect(within(chat).getByText("Report asked for: Business logic")).toBeInTheDocument();
  });

  it("shows nothing of a withheld message", async () => {
    await show([line("m1", 1, { code: "withheld", params: undefined, report: report("done"), files: [file] })]);
    const chat = await log();
    expect(within(chat).queryByText("Report ready")).not.toBeInTheDocument();
    expect(within(chat).queryByText("business-logic.md")).not.toBeInTheDocument();
  });
});

describe("a platform notice with files", () => {
  it("keeps its words and has the files under them", async () => {
    await show([line("m1", 1, { code: "task_failed", params: { untrusted: { title: "Python upgrade", summary: "Two tests fail." } }, files: [file] })]);
    const chat = await log();
    expect(await within(chat).findByRole("link", { name: "Download business-logic.md" })).toBeInTheDocument();
    expect(within(chat).getByText("Python upgrade")).toBeInTheDocument();
    expect(within(chat).getByText("Two tests fail.")).toBeInTheDocument();
  });
});

describe("the main chat", () => {
  it("downloads from the project the report names", async () => {
    await show([line("m1", 1, { report: report("done", { projectId: "p1" }), files: [file] })], { projectId: null });
    expect(await within(await log()).findByRole("link", { name: "Download business-logic.md" })).toHaveAttribute("href", "/api/projects/p1/files/f1");
  });

  it("names the files without a way to them when no project is named", async () => {
    await show([line("m1", 1, { report: report("done"), files: [file] })], { projectId: null });
    const chat = await log();
    expect(await within(chat).findByText(/business-logic\.md/)).toBeInTheDocument();
    expect(within(chat).getByText("Open the project’s chat to download it.")).toBeInTheDocument();
  });
});

describe("the create_report action card", () => {
  const action = (status: OrchestratorAction["status"]): OrchestratorAction => ({
    id: "a1", cursor: 1, type: "create_report", status, payloadHash: "h", payload: "{}", createdAt: at, messageId: "m1", tasks: [],
    proposal: { title: "Business logic", text: "Describe all of it." },
  });

  it("waits for a tap with what will be written", async () => {
    await show([line("m1", 1, { role: "assistant", code: undefined, text: "I suggest a report.", params: undefined })], { actions: [action("pending_confirmation")] });
    const chat = await log();
    expect(await within(chat).findByRole("button", { name: "Start the report" })).toBeInTheDocument();
    expect(within(chat).getByText("Business logic")).toBeInTheDocument();
    expect(within(chat).getByText("Describe all of it.")).toBeInTheDocument();
  });

  it("says that the report was started", async () => {
    await show([line("m1", 1, { role: "assistant", code: undefined, text: "On it.", params: undefined })], { actions: [action("applied")] });
    const chat = await log();
    expect(await within(chat).findByText("Report started")).toBeInTheDocument();
    expect(within(chat).getByText("Business logic")).toBeInTheDocument();
  });
});
