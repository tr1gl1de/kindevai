// KIN-528: a refused merge says its cause in one sentence with the matching next step, on the task page and in the
// task chat of a phone, EN and RU; GitHub's own text stays folded.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { BlockerList, MergeCause, PullRequest, TaskChat as Chat, TaskDetail } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { TaskChat } from "../taskChat/TaskChat";
import { mergeRefusalOf, mergeRefusalWords, MERGE_CAUSES } from "./mergeRefusal";

const said = "the pull request cannot be merged: unknown: <img src=x onerror=alert(1)>";
const pr = (over: Partial<PullRequest> = {}): PullRequest => ({
  repository: "acme/app", branch: "feature/t1", headSha: "c".repeat(40), state: "open", number: 7, current: true,
  url: "https://github.com/acme/app/pull/7", base: "dev", ci: "passed", merge: "failed", mergeError: said,
  mergeCause: "review_required", updatedAt: "2026-11-25T11:00:00Z", ...over,
});
const detail = (pulls: PullRequest[], over: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", youtrackIssue: "", state: "BLOCKED", blockReason: "ci", planRevision: 1,
    reason: `the merge of acme/app (feature/t1) failed: ${said}`, createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: pulls,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false }, ...over,
});
const blockers: BlockerList = { generatedAt: "2026-11-25T11:00:00Z", summary: { total: 1, mine: 1, byKind: {}, byWho: {} }, truncated: false,
  blockers: [{ id: "b1", kind: "merge_failed", projectId: "p1", projectName: "Alpha", title: "Add login", taskId: "t1",
    taskState: "BLOCKED", since: "2026-11-25T10:00:00Z", who: { kind: "role", id: "project_admin" }, action: "retry_merge",
    where: { href: "/tasks/t1#ci" }, detail: said, impact: 1, actionable: true, mine: true }] };

function serve(d: TaskDetail) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" }])),
    http.get("/api/tasks/t1", () => json(d)),
    http.get("/api/blockers", () => json(blockers)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/discussion", () => json({ messages: [], canWrite: true, inFlight: false, used: 0, hasSession: false,
      limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 } })),
    http.get("/api/tasks/t1/artifacts", () => json({ groups: [], canDelete: false })),
  );
}

describe("why a merge was refused (KIN-528)", () => {
  it("has a sentence and a next step for every cause, in both languages", async () => {
    for (const lng of ["en", "ru"] as const) {
      const i18n = await createI18n({ lng });
      await loadFullCatalogue(i18n);
      const seen = new Set<string>();
      for (const cause of MERGE_CAUSES) {
        const w = mergeRefusalWords(i18n.t, mergeRefusalOf(detail([pr({ mergeCause: cause })]))!);
        expect(`${cause} ${w.happened} ${w.todo}`).not.toContain("mergeRefusal.");
        seen.add(w.happened);
      }
      expect(seen.size).toBe(MERGE_CAUSES.length);
    }
  });

  it("says a cause of a newer server is not known", async () => {
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    const w = mergeRefusalWords(i18n.t, mergeRefusalOf(detail([pr({ mergeCause: "solar_flare" as MergeCause })]))!);
    expect(w.happened).toBe("The merge was refused, and the reason was not recognised.");
  });

  it("is absent without a typed cause or for a pull request of an earlier run", () => {
    expect(mergeRefusalOf(detail([pr({ mergeCause: undefined })]))).toBeUndefined();
    expect(mergeRefusalOf(detail([pr({ current: false })]))).toBeUndefined();
    expect(mergeRefusalOf(detail([pr()], { task: { ...detail([]).task, state: "COMPLETED" } }))).toBeUndefined();
  });

  it("names the repository when the task has several pull requests, and the conflicting files", async () => {
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    const w = mergeRefusalWords(i18n.t, mergeRefusalOf(detail([
      pr({ mergeCause: "conflict", mergeConflicts: ["src/a.go", "src/b.go"], mergeConflictsTotal: 5 }),
      pr({ repository: "acme/web", number: 8, merge: "merged", mergeCause: undefined }),
    ]))!);
    expect(w.happened).toBe("acme/app: The branch conflicts with dev.");
    expect(w.files).toEqual(["src/a.go", "src/b.go"]);
    expect(w.moreText).toBe("and 3 more");
    const capped = mergeRefusalWords(i18n.t, mergeRefusalOf(detail([
      pr({ mergeCause: "conflict", mergeConflicts: ["src/a.go"], mergeConflictsTotal: 200, mergeConflictsAtLeast: true }),
    ]))!);
    expect(capped.moreText).toBe("and at least 199 more");
  });

  it.each([
    ["en", "An approving review is missing.", /Approve the pull request on GitHub/, "Open the pull request on GitHub", "Retry merge"],
    ["ru", "Не хватает одобряющего ревью.", /Одобрите PR на GitHub/, "Открыть PR на GitHub", "Повторить слияние"],
  ] as const)("says it on the task page with the retry (%s)", async (lng, happened, todo, open, retry) => {
    serve(detail([pr()]));
    const { container } = await renderApp("/tasks/t1", lng);
    const header = (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header")!;
    const status = within(header).getByRole("status");
    expect(await within(status).findByText(happened)).toBeInTheDocument();
    expect(status).toHaveTextContent(todo);
    expect(within(status).getByRole("link", { name: open })).toHaveAttribute("href", "https://github.com/acme/app/pull/7");
    expect(within(header).getByRole("button", { name: retry })).toBeInTheDocument();
    // One way to the pull request, not two.
    expect(within(header).queryByRole("link", { name: /task's pull request|пул-реквест задачи/ })).not.toBeInTheDocument();
    // GitHub's text: plain and folded, never markup.
    expect(status).not.toHaveTextContent("onerror");
    expect(container.querySelector("img[src=x]")).toBeNull();
    await expectAccessible(container);
  });

  async function chatScreen(d: TaskDetail) {
    serve(d);
    const chat: Chat = { review: null, messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 };
    server.use(http.get("/api/tasks/t1/chat", () => json(chat)));
    const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    render(
      <QueryClientProvider client={client}>
        <I18nextProvider i18n={i18n}>
          <MemoryRouter>
            <TaskChat taskId="t1" canManage={d.canManage} screen />
          </MemoryRouter>
        </I18nextProvider>
      </QueryClientProvider>,
    );
  }

  it("says it in the chat screen, where the review card stood, and retries after a confirmation", async () => {
    let retried = 0;
    await chatScreen(detail([pr({ mergeCause: "merge_commits_disabled" })]));
    server.use(http.post("/api/tasks/t1/retry-merge", () => {
      retried++;
      return json(detail([]));
    }));
    expect(await screen.findByText("The repository does not allow merge commits.")).toBeInTheDocument();
    // GitHub's own text: the same folded details as on the task page.
    expect(screen.getByText(/onerror/).closest("details")).not.toHaveAttribute("open");
    await userEvent.click(screen.getByRole("button", { name: "Retry merge" }));
    expect(retried).toBe(0);
    await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Retry merge" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(retried).toBe(1);
  });

  // With a conflict the button lets the agent resolve it, and is named so.
  it.each([
    ["en", "Let the agent resolve the conflict"],
    ["ru", "Поручить агенту разрешить конфликт"],
  ] as const)("names the retry of a conflict after what it does (%s)", async (lng, name) => {
    serve(detail([pr({ mergeCause: "conflict", agentOnRetry: true })]));
    await renderApp("/tasks/t1", lng);
    const header = (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header")!;
    await userEvent.click(await within(header).findByRole("button", { name }));
    expect(within(await screen.findByRole("alertdialog")).getByRole("button", { name })).toBeInTheDocument();
  });

  it("does the same in the chat screen", async () => {
    await chatScreen(detail([pr({ mergeCause: "conflict", agentOnRetry: true })]));
    await userEvent.click(await screen.findByRole("button", { name: "Let the agent resolve the conflict" }));
    expect(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Let the agent resolve the conflict" })).toBeInTheDocument();
  });

  // Where no agent would start (the server says so), the button is the plain retry and the conflict stays.
  it.each([
    ["en", "Retry merge", "Let the agent resolve the conflict", /agent cannot start on it now/],
    ["ru", "Повторить слияние", "Поручить агенту разрешить конфликт", /агент не может за него взяться/],
  ] as const)("does not promise the agent where none would start (%s)", async (lng, retry, resolve, todo) => {
    serve(detail([pr({ mergeCause: "conflict" })]));
    await renderApp("/tasks/t1", lng);
    const header = (await screen.findByRole("heading", { level: 1, name: "Add login" })).closest("header")!;
    expect(await within(header).findByRole("button", { name: retry })).toBeInTheDocument();
    expect(within(header).queryByRole("button", { name: resolve })).not.toBeInTheDocument();
    expect(within(header).getByRole("status")).toHaveTextContent(todo);
  });

  it("offers no retry in the chat to who may not work on the task", async () => {
    await chatScreen(detail([pr()], { canManage: false }));
    expect(await screen.findByText("An approving review is missing.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry merge" })).not.toBeInTheDocument();
  });
});
