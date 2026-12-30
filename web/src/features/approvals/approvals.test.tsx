import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { Approval, ApprovalDetail, DiscussionThread, Me, PlanRevision, Project, PullRequest, RiskPolicy, TaskState } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { lookAtThePage } from "../../test/time";
import { nextRisk } from "./risk";

const H1 = "1".repeat(64);
const H2 = "2".repeat(64);
const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };

const exec: Approval = {
  id: "a2",
  projectId: "p1",
  projectName: "Alpha",
  taskId: "t1",
  taskTitle: "Add billing tables",
  planRevision: 2,
  planHash: H2,
  scope: "execute",
  reason: "plan",
  paths: [],
  risk: "L2",
  proposedRisk: "L1",
  findings: [{ category: "migrations", risk: "L2", pattern: "**/migrations/**", repository: "acme/api", path: "db/migrations" }],
  state: "pending",
  requestedAt: "2026-11-24T10:00:00Z",
  decidedAt: null,
};
const integ: Approval = { ...exec, id: "a3", scope: "integrate_dev", findings: [] };
const old: Approval = { ...exec, id: "a1", planRevision: 1, planHash: H1, state: "superseded", decidedAt: "2026-11-24T10:00:00Z" };

const rev = (n: number, hash: string, summary: string, scope: string[]): PlanRevision => ({
  number: n,
  hash,
  risk: "L2",
  createdBy: n === 1 ? "planner" : "chat",
  createdAt: "2026-11-24T10:00:00Z",
  plan: {
    summary,
    risk: "L1",
    maxParallel: 1,
    steps: [{ key: "backend", title: "Billing API", repository: "acme/api", scope, dependsOn: [], capabilities: ["go"] }],
    tests: [],
    contracts: [],
    migrations: [],
    docs: [],
  },
});

const detail = (a: Approval, canDecide: boolean, taskState: TaskState = "AWAITING_APPROVAL"): ApprovalDetail => ({
  approval: a,
  task: { id: "t1", title: a.taskTitle, state: taskState, planRevision: 2 },
  revision: rev(2, H2, "Billing tables and API", ["db/migrations", "internal/billing"]),
  previous: rev(1, H1, "Billing tables", ["db/migrations"]),
  changes: [
    { kind: "modified", field: "summary", before: "Billing tables", after: "Billing tables and API", added: [], removed: [] },
    { kind: "modified", stepKey: "backend", field: "scope", before: "db/migrations", after: "db/migrations, internal/billing",
      added: ["internal/billing"], removed: [] },
  ],
  related: [old, a.id === exec.id ? exec : a, integ],
  canDecide,
});

describe("approval center (owner)", () => {
  // KIN-620: a changed file that reads like another one is no policy glob: the dialog says so in words.
  it("words the rule of a file with hidden characters", async () => {
    const d = detail({ ...exec, risk: "L3", findings: [{ category: "security", risk: "L3", pattern: "hidden_characters", repository: "acme/api", path: '"au\\u200dth/a.go"' }] }, true);
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(d)));
    await renderApp("/approvals/a2");
    await userEvent.click(await screen.findByText("State, times, hash and rules"));
    expect(await screen.findByText(/hidden characters in the path/)).toBeInTheDocument();
    expect(screen.queryByText("hidden_characters")).not.toBeInTheDocument();
  });

  // KIN-686: a sensitive change must not look like a small one where it is approved.
  it.each([["L2", "tone-warning"], ["L3", "tone-danger"]] as const)("marks risk %s by its word, an icon and a tone, on the decision and in the list", async (risk, tone) => {
    const a = { ...exec, risk };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals", () => json([a])),
      http.get("/api/approvals/a2", () => json(detail(a, true))),
    );
    const marked = (el: HTMLElement) => {
      expect(el).toHaveClass("badge", tone);
      expect(el.querySelector("svg")).not.toBeNull();
    };
    const page = await renderApp("/approvals/a2");
    marked(await screen.findByText(risk, { selector: ".badge" }));
    page.unmount();
    await renderApp("/approvals");
    (await screen.findAllByText(risk, { selector: ".badge" })).forEach(marked);
  });

  // KIN-325: above the buttons, because it is part of what is approved.
  it("says which repositories the plan changes and why before the decision", async () => {
    const d = detail(exec, true);
    d.revision.plan.steps.push({ key: "web", title: "Billing page", repository: "acme/web", scope: ["src/billing"], dependsOn: ["backend"], capabilities: [], reads: ["acme/lib"] });
    d.revision.plan.repositories = [{ repository: "acme/api", why: "Stores the invoices" }, { repository: "acme/web", why: "" }];
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(d)));
    await renderApp("/approvals/a2");
    const reasons = (await screen.findByText("Repositories it changes: 2")).nextElementSibling as HTMLElement;
    expect(reasons).toHaveTextContent("acme/apiStores the invoices");
    expect(reasons).toHaveTextContent("acme/webBilling page"); // no reason given: its steps
    expect(screen.getByText(/Reads: acme\/lib/)).toBeInTheDocument(); // KIN-329
    const decide = screen.getByRole("button", { name: "Approve version 2" });
    expect(reasons.compareDocumentPosition(decide) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  // KIN-486: a question, a plan and a merge wear one shell (ui/DecisionCard).
  it.each([["a plan", exec], ["a merge", { ...integ, id: "a2" }]] as const)("shows %s that waits in the decision shell", async (_, a) => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(detail({ ...a, id: "a2" }, true, "VERIFYING"))));
    await renderApp("/approvals/a2");
    await screen.findByRole("button", { name: "Approve version 2" });
    const shell = document.querySelector("section.approval-decision")!;
    expect(shell.querySelector(".decision-card-head h2")).not.toBeNull();
    expect(shell).toHaveClass("decision-card");
    expect(shell).toHaveAttribute("data-state", "open");
    expect(shell.querySelector(".decision-card-stamp")).not.toBeNull();
  });

  it("does not list repositories for a plan in one", async () => {
    const d = detail(exec, true);
    d.revision.plan.repositories = [{ repository: "acme/api" }];
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(d)));
    await renderApp("/approvals/a2");
    expect(await screen.findByRole("button", { name: "Approve version 2" })).toBeInTheDocument();
    expect(screen.queryByText(/Repositories it changes/)).not.toBeInTheDocument();
  });

  it("lists pending requests, shows why the risk was raised and the revision diff, and approves with a comment", async () => {
    let body: unknown;
    let decided = false;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals", ({ request }) => {
        const state = new URL(request.url).searchParams.get("state");
        if (state === "pending") return json(decided ? [integ] : [exec, integ]);
        return json([exec, integ, old]);
      }),
      http.get("/api/approvals/a2", () => json(detail(decided ? { ...exec, state: "approved", approver: "owner", decidedAt: "2026-11-24T11:00:00Z" } : exec, !decided))),
      http.post("/api/approvals/a2/approve", async ({ request }) => {
        body = await request.json();
        decided = true;
        return json({ ...exec, state: "approved", approver: "owner", comment: "migration reviewed" });
      }),
    );
    const { container } = await renderApp("/approvals");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Waiting for you" })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Show what waits" });
    expect(within(nav).getByRole("link", { name: /^Decisions/ })).toHaveAttribute("aria-current", "page"); // the name carries the waiting count
    // KIN-274: the requests of one task are one entry, each with its own decision.
    const entry = await screen.findByRole("article", { name: "Add billing tables" });
    expect(within(entry).getByText("Run the plan")).toBeInTheDocument();
    expect(within(entry).getAllByText("L2")).toHaveLength(2);
    expect(within(entry).getByText("Merge into dev")).toBeInTheDocument();
    expect(within(entry).queryByRole("button")).not.toBeInTheDocument();
    await expectAccessible(container);

    await user.click(within(entry).getByRole("link", { name: "Review and decide (Run the plan: Add billing tables)" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Add billing tables" })).toBeInTheDocument();
    expect(screen.getByText(/raised from L1 to L2/i)).toBeInTheDocument();
    expect(screen.getByText("**/migrations/**")).toBeInTheDocument();
    const diff = screen.getByRole("region", { name: "Changes since version 1" });
    expect(within(diff).getByText("Billing tables and API")).toBeInTheDocument();
    // A list says what came and what went, not the whole of it twice.
    expect(within(diff).getByText("internal/billing").tagName).toBe("INS");
    expect(within(diff).queryByText(/db\/migrations/)).not.toBeInTheDocument();
    const others = screen.getByRole("region", { name: "Other requests for this task" });
    expect(within(others).getByText("Merge into dev, version 2")).toBeInTheDocument();
    await expectAccessible(container);

    lookAtThePage();
    await fill(user, screen.getByLabelText("Comment"), "migration reviewed");
    await user.click(screen.getByRole("button", { name: "Approve version 2" }));
    await expectStatus("Approved.");
    expect(body).toEqual({ planRevision: 2, planHash: H2, comment: "migration reviewed" });
    expect(await screen.findByText(/approved by owner/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve version 2" })).not.toBeInTheDocument();
  });

  // KIN-163: in the Telegram Mini App approving is also Telegram's Main button.
  it("approves from Telegram's Main button in the Mini App", async () => {
    const host = window as unknown as {
      Telegram?: { WebView?: { receiveEvent?(type: string, data: unknown): void } };
      TelegramGameProxy?: unknown;
      TelegramWebviewProxy?: { postEvent(type: string, data: string): void };
    };
    const postEvent = vi.fn<(type: string, data: string) => void>();
    host.TelegramWebviewProxy = { postEvent };
    let approved = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals", () => json([exec, integ])),
      http.get("/api/approvals/a2", () => json(detail(exec, true))),
      http.post("/api/approvals/a2/approve", () => {
        approved += 1;
        return json({ approval: { ...exec, state: "approved" } });
      }),
    );
    try {
      await renderApp("/approvals/a2", "en", { initData: "query_id=AAQ&hash=abc", startParam: "", languageCode: "en" });
      await screen.findByRole("heading", { level: 3, name: "Your decision" });
      const main = () =>
        postEvent.mock.calls.filter(([t]) => t === "web_app_setup_main_button").map(([, d]) => JSON.parse(d) as unknown);
      await waitFor(() => expect(main().at(-1)).toMatchObject({ is_visible: true, text: "Approve version 2" }));
      expect(postEvent.mock.calls.filter(([t]) => t === "web_app_setup_back_button").at(-1)?.[1]).toBe('{"is_visible":true}');
      const press = () => act(() => host.Telegram?.WebView?.receiveEvent?.("main_button_pressed", {}));
      press(); // KIN-277: meant for what the Main button did before this page
      lookAtThePage();
      // Two quick presses, before the re-render that disables the button: one decision.
      act(() => {
        host.Telegram?.WebView?.receiveEvent?.("main_button_pressed", {});
        host.Telegram?.WebView?.receiveEvent?.("main_button_pressed", {});
      });
      await waitFor(() => expect(approved).toBe(1));
      await screen.findByText("Approved.");
      expect(approved).toBe(1);
    } finally {
      delete host.Telegram;
      delete host.TelegramGameProxy;
      delete host.TelegramWebviewProxy;
    }
  });

  it("needs a comment to reject and explains a stale revision", async () => {
    let calls = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a2", () => json(detail(exec, true))),
      http.post("/api/approvals/a2/reject", () => {
        calls++;
        return apiError(409, "stale_revision");
      }),
    );
    await renderApp("/approvals/a2");
    const user = userEvent.setup();
    await screen.findByRole("heading", { level: 1, name: "Add billing tables" });
    lookAtThePage();
    await user.click(screen.getByRole("button", { name: "Reject version 2" }));
    const comment = screen.getByLabelText("Comment");
    expect(comment).toHaveAttribute("aria-invalid", "true");
    expect(comment).toHaveAccessibleDescription(/explain why/i);
    expect(comment).toHaveFocus();
    expect(calls).toBe(0);

    await fill(user, comment, "split the migration");
    await user.click(screen.getByRole("button", { name: "Reject version 2" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/Version 2 is no longer current/i);
    expect(calls).toBe(1);
    expect(comment).toHaveValue("split the migration");
  });

  // KIN-524: nothing that waits is ever read-only: ask-me, member-started, missing-report and old requests keep their controls.
  it("keeps Approve and Reject on a pending plan request (ask me, member-started or older)", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(detail(exec, true))));
    await renderApp("/approvals/a2");
    expect(await screen.findByRole("button", { name: "Approve version 2" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Reject version 2" })).toBeEnabled();
  });

  it("keeps Approve and Reject on a held step (missing changes report)", async () => {
    const held: Approval = { ...exec, id: "a8", reason: "scope_exceeded", stepKey: "backend", paths: ["(no changes report)"], findings: [] };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a8", () => json({ ...detail(held, true), previous: null, changes: [] })));
    await renderApp("/approvals/a8");
    expect(await screen.findByRole("button", { name: "Approve version 2" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Reject version 2" })).toBeEnabled();
  });

  it("shows a decided plan request as a record without controls", async () => {
    const decided: Approval = { ...exec, state: "approved", approver: "owner", decidedAt: "2026-11-24T11:00:00Z" };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(detail(decided, true))));
    await renderApp("/approvals/a2");
    expect(await screen.findByText(/approved by owner/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /approve|reject/i })).not.toBeInTheDocument();
  });

  it("decides merging into dev only after verification", async () => {
    let state: TaskState = "READY";
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a3", () => json(detail(integ, true, state))),
      http.post("/api/approvals/a3/approve", () => apiError(409, "not_ready")),
    );
    const first = await renderApp("/approvals/a3");
    await screen.findByRole("heading", { level: 1, name: "Add billing tables" });
    expect(screen.getByText(/after the task has passed verification/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Approve version 2" })).not.toBeInTheDocument();
    first.unmount();

    state = "VERIFYING"; // the page still shows VERIFYING, but the task moved on meanwhile: the server refuses
    await renderApp("/approvals/a3");
    const approve = await screen.findByRole("button", { name: "Approve version 2" });
    lookAtThePage();
    await userEvent.setup().click(approve);
    expect(await screen.findByRole("alert")).toHaveTextContent(/not ready/i);
  });

  it("approves a merge for the changes on screen: the fingerprint of the detail goes with the approve (KIN-516)", async () => {
    let body: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a3", () => json({ ...detail(integ, true, "VERIFYING"), fingerprint: "fp-seen" })),
      http.post("/api/approvals/a3/approve", async ({ request }) => {
        body = await request.json();
        return json({ ...integ, state: "approved", approver: "owner" });
      }),
    );
    await renderApp("/approvals/a3");
    const approve = await screen.findByRole("button", { name: "Approve version 2" });
    lookAtThePage();
    await userEvent.setup().click(approve);
    await waitFor(() => expect(body).toMatchObject({ planRevision: 2, reviewed: "fp-seen" }));
  });

  it("shows the files of a step that went beyond its approved scope", async () => {
    const scope: Approval = { ...exec, id: "a9", reason: "scope_exceeded", stepKey: "backend", paths: ["web/app.ts"], findings: [] };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a9", () => json({ ...detail(scope, true), previous: null, changes: [] })),
    );
    const { container } = await renderApp("/approvals/a9");
    await screen.findByRole("heading", { level: 1, name: "Add billing tables" });
    const files = screen.getByRole("list", { name: "Files beyond the approved scope", hidden: true });
    expect(within(files).getByText("web/app.ts")).toBeInTheDocument();
    expect(screen.getByText(/step backend is on hold/i)).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /changes since/i })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  // KIN-277: what is approved stands before the button that approves it; hashes are in the details. The files are complete
  // but folded under their count, which also says how many are new (owner, 15.12.2026: no code, names folded with a count).
  it.each([
    ["en", "Run plan version 2", "Approve version 2", "Files the plan may change in acme/api", /Raised from L1 to L2/, /set to "Ask me"/, "Details", "The changes touch 2 files and folders: show", "1 new"],
    ["ru", "Выполнить план, версия 2", "Одобрить версию 2", "Что план может менять в acme/api", /Повышен с L1 до L2/, /«Спрашивать меня об этой задаче»/, "Подробности", "Изменения коснутся 2 файлов и папок: показать", "1 новый"],
  ] as const)("shows the revision, the files, the risk and the reason before the decision (%s)", async (lng, title, button, files, risk, why, details, count, fresh) => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(detail(exec, true))));
    const { container } = await renderApp("/approvals/a2", lng);
    const request = await screen.findByRole("region", { name: title });
    const approve = within(request).getByRole("button", { name: button });
    expect(container.querySelectorAll("main .button.primary")).toHaveLength(1);
    const fold = within(request).getAllByText(count)[0]!;
    expect(within(fold.closest("summary")!).getByText(fresh)).toBeInTheDocument();
    const list = within(request).getByRole("list", { name: files, hidden: true });
    expect(within(list).getAllByRole("listitem", { hidden: true }).map((x) => x.textContent)).toEqual(["db/migrations", `internal/billing ${lng === "ru" ? "новое" : "new"}`]);
    expect(fold.compareDocumentPosition(approve) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const facts = [within(request).getByText("Billing tables and API"), within(request).getByText(risk), within(request).getByText(why)];
    for (const fact of facts) {
      expect(fact.compareDocumentPosition(approve) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(fact.closest("details")).toBeNull(); // nothing of it is folded away
    }
    expect(request).not.toHaveTextContent(H2.slice(0, 12));
    expect(within(screen.getByRole("region", { name: details })).getByText(H2)).toBeInTheDocument();
  });

  // KIN-389 (owner): a conflict resolution is approved from plain words: what clashed, how, what was tested; the
  // files are a folded list of names and no code is shown.
  it.each([
    ["en", "Merge the agent's conflict resolution into dev", /dev changed 2 files that this task changes too/, /tests passed/, "2 files"],
    ["ru", "Слить в dev разрешение конфликта, которое сделал агент", /в dev поменяли 2 файла/, /Тесты проекта прошли/, "2 файла"],
  ] as const)("shows a conflict resolution in plain words (%s)", async (lng, title, what, tests, files) => {
    const res: Approval = { ...integ, id: "a7", reason: "conflict_resolved", stepKey: "backend", paths: ["api/login.go", "api/limit.go"],
      resolution: { repository: "acme/api", round: 1, summary: "Kept both the new rate limit and the login check.", tests: "passed",
        reviewed: true, beyond: false } };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a7", () => json(detail(res, true, "VERIFYING"))));
    const { container } = await renderApp("/approvals/a7", lng);
    const request = await screen.findByRole("region", { name: title });
    expect(within(request).getByText(what)).toBeInTheDocument();
    expect(within(request).getByText(tests)).toBeInTheDocument();
    expect(within(request).getByText(/Kept both the new rate limit and the login check/)).toBeInTheDocument();
    const folded = within(request).getByText(files);
    expect(folded.closest("details")).not.toBeNull();
    expect(folded.closest("details")!.open).toBe(false);
    expect(request.querySelector(".approval-resolution code")).toBeNull();
    await expectAccessible(container);
  });

  it("names a whole-repository scope in words", async () => {
    const d = detail(exec, true);
    d.revision.plan.steps[0]!.scope = ["."];
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals/a2", () => json(d)));
    await renderApp("/approvals/a2");
    const request = await screen.findByRole("region", { name: "Run plan version 2" });
    expect(within(request).getAllByText("The whole repository").length).toBeGreaterThan(0);
  });

  // KIN-277: an approval is a security boundary: only one deliberate press decides, and only once.
  it("ignores a press that arrives as the buttons appear, and decides once however often they are pressed", async () => {
    const writes: string[] = [];
    let answer = () => {};
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a2", () => (writes.length === 0 ? json(detail(exec, true)) : apiError(500, "internal"))),
      http.post("/api/approvals/a2/:what", async ({ params }) => {
        writes.push(String(params.what));
        await new Promise<void>((resolve) => (answer = resolve));
        return json({ ...exec, state: "approved" });
      }),
    );
    await renderApp("/approvals/a2");
    const user = userEvent.setup();
    const approve = await screen.findByRole("button", { name: "Approve version 2" });
    await user.click(approve);
    await user.click(screen.getByRole("button", { name: "Reject version 2" }));
    expect(writes).toEqual([]);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    lookAtThePage();
    await user.tripleClick(approve);
    await waitFor(() => expect(writes).toEqual(["approve"]));
    answer();
    // The page could not be read again after the decision: it is still not offered a second time.
    expect(await screen.findByText("Your decision is recorded.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /revision 2/ })).not.toBeInTheDocument();
    expect(writes).toEqual(["approve"]);
  });

  it("offers no decision when the plan shown is not the one the request is about", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a2", () => json({ ...detail(exec, true), revision: rev(2, H1, "Another plan", ["."]) })));
    await renderApp("/approvals/a2");
    expect(await screen.findByRole("alert")).toHaveTextContent(/no longer current/);
    expect(screen.queryByRole("button", { name: /revision 2/ })).not.toBeInTheDocument();
  });

  it("starts afresh on another request: no comment or tap of the last one", async () => {
    const writes: string[] = [];
    const next: Approval = { ...integ, planRevision: 2 };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a2", () => json(detail(exec, true, "VERIFYING"))),
      http.get("/api/approvals/a3", () => json(detail(next, true, "VERIFYING"))),
      http.post("/api/approvals/:id/:what", ({ params }) => {
        writes.push(`${String(params.id)} ${String(params.what)}`);
        return json(next);
      }),
    );
    await renderApp("/approvals/a2");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Comment"), "only for the plan");
    await user.click(screen.getByRole("link", { name: "Merge into dev, version 2" }));
    await screen.findByRole("region", { name: "Merge version 2 into dev" });
    expect(await screen.findByLabelText("Comment")).toHaveValue("");
    await user.click(screen.getByRole("button", { name: "Approve version 2" }));
    expect(writes).toEqual([]);
  });

  it("shows an empty state", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals", () => json([])));
    await renderApp("/approvals");
    expect(await screen.findByText("Nothing waits for a decision.")).toBeInTheDocument();
  });
});

// KIN-370: the decision first, and three answers instead of two.
describe("the answers to a request", () => {
  const thread = (over: Partial<DiscussionThread> = {}): DiscussionThread => ({
    messages: [], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 10, answerTimeoutSec: 600 },
    canWrite: true, inFlight: false, used: 0, hasSession: true, drafts: [], ...over,
  });
  const open = (d: ApprovalDetail, th: DiscussionThread = thread(), me: Me = owner) => {
    const writes: { at: string; body: unknown }[] = [];
    server.use(
      http.get("/api/auth/me", () => json(me)),
      http.get("/api/approvals/:id", () => json(d)),
      http.get("/api/tasks/t1/discussion", () => json(th)),
      http.post("/api/approvals/:id/:what", async ({ request }) => {
        writes.push({ at: new URL(request.url).pathname, body: await request.json() });
        return json(d.approval);
      }),
      http.post("/api/tasks/t1/discussion/messages", async ({ request }) => {
        writes.push({ at: new URL(request.url).pathname, body: await request.json() });
        return json({ id: "m1" }, 202);
      }),
    );
    return writes;
  };

  it("asks the planner for changes with the comment, and decides nothing by it", async () => {
    const writes = open(detail(exec, true));
    const { container } = await renderApp("/approvals/a2");
    const user = userEvent.setup();
    const ask = await screen.findByRole("button", { name: "Ask for changes" });
    expect(ask).toHaveAccessibleDescription(/comes back here for a new decision/);
    expect(screen.getByRole("button", { name: "Reject version 2" })).toHaveAccessibleDescription(/nothing runs/);
    const comment = screen.getByLabelText("Comment");
    await fill(user, comment, "split the migration");
    await user.click(ask); // as the buttons appear: not meant
    expect(writes).toEqual([]);
    lookAtThePage();
    await user.dblClick(ask);
    await expectStatus("Sent to the planner.");
    expect(writes).toEqual([{ at: "/api/tasks/t1/discussion/messages", body: { text: "split the migration" } }]);
    expect(comment).toHaveValue("");
    expect(document.activeElement).toHaveAttribute("aria-live", "polite"); // where "an answer is on its way" appears
    expect(screen.getByRole("button", { name: "Approve version 2" })).toBeEnabled();
    await expectAccessible(container);
  });

  it("needs words to ask for changes, and keeps them when it fails", async () => {
    open(detail(exec, true));
    server.use(http.post("/api/tasks/t1/discussion/messages", () => apiError(500, "internal")));
    await renderApp("/approvals/a2");
    const user = userEvent.setup();
    const ask = await screen.findByRole("button", { name: "Ask for changes" });
    lookAtThePage();
    await user.click(ask);
    const comment = screen.getByLabelText("Comment");
    expect(comment).toHaveFocus();
    expect(comment).toHaveAccessibleDescription(/what to change in the plan/);
    await fill(user, comment, "split the migration");
    await user.click(screen.getByRole("button", { name: "Ask for changes" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(comment).toHaveValue("split the migration");
  });

  it("asks for nothing about a plan that was replaced meanwhile", async () => {
    const d = detail(exec, true);
    open({ ...d, task: { ...d.task, planRevision: 3 } });
    await renderApp("/approvals/a2");
    await screen.findByText("Ask the planner about the plan");
    expect(screen.queryByRole("button", { name: "Ask for changes" })).not.toBeInTheDocument();
  });

  it("says that an answer is on its way instead of taking another question", async () => {
    open(detail(exec, true), thread({ inFlight: true }));
    await renderApp("/approvals/a2");
    expect(await screen.findByText(/planner is working on an answer/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ask for changes" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve version 2" })).toBeEnabled();
  });

  it("offers changes for a plan only: a merge and files beyond the plan are approved or rejected", async () => {
    open(detail(integ, true, "VERIFYING"));
    await renderApp("/approvals/a3");
    const reject = await screen.findByRole("button", { name: "Reject version 2" });
    expect(reject).toHaveAccessibleDescription(/nothing goes into dev/);
    expect(screen.queryByRole("button", { name: "Ask for changes" })).not.toBeInTheDocument();
  });

  it("tells someone who may not decide who does, and where to suggest changes", async () => {
    open(detail(exec, false), thread(), alice);
    await renderApp("/approvals/a2");
    expect(await screen.findByText("You can suggest changes in the plan discussion.")).toBeInTheDocument();
    for (const name of [/approve revision/i, /reject revision/i, /ask for changes/i]) expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });

  it.each([
    ["pending", /one more approval by the Owner/], ["approved", /without asking/], ["superseded", /autonomy settings/],
  ] as const)("says what follows the approval when the merge is %s", async (state, text) => {
    const d = detail(exec, true);
    d.related = [exec, { ...integ, state }];
    open(d);
    await renderApp("/approvals/a2");
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  it("marks the files the last revision did not have", async () => {
    open(detail(exec, true));
    await renderApp("/approvals/a2");
    const files = await screen.findByRole("list", { name: "Files the plan may change in acme/api" });
    expect(within(files).getAllByText("new")).toHaveLength(1);
    expect(within(files).getByText("internal/billing").closest("li")).toHaveTextContent("new");
    await userEvent.setup().click(screen.getByRole("button", { name: "2 things changed since version 1" }));
    expect(screen.getByText("Changes since version 1")).toHaveFocus();
  });

  it("leads from a replaced request to the current one", async () => {
    const d = detail(old, true);
    open({ ...d, related: [old, exec] });
    await renderApp("/approvals/a1");
    expect(await screen.findByRole("link", { name: "Review version 2" })).toHaveAttribute("href", "/approvals/a2");
    expect(screen.queryByRole("button", { name: /(approve|reject) revision/i })).not.toBeInTheDocument();
  });

  it("offers a merge only once its pull requests are in view", async () => {
    open(detail(integ, true, "VERIFYING"));
    let answer: (() => void) | undefined;
    server.use(http.get("/api/tasks/t1", async () => {
      await new Promise<void>((resolve) => (answer = resolve));
      return json({ task: { id: "t1", state: "VERIFYING" }, pullRequests: [], execution: null });
    }));
    await renderApp("/approvals/a3");
    await waitFor(() => expect(answer).toBeDefined());
    expect(screen.queryByRole("button", { name: "Approve version 2" })).not.toBeInTheDocument();
    answer!();
    expect(await screen.findByRole("button", { name: "Approve version 2" })).toBeInTheDocument();
  });

  it("shows what a merge takes, and says so when that cannot be read", async () => {
    const pull: PullRequest = { repository: "acme/api", branch: "feature/t1", headSha: "a".repeat(40), state: "open", number: 12, url: "https://github.com/acme/api/pull/12", base: "dev",
      ci: "passed", ciRound: 0, ciMaxRounds: 2, updatedAt: "2026-11-24T10:00:00Z", current: true };
    open(detail(integ, true, "VERIFYING"));
    let fails = true;
    server.use(http.get("/api/tasks/t1", () => (fails ? apiError(403, "forbidden") : json({ task: { id: "t1", state: "VERIFYING" }, pullRequests: [pull], execution: null }))));
    await renderApp("/approvals/a3");
    const again = await screen.findByRole("button", { name: "Load again" });
    expect(screen.getByRole("button", { name: "Approve version 2" })).toBeEnabled();
    fails = false;
    await userEvent.setup().click(again);
    const link = await screen.findByRole("link", { name: /acme\/api.*12/ });
    expect(link).toHaveAttribute("href", pull.url);
    expect(link.compareDocumentPosition(screen.getByRole("button", { name: "Approve version 2" })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe("approval center (project admin)", () => {
  it("shows the details read-only", async () => {
    server.use(http.get("/api/auth/me", () => json(alice)), http.get("/api/approvals/a2", () => json(detail(exec, false))));
    const { container } = await renderApp("/approvals/a2");
    await screen.findByRole("heading", { level: 1, name: "Add billing tables" });
    expect(screen.getByText("The Owner decides: only the Owner can approve or reject.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /approve/i })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  // KIN-186: the task state is its badge, never the raw enum; the details and the plan are cards like other details.
  it("shows the task state as a localized badge and the sections as cards, in EN and RU", async () => {
    server.use(http.get("/api/auth/me", () => json(alice)), http.get("/api/approvals/a2", () => json(detail(exec, false, "READY"))));
    const { unmount } = await renderApp("/approvals/a2");
    const details = await screen.findByRole("region", { name: "Details" });
    expect(details).toHaveClass("card");
    expect(within(details).getByText("The plan is ready and waits to start")).toBeInTheDocument();
    expect(within(details).queryByText("READY")).not.toBeInTheDocument();
    expect(screen.getByRole("region", { name: /^Plan, version/ })).toHaveClass("card");
    unmount();
    await renderApp("/approvals/a2", "ru");
    const ru = await screen.findByRole("region", { name: "Подробности" });
    expect(within(ru).getByText("План готов, ждёт запуска")).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/\bREADY\b/);
  });
});

describe("approval center in Russian", () => {
  it("translates the list", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/approvals", () => json([exec])));
    await renderApp("/approvals", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Ждут вас" })).toBeInTheDocument();
    expect(await screen.findByText("Выполнение плана")).toBeInTheDocument();
  });
});

describe("project risk policy", () => {
  const project: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
  // What the server recommends (its DefaultPolicy); made up here, so the web cannot have known them.
  const defaults: RiskPolicy["defaults"] = [
    { category: "paths", risk: "L2", patterns: ["infra/**", "ops/*.yml"] },
    { category: "migrations", risk: "L2", patterns: ["**/migrations/**"] },
    { category: "security", risk: "L3", patterns: ["**/auth/**", "**/vault/**"] },
    { category: "db_schema", risk: "L2", patterns: ["**/schema.*"] },
  ];
  const served = { defaults, version: "v1", maxPatterns: 32, defaultsVersion: "d1" };
  const policy: RiskPolicy = {
    custom: false,
    ...served,
    rules: [
      { category: "paths", risk: "L2", patterns: [".github/workflows/**"] },
      { category: "migrations", risk: "L2", patterns: ["**/migrations/**"] },
      { category: "security", risk: "L3", patterns: ["**/auth/**"] },
      { category: "db_schema", risk: "L2", patterns: ["**/schema.*"] },
    ],
  };
  const projectHandlers = [
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/projects/p1/members", () => json([])),
    http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", repositories: [] })),
    http.get("/api/integrations/youtrack", () => json({ configured: false })),
  ];

  const mixed: RiskPolicy = {
    custom: true,
    ...served,
    rules: [
      { category: "paths", risk: "L0", patterns: ["web/**"] },
      { category: "migrations", risk: "L1", patterns: ["**/migrations/**"] },
      { category: "security", risk: "L3", patterns: ["**/auth/**"] },
      { category: "db_schema", risk: "L2", patterns: ["**/schema.*"] },
    ],
  };
  // Policy.match skips a rule without paths, so nothing of such a category ever waits, whatever level is stored.
  const unset: RiskPolicy = {
    custom: true,
    ...served,
    rules: [
      { category: "security", risk: "L0", patterns: [] },
      { category: "paths", risk: "L2", patterns: [] },
    ],
  };
  const names = ["Paths", "Migrations", "Sign-in and security", "Database schema"];
  // The merge question matters in Full only; the level also feeds the agent's own choices and the step-up in every mode.
  const withReview = /With review, every merge waits for you, so these switches change merging only in Full\. In every mode, a switched-off category also does not raise a plan's risk:.*take its own advised option.*no extra identity check\./;

  /** Serves the policy and collects what is saved. */
  function stored(p: RiskPolicy) {
    const puts: RiskPolicy["rules"][] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      ...projectHandlers,
      http.get("/api/projects/p1/risk-policy", () => json(p)),
      http.put("/api/projects/p1/risk-policy", async ({ request }) => {
        const body = (await request.json()) as Pick<RiskPolicy, "version" | "rules">;
        if (body.version !== p.version) return apiError(409, "policy_changed");
        puts.push(body.rules);
        return json({ custom: true, ...served, rules: body.rules, version: "v2" });
      }),
    );
    return puts;
  }

  async function openForm(user: ReturnType<typeof userEvent.setup>) {
    await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    await user.click(await within(section).findByRole("button", { name: "Change the rules" }));
    return screen.getByRole("dialog", { name: "Risk policy" });
  }

  it("says which categories wait for the Owner, without the risk levels, and when the switches act (KIN-570)", async () => {
    stored(mixed);
    await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    const list = await within(section).findByRole("list", { name: "Before a merge into dev" });
    expect(within(list).getAllByRole("listitem").map((x) => x.textContent)).toEqual([
      "PathsDoes not wait", "MigrationsDoes not wait", "Sign-in and securityWaits for you", "Database schemaWaits for you",
    ]);
    expect(within(section).getByText(withReview)).toBeInTheDocument();
    expect(section.textContent).not.toMatch(/\bL[0-3]\b/);
    expect(within(section).queryByText("**/auth/**")).not.toBeInTheDocument();
  });

  it("has one switch per category, on for a stored L2 or L3 and off for L0 or L1 (KIN-570)", async () => {
    stored(mixed);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    const boxes = within(dialog).getAllByRole("checkbox");
    expect(boxes).toHaveLength(4);
    expect(boxes.map((b) => b.getAttribute("aria-checked"))).toEqual(["false", "false", "true", "true"]);
    names.forEach((name, i) => {
      expect(boxes[i]).toHaveAccessibleName(name);
      expect(boxes[i]).toHaveAccessibleDescription("Ask me before merging if it is touched");
    });
    expect(within(dialog).getByText(withReview)).toBeInTheDocument();
    expect(within(dialog).queryByRole("combobox")).not.toBeInTheDocument();
    expect([...dialog.querySelectorAll("details")].map((d) => d.open)).toEqual([false, false, false, false]); // the paths stay folded
    expect(dialog.textContent).not.toMatch(/\bL[0-3]\b/);
  });

  it.each([["the default", policy], ["its own", mixed], ["one without paths", unset]])("saves nothing when %s policy is left as it is (KIN-593)", async (_, p) => {
    const puts = stored(p);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    await user.click(within(dialog).getByRole("button", { name: "Save risk policy" }));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(puts).toEqual([]);
  });

  it("turns a category on as L2 (L3 for security), off as L0, and back to the stored level (KIN-570)", async () => {
    const puts = stored(mixed);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    const box = (name: string) => within(dialog).getByRole("checkbox", { name });
    await user.click(box("Paths")); // L0 -> L2
    await user.click(box("Migrations")); // on and off again: L1 as before
    await user.click(box("Migrations"));
    await user.click(box("Sign-in and security")); // off and on again: L3 as before
    await user.click(box("Sign-in and security"));
    await user.click(box("Database schema")); // L2 -> L0
    await user.click(within(dialog).getByRole("button", { name: "Save risk policy" }));
    await expectStatus("Risk policy saved.");
    expect(puts.at(-1)).toEqual([
      { ...mixed.rules[0], risk: "L2" }, mixed.rules[1], mixed.rules[2], { ...mixed.rules[3], risk: "L0" },
    ]);
  });

  describe("return to the default rules (KIN-597)", () => {
    const own: RiskPolicy = {
      custom: true,
      ...served,
      rules: [
        { category: "paths", risk: "L2", patterns: ["billing/**", "infra/**"] },
        { category: "migrations", risk: "L0", patterns: ["**/migrations/**"] },
        { category: "security", risk: "L2", patterns: ["**/auth/**", "**/vault/**"] },
        { category: "db_schema", risk: "L2", patterns: ["**/schema.*"] },
      ],
    };
    const back: RiskPolicy = { custom: false, ...served, rules: defaults, version: "v0" };

    async function openReset(user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) {
      await user.click(within(dialog).getByRole("button", { name: "Return to the default rules" }));
      return screen.getByRole("alertdialog", { name: "Return to the default rules?" });
    }
    const itemsOf = (ask: HTMLElement, name: string) =>
      [...within(ask).getByRole("list", { name }).children].map((x) => x.textContent);
    const goneOf = (ask: HTMLElement) => itemsOf(ask, "Some of what waits for you now may stop waiting.");

    /** Collects the versions reset. */
    function resets() {
      const sent: unknown[] = [];
      server.use(
        http.post("/api/projects/p1/risk-policy/reset", async ({ request }) => {
          sent.push(await request.json());
          return json(back);
        }),
      );
      return sent;
    }

    it("shows what changes, and what stops waiting, before anything is sent", async () => {
      stored(own);
      const sent = resets();
      const user = userEvent.setup();
      const dialog = await openForm(user);
      const ask = await openReset(user, dialog);
      // What goes stands first, under the warning; what comes after it.
      expect(goneOf(ask)).toEqual(["PathsNo longer watched:billing/**"]);
      expect(itemsOf(ask, "What else changes")).toEqual([
        "PathsAdded:ops/*.yml",
        "MigrationsDoes not wait → Waits for you",
        "Sign-in and securityApproving a change here will need its own identity confirmation every time.",
      ]);
      expect(ask).toHaveTextContent("Waiting requests stay for you to decide.");
      expect(ask).toHaveTextContent("a waiting merge request can change its risk, reasons and identity check.");
      expect(ask).not.toHaveTextContent("not saved");
      await expectAccessible(ask);
      await user.click(within(ask).getByRole("button", { name: "Cancel" }));
      expect(dialog).toBeInTheDocument();
      expect(sent).toEqual([]);
    });

    it("sends the version the dialog opened on and leaves the project on the defaults", async () => {
      stored(own);
      const sent = resets();
      const user = userEvent.setup();
      const dialog = await openForm(user);
      const ask = await openReset(user, dialog);
      await user.click(within(ask).getByRole("button", { name: "Return to the default rules" }));
      await expectStatus("The project follows the default rules again.");
      expect(sent).toEqual([{ version: "v1", defaultsVersion: "d1" }]);
      expect(dialog).not.toBeInTheDocument();
      expect(screen.getByText("The default rules apply to this project.")).toBeInTheDocument();
    });

    it("says that nothing stops waiting when the defaults only add", async () => {
      stored({ ...own, rules: defaults.map((r, i) => (i === 0 ? { ...r, patterns: ["infra/**"] } : r)) });
      const user = userEvent.setup();
      const ask = await openReset(user, await openForm(user));
      expect(ask).toHaveTextContent("Nothing that waits for you by these rules stops waiting.");
      expect(ask).not.toHaveTextContent("may stop waiting");
      expect(within(ask).getByRole("list", { name: "What else changes" })).toBeInTheDocument();
    });

    it("says so when the own rules equal the defaults", async () => {
      stored({ ...own, rules: defaults });
      const user = userEvent.setup();
      const ask = await openReset(user, await openForm(user));
      expect(ask).toHaveTextContent("Your rules match the default ones today.");
      expect(within(ask).queryByRole("list")).not.toBeInTheDocument();
    });

    it("asks before an unsaved draft is lost, and keeps it on Cancel", async () => {
      stored(own);
      const sent = resets();
      const user = userEvent.setup();
      const dialog = await openForm(user);
      const field = await paths(user, dialog, "Paths");
      await user.type(field, "{Enter}mine/**");
      const ask = await openReset(user, dialog);
      expect(ask).toHaveTextContent("What you typed in this window is not saved and will be lost.");
      await user.click(within(ask).getByRole("button", { name: "Cancel" }));
      expect(field).toHaveDisplayValue(/mine/);
      expect(sent).toEqual([]);
    });

    it("is not offered to a project that follows the defaults", async () => {
      stored(policy);
      const user = userEvent.setup();
      const dialog = await openForm(user);
      expect(within(dialog).queryByRole("button", { name: "Return to the default rules" })).not.toBeInTheDocument();
    });

    it("does not overwrite a change made on another device, and shows the rules as they are now", async () => {
      stored(own);
      const theirs: RiskPolicy = { ...own, version: "v2", defaultsVersion: "d2", rules: own.rules.map((r, i) => (i === 0 ? { ...r, patterns: ["web/**"] } : r)) };
      const sent: unknown[] = [];
      server.use(
        http.post("/api/projects/p1/risk-policy/reset", async ({ request }) => {
          const body = (await request.json()) as { version: string };
          sent.push(body);
          return body.version === "v2" ? json(back) : apiError(409, "policy_changed");
        }),
      );
      const user = userEvent.setup();
      const dialog = await openForm(user);
      let ask = await openReset(user, dialog);
      server.use(http.get("/api/projects/p1/risk-policy", () => json(theirs)));
      await user.click(within(ask).getByRole("button", { name: "Return to the default rules" }));
      const notice = await within(dialog).findByRole("alert");
      expect(notice).toHaveTextContent(/^Nothing was reset: the rules or the default rules were changed meanwhile\./);
      await waitFor(() => expect(notice).toHaveFocus());
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
      // Not before the current rules are read.
      expect(within(dialog).queryByRole("button", { name: "Return to the default rules" })).not.toBeInTheDocument();
      await user.click(within(notice).getByRole("button", { name: "Load the current rules" }));
      ask = await openReset(user, dialog);
      expect(goneOf(ask)).toEqual(["PathsNo longer watched:web/**"]);
      expect(itemsOf(ask, "What else changes")[0]).toBe("PathsAdded:infra/**ops/*.yml");
      await user.click(within(ask).getByRole("button", { name: "Return to the default rules" }));
      await expectStatus("The project follows the default rules again.");
      expect(sent).toEqual([{ version: "v1", defaultsVersion: "d1" }, { version: "v2", defaultsVersion: "d2" }]);
    });

    it("says in the dialog why a reset failed", async () => {
      stored(own);
      server.use(http.post("/api/projects/p1/risk-policy/reset", () => apiError(500, "internal")));
      const user = userEvent.setup();
      const dialog = await openForm(user);
      const ask = await openReset(user, dialog);
      await user.click(within(ask).getByRole("button", { name: "Return to the default rules" }));
      expect(await within(dialog).findByRole("alert")).toBeInTheDocument();
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });

    it("reads in Russian", async () => {
      stored(own);
      const user = userEvent.setup();
      await renderApp("/projects/p1/risk-policy", "ru");
      await user.click(await screen.findByRole("button", { name: "Изменить правила" }));
      await user.click(screen.getByRole("button", { name: "Вернуть правила по умолчанию" }));
      const ask = screen.getByRole("alertdialog", { name: "Вернуть правила по умолчанию?" });
      expect(ask).toHaveTextContent("Часть того, что сейчас вас ждёт, может перестать ждать.");
      expect(ask).toHaveTextContent("Больше не отслеживаются");
    });
  });

  it.each([
    ["security", "L3"],
    ["paths", "L2"],
  ] as const)("switches %s on as %s", (category, risk) => {
    expect(nextRisk("L0", category, true)).toBe(risk);
    expect(nextRisk("L1", category, true)).toBe(risk);
    expect(nextRisk("L1", category, false)).toBe("L1");
    expect(nextRisk("L3", category, true)).toBe("L3");
    expect(nextRisk("L2", category, false)).toBe("L0");
  });

  it("reads in Russian (KIN-570)", async () => {
    stored(mixed);
    await renderApp("/projects/p1/risk-policy", "ru");
    const section = await screen.findByRole("region", { name: "Политика риска" });
    expect(await within(section).findAllByText("Ждёт вас")).toHaveLength(2);
    expect(within(section).getAllByText("Не ждёт")).toHaveLength(2);
    expect(within(section).getByText(/С ревью вас ждёт каждое слияние, поэтому на слияние переключатели влияют только в «Полной»\. В любом режиме выключенная категория ещё и не повышает риск плана/)).toBeInTheDocument();
  });

  it("says that a step which leaves the plan's files runs on and the merge waits (KIN-570)", async () => {
    stored(mixed);
    await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    await within(section).findByRole("list", { name: "Before a merge into dev" });
    expect(section.textContent).toMatch(/A step that changes a file the plan did not list is not stopped: it runs on.*the merge into dev waits for you/);
    expect(section.textContent).not.toMatch(/stops until you answer/);
  });

  it("never says that a category without paths waits (KIN-570)", async () => {
    stored(unset);
    await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    const list = await within(section).findByRole("list", { name: "Before a merge into dev" });
    for (const item of within(list).getAllByRole("listitem")) {
      expect(item).toHaveTextContent("Does not wait");
      expect(item).toHaveTextContent("No paths, so no merge will ever wait for you because of this category.");
    }
    expect(within(list).queryByText("Waiting for you")).not.toBeInTheDocument();
  });

  it("cannot switch on a category while it has no paths (KIN-570)", async () => {
    stored(unset);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    for (const box of within(dialog).getAllByRole("checkbox")) {
      expect(box).not.toBeChecked();
      expect(box).toBeDisabled();
      expect(box).toHaveAccessibleDescription(noPaths);
    }
  });

  const noPaths = "No paths, so no merge will ever wait for you because of this category.";
  const box = (dialog: HTMLElement, name: string) => within(dialog).getByRole("checkbox", { name });
  /** The category's paths; hidden: the fold is closed until the test opens it. */
  const paths = async (user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement, name: string) => {
    const card = box(dialog, name).closest<HTMLElement>(".card")!;
    await user.click(within(card).getByText("Which files belong here"));
    return within(card).getByRole("textbox", { name: "Paths in the repository, one per line" });
  };
  const saveIt = (user: ReturnType<typeof userEvent.setup>, dialog: HTMLElement) => user.click(within(dialog).getByRole("button", { name: "Save risk policy" }));

  it("gives a category without paths the server's recommended ones and switches it on, in one press (KIN-593)", async () => {
    const puts = stored(unset);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    await user.click(within(dialog).getByRole("button", { name: "Add the recommended paths: Sign-in and security" }));
    const security = box(dialog, "Sign-in and security");
    expect(security).toBeChecked();
    await waitFor(() => expect(security).toHaveFocus());
    expect(security).toHaveAccessibleDescription("Ask me before merging if it is touched");
    expect(within(dialog).queryByRole("button", { name: "Add the recommended paths: Sign-in and security" })).not.toBeInTheDocument();
    await saveIt(user, dialog);
    await expectStatus("Risk policy saved.");
    expect(puts).toEqual([[{ category: "security", risk: "L3", patterns: ["**/auth/**", "**/vault/**"] }, unset.rules[1]]]);
  });

  it("adds the recommended paths a category lacks, and keeps its own and its switch (KIN-593)", async () => {
    // paths: only its own; security: one of the recommended two and one of its own; the others have all of them, and more.
    const own: RiskPolicy = { ...mixed, rules: [
      mixed.rules[0]!, { ...mixed.rules[1]!, patterns: ["**/migrations/**", "sql/**"] }, { ...mixed.rules[2]!, patterns: ["**/auth/**", "billing/**"] }, mixed.rules[3]!,
    ] };
    const puts = stored(own);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    expect(within(dialog).getAllByRole("button", { name: /^Add the recommended paths/ }).map((b) => b.getAttribute("aria-label"))).toEqual([
      "Add the recommended paths: Paths", "Add the recommended paths: Sign-in and security",
    ]);
    await user.click(within(dialog).getByRole("button", { name: "Add the recommended paths: Paths" }));
    await user.click(within(dialog).getByRole("button", { name: "Add the recommended paths: Sign-in and security" }));
    expect(box(dialog, "Paths")).not.toBeChecked();
    await saveIt(user, dialog);
    await expectStatus("Risk policy saved.");
    expect(puts).toEqual([[
      { ...own.rules[0], patterns: ["web/**", "infra/**", "ops/*.yml"] }, own.rules[1],
      { ...own.rules[2], patterns: ["**/auth/**", "billing/**", "**/vault/**"] }, own.rules[3],
    ]]);
  });

  it("adds nothing when a category would have more paths than the server takes (KIN-593)", async () => {
    const full = Array.from({ length: 31 }, (_, i) => `own-${i}/**`);
    stored({ ...mixed, rules: [{ ...mixed.rules[0]!, patterns: full }, ...mixed.rules.slice(1)] });
    const user = userEvent.setup();
    const dialog = await openForm(user);
    await user.click(within(dialog).getByRole("button", { name: "Add the recommended paths: Paths" }));
    expect(within(dialog).getByText(/^Not added: it would be 33 paths, and a category takes at most 32\./)).toBeInTheDocument();
    const field = within(dialog).getByDisplayValue(/own-0/);
    expect(field).toHaveValue(full.join("\n"));
    await waitFor(() => expect(field).toHaveFocus());
  });

  it("does not overwrite rules changed meanwhile: keeps what was typed, and loads the current ones on request (KIN-593)", async () => {
    const puts = stored(policy);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    await user.type(await paths(user, dialog, "Paths"), "{Enter}mine/**");
    // Somebody else saves the first own rules of the project.
    const theirs: RiskPolicy = { ...mixed, version: "v2" };
    let fail = true;
    server.use(
      http.put("/api/projects/p1/risk-policy", async ({ request }) => {
        const body = (await request.json()) as Pick<RiskPolicy, "version" | "rules">;
        if (body.version !== "v2") return apiError(409, "policy_changed");
        puts.push(body.rules);
        return json({ ...theirs, rules: body.rules, version: "v3" });
      }),
      http.get("/api/projects/p1/risk-policy", () => (fail ? apiError(500, "internal") : json(theirs))),
    );
    await saveIt(user, dialog);
    const notice = await within(dialog).findByRole("alert");
    expect(notice).toHaveTextContent(/^Not saved: the rules were changed while you were editing\./);
    await waitFor(() => expect(notice).toHaveFocus());
    expect(within(dialog).queryByText(/^This project follows the default rules/)).not.toBeInTheDocument(); // no longer so
    const field = within(dialog).getByDisplayValue(/mine/);
    await expectAccessible(dialog);

    // They cannot be read right now: the dialog and the draft stay.
    await user.click(within(notice).getByRole("button", { name: "Load the current rules" }));
    await waitFor(() => expect(within(dialog).getAllByRole("alert")).toHaveLength(2));
    expect(field).toHaveDisplayValue(/mine/);
    fail = false;
    await user.click(within(dialog).getByRole("button", { name: "Load the current rules" }));
    await waitFor(() => expect(field).toHaveValue("web/**"));
    expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(dialog).getByRole("group", { name: "Before a merge into dev" })).toHaveFocus();
    expect(puts).toEqual([]);
    await user.type(field, "{Enter}mine/**");
    await saveIt(user, dialog);
    await expectStatus("Risk policy saved.");
    expect(puts).toEqual([[{ ...mixed.rules[0], patterns: ["web/**", "mine/**"] }, ...mixed.rules.slice(1)]]);
  });

  it("keeps the open dialog and its draft when the rules cannot be read again (KIN-593)", async () => {
    stored(mixed);
    const user = userEvent.setup();
    const { client } = await renderApp("/projects/p1/risk-policy");
    await user.click(await screen.findByRole("button", { name: "Change the rules" }));
    const dialog = screen.getByRole("dialog", { name: "Risk policy" });
    const field = await paths(user, dialog, "Paths");
    await user.type(field, "{Enter}mine/**");
    server.use(http.get("/api/projects/p1/risk-policy", () => apiError(500, "internal")));
    await act(() => client.refetchQueries({ queryKey: ["risk-policy", "p1"] }));
    expect(client.getQueryState(["risk-policy", "p1"])?.status).toBe("error");
    expect(dialog).toBeInTheDocument();
    expect(field).toHaveValue("web/**\nmine/**");
  });

  // Paths stored before the server checked them (KIN-593): the first two categories have only such paths, one of them
  // matching in part; the third has a good one too; the fourth is switched off.
  const marked: RiskPolicy = { ...mixed, rules: [
    { category: "paths", risk: "L2", patterns: ["{a,b}/**", "a, b"], suspect: [{ pattern: "{a,b}/**", code: "pattern_braces" }, { pattern: "a, b", code: "pattern_comma" }] },
    { category: "migrations", risk: "L2", patterns: ["docs/**.md"], suspect: [{ pattern: "docs/**.md", code: "pattern_stars" }] },
    { category: "security", risk: "L3", patterns: ["!x/**", "**/auth/**"], suspect: [{ pattern: "!x/**", code: "pattern_negated" }] },
    { category: "db_schema", risk: "L0", patterns: ["C:/db"], suspect: [{ pattern: "C:/db", code: "pattern_drive" }] },
  ] };
  const doubt = "Check the paths: this may not wait for you";

  it("does not promise that a category waits when none of its paths works as written (KIN-593)", async () => {
    stored(marked);
    const { container } = await renderApp("/projects/p1/risk-policy");
    const list = await screen.findByRole("list", { name: "Before a merge into dev" });
    const items = within(list).getAllByRole("listitem");
    [doubt, doubt, "Waits for you", "Does not wait"].forEach((state, i) => expect(within(items[i]!).getByText(state)).toBeInTheDocument());
    expect(items[0]).toHaveTextContent(/\{a,b\}\/\*\* This path does not work as written\. Braces .*put \? or \* in its place\./);
    expect(items[1]).toHaveTextContent("docs/**.md This path does not work as written. ** works only as a whole folder name");
    expect(items[2]).toHaveTextContent("!x/** This path does not work as written.");
    expect(items[2]).not.toHaveTextContent("**/auth/** This path");
    expect(list).not.toHaveTextContent(/never match/);
    await expectAccessible(container);
  });

  it("clears the mark with its line, and blocks neither the switch nor the save (KIN-593)", async () => {
    const puts = stored(marked);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    const card = box(dialog, "Paths").closest<HTMLElement>(".card")!;
    expect(box(dialog, "Paths")).toBeChecked();
    expect(box(dialog, "Paths")).toHaveAccessibleDescription(doubt);
    expect(box(dialog, "Sign-in and security")).toHaveAccessibleDescription("Ask me before merging if it is touched");
    expect(within(card).getAllByText(/This path does not work as written/)).toHaveLength(2);

    const field = await paths(user, dialog, "Paths");
    await user.clear(field);
    await user.type(field, "a, b{Enter}good/**");
    expect(within(card).getAllByText(/This path does not work as written/)).toHaveLength(1);
    expect(box(dialog, "Paths")).toHaveAccessibleDescription("Ask me before merging if it is touched");
    await user.clear(field);
    await user.type(field, "good/**");
    expect(within(card).queryByText(/This path does not work as written/)).not.toBeInTheDocument();

    await user.click(box(dialog, "Database schema"));
    expect(box(dialog, "Database schema")).toBeChecked();
    expect(box(dialog, "Database schema")).toHaveAccessibleDescription(doubt);
    await expectAccessible(dialog);
    await saveIt(user, dialog);
    await expectStatus("Risk policy saved.");
    expect(puts).toEqual([[
      { category: "paths", risk: "L2", patterns: ["good/**"] }, { category: "migrations", risk: "L2", patterns: ["docs/**.md"] },
      { category: "security", risk: "L3", patterns: ["!x/**", "**/auth/**"] }, { category: "db_schema", risk: "L2", patterns: ["C:/db"] },
    ]]);
  });

  it("sends nothing for an untouched policy with marked paths, and marks them in Russian (KIN-593)", async () => {
    const puts = stored(marked);
    const user = userEvent.setup();
    await renderApp("/projects/p1/risk-policy", "ru");
    expect(await screen.findAllByText("Проверьте пути: может не ждать вас")).toHaveLength(2);
    expect(screen.getAllByText(/Этот путь не работает так, как написан\./)).toHaveLength(5);
    await user.click(screen.getByRole("button", { name: "Изменить правила" }));
    const dialog = screen.getByRole("dialog", { name: "Политика риска" });
    await user.click(within(dialog).getByRole("button", { name: "Сохранить политику риска" }));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(puts).toEqual([]);
  });

  it.each([["follows the default rules", policy, 1], ["has its own rules", mixed, 0]])("says before saving what it means for a project that %s (KIN-593)", async (_, p, times) => {
    stored(p);
    const dialog = await openForm(userEvent.setup());
    expect(within(dialog).queryAllByText(/^This project follows the default rules\. Once you save a change, all four categories become its own/)).toHaveLength(times);
  });

  it("saves the Owner's own paths, one per line, blank lines left out (KIN-593)", async () => {
    const puts = stored(mixed);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    const field = await paths(user, dialog, "Database schema");
    expect(field).toHaveValue("**/schema.*");
    expect(field).toHaveAccessibleDescription(/\*\*\/\*\.sql is every \.sql file in any folder, while \*\.sql is only those at the root/);
    await user.type(field, "{Enter}{Enter}  db/** {Enter}");
    await saveIt(user, dialog);
    await expectStatus("Risk policy saved.");
    expect(puts).toEqual([[...mixed.rules.slice(0, 3), { ...mixed.rules[3], patterns: ["**/schema.*", "db/**"] }]]);
  });

  it("says plainly that a category whose last path is removed never waits (KIN-593)", async () => {
    const puts = stored(mixed);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    expect(within(dialog).queryByText(noPaths)).not.toBeInTheDocument();
    await user.clear(await paths(user, dialog, "Sign-in and security"));
    expect(within(dialog).getByText(noPaths).closest("[aria-live=polite]")).toBeInTheDocument();
    expect(box(dialog, "Sign-in and security")).not.toBeChecked();
    expect(box(dialog, "Sign-in and security")).toBeDisabled();
    await expectAccessible(dialog);
    await saveIt(user, dialog);
    await expectStatus("Risk policy saved.");
    expect(puts.at(-1)?.[2]).toEqual({ ...mixed.rules[2], patterns: [] });
  });

  it.each([
    ["rules[3].patterns[1]", "pattern_format", /^“\/etc” cannot be used\. Write a path inside the repository/],
    ["rules[3].patterns[1]", "pattern_braces", /^“\/etc” cannot be used\. Braces \{ \} do not work here: .* If a name has a brace in it, put \? or \* in its place\.$/],
    ["rules[3].patterns", "too_many_patterns", /^Use at most 32 paths per category\.$/],
  ])("shows the server's refusal of %s in words at the paths it is about (KIN-593)", async (field, code, text) => {
    stored(mixed);
    server.use(http.put("/api/projects/p1/risk-policy", () => json({ error: "validation", message: code, field }, 422)));
    const user = userEvent.setup();
    const dialog = await openForm(user);
    const input = await paths(user, dialog, "Database schema");
    await user.type(input, "{Enter}/etc");
    await user.click(within(dialog).getAllByText("Which files belong here")[3]!); // folded again: the refusal opens it
    const fold = input.closest("details")!;
    expect(fold.open).toBe(false);
    let openOnFocus: boolean | undefined; // a browser refuses the focus to a field in a closed fold, jsdom does not
    input.addEventListener("focus", () => (openOnFocus = fold.open), { once: true });
    await saveIt(user, dialog);
    expect(await within(dialog).findByText(text)).toBeInTheDocument();
    await waitFor(() => expect(input).toHaveFocus());
    expect(openOnFocus).toBe(true);
    expect(input).toBeInvalid();
    // Closed by hand and refused again for the same reason: it opens again.
    await user.click(within(dialog).getAllByText("Which files belong here")[3]!);
    await waitFor(() => expect(fold.open).toBe(false));
    await saveIt(user, dialog);
    await waitFor(() => expect(fold.open).toBe(true));
    await waitFor(() => expect(input).toHaveFocus());
    await user.type(input, "x");
    expect(input).toBeValid();
  });

  it("sends a category without paths back at its stored level while another one is switched (KIN-570)", async () => {
    const some: RiskPolicy = { custom: true, ...served, rules: [{ category: "paths", risk: "L2", patterns: [] }, { category: "migrations", risk: "L0", patterns: ["**/migrations/**"] }] };
    const puts = stored(some);
    const user = userEvent.setup();
    const dialog = await openForm(user);
    await user.click(within(dialog).getByRole("checkbox", { name: "Migrations" }));
    await user.click(within(dialog).getByRole("button", { name: "Save risk policy" }));
    await expectStatus("Risk policy saved.");
    expect(puts).toEqual([[some.rules[0], { ...some.rules[1], risk: "L2" }]]);
  });

  it("is read-only for a project admin", async () => {
    server.use(
      http.get("/api/auth/me", () => json(alice)),
      http.get("/api/projects/p1", () => json({ ...project, myRole: "project_admin" })),
      http.get("/api/projects/p1/members", () => json([])),
      http.get("/api/projects/p1/risk-policy", () => json(policy)),
    );
    const { container } = await renderApp("/projects/p1/risk-policy");
    const section = await screen.findByRole("region", { name: "Risk policy" });
    expect(await within(section).findByRole("list", { name: "Before a merge into dev" })).toBeInTheDocument();
    expect(within(section).getByText("Only the Owner can change the policy.")).toBeInTheDocument();
    expect(within(section).queryByRole("button", { name: "Change the rules" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("approval with step-up (KIN-442)", () => {
  it("an L2 approval asks who you are once, then sends the approval again", async () => {
    let posts = 0;
    let prompts = 0;
    let decided = false;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a2", () => json(detail(decided ? { ...exec, state: "approved", approver: "owner", decidedAt: "2026-11-24T11:00:00Z" } : exec, !decided))),
      http.post("/api/approvals/a2/approve", () => {
        if (++posts === 1) return json({ error: "step_up_required", message: "confirm", scope: `approval:a2.${H2}`, tier: "sensitive", methods: ["password"] }, 403);
        decided = true;
        return json({ ...exec, state: "approved", approver: "owner" });
      }),
      http.post("/api/auth/step-up", () => (prompts++, json({ status: "granted", scope: `approval:a2.${H2}`, method: "password", expiresAt: "2026-11-24T10:05:00Z" }))),
    );
    const { container } = await renderApp("/approvals/a2");
    const user = userEvent.setup();
    const approve = await screen.findByRole("button", { name: "Approve version 2" });
    lookAtThePage();
    await user.click(approve);
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/Approving a plan needs one more confirmation/);
    await expectAccessible(container);
    await fill(user, within(stepUp).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));
    await expectStatus("Approved.");
    expect(posts).toBe(2);
    expect(prompts).toBe(1);
  });

  it("cancelling the step-up leaves the request undecided and says so without an error", async () => {
    let posts = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/a2", () => json(detail(exec, true))),
      http.post("/api/approvals/a2/approve", () => (posts++, json({ error: "step_up_required", message: "confirm", scope: `approval:a2.${H2}`, tier: "dangerous", methods: ["password"] }, 403))),
    );
    await renderApp("/approvals/a2");
    const user = userEvent.setup();
    const approve = await screen.findByRole("button", { name: "Approve version 2" });
    lookAtThePage();
    await user.click(approve);
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    await user.click(within(stepUp).getByRole("button", { name: "Cancel" }));
    await expectStatus("Not confirmed, so nothing was changed.");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve version 2" })).toBeEnabled();
    expect(posts).toBe(1);
  });
});
