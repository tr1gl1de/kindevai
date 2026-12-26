// KIN-679 (calm UI): a conversation without service noise. Named after the issue's criteria.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { OrchestratorAction, ReviewCardData, TaskDetail } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { feedTask, renderFeed, talkOf } from "../../test/taskFeed";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { ProjectChat } from "../projectChat/ProjectChat";
import { ReviewCard } from "../taskChat/ReviewCard";

const at = "2026-12-15T10:00:00Z";
const src = join(__dirname, "..", "..");
/** The declarations of the rules whose selector matches, in a feature's sheet, comments aside. */
const rules = (sheet: string, selector: RegExp): string =>
  [...readFileSync(join(src, sheet), "utf8").replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]+)\{([^{}]*)\}/g)]
    .filter(([, s]) => selector.test(s!.trim())).map(([, , body]) => body!).join(";");

async function wrapped(ui: React.ReactElement) {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}><I18nextProvider i18n={i18n}><MemoryRouter>{ui}</MemoryRouter></I18nextProvider></QueryClientProvider>,
  );
}

describe("KIN-679 criterion 1: the feed's events are quiet, one thing asks for the person", () => {
  const merged = { repository: "acme/api", branch: "x", base: "dev", number: 7, merge: "merged", updatedAt: at, ci: "passed" };
  const open = { id: "d1", stepId: "s1", stepKey: "api", fence: 2, kind: "choice", state: "open", question: "Which store?",
    options: [{ id: "files", label: "Files" }], createdAt: at, expiresAt: "2026-12-30T10:00:00Z" };
  const step = { id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "COMPLETED", fence: 2,
    agentTime: { ms: 0, status: "none" }, report: "", attempts: [] };

  it("marks only the line that waits for an answer, and draws the others as one quiet run", async () => {
    server.use(http.get("/api/tasks/t1/decisions", () => json({ canAnswer: true, decisions: [open, { ...open, id: "d2", question: "Which queue?", createdAt: "2026-12-15T10:01:00Z" }] })));
    await renderFeed(feedTask({ pullRequests: [merged] as unknown as TaskDetail["pullRequests"], task: { state: "RUNNING" },
      execution: { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: at, finishedAt: null, steps: [step], agentTime: { ms: 0, status: "none" }, summary: "" } as unknown as TaskDetail["execution"] }));
    const log = await screen.findByRole("log");
    await within(log).findByText("Which queue?");
    const events = log.querySelectorAll(".feed-event");
    expect(events.length).toBeGreaterThanOrEqual(3);
    const waits = log.querySelectorAll(".feed-event[data-waits]");
    expect(waits).toHaveLength(1);
    expect(waits[0]).toHaveTextContent("Which store?");
    // Every other line that waits keeps the warning cue: it is not history.
    const second = [...events].find((e) => e.textContent!.includes("Which queue?"))!;
    expect(second.querySelector(".chat-notice-warning")).not.toBeNull();
    expect(log.querySelector(".chat-notice-success")).toBeNull(); // a thing that went well is not loud
  });

  it("draws quiet lines muted and close together, and the waiting one on a tonal plate without a frame", () => {
    const sheet = "features/taskFeed/taskFeed.css";
    expect(rules(sheet, /^\.feed-event:not\(\[data-waits\]\)$/)).toContain("color: var(--muted)");
    expect(rules(sheet, /\+ \.message-notice:has\(> \.feed-event:not\(\[data-waits\]\)\)$/)).toContain("margin-block-start");
    const plate = rules(sheet, /^\.feed-event\[data-waits\]$/);
    expect(plate).toContain("background: var(--action-fill)");
    expect(plate).not.toContain("border:");
  });
});

describe("KIN-679 criterion 1: a stop and a failure in the feed", () => {
  const stands = (actionable: boolean) => {
    server.use(http.get("/api/blockers", () => json({ total: 1, blockers: [{ id: "b1", kind: "runner_offline", projectId: "p1", projectName: "Web", title: "Add billing",
      taskId: "t1", since: at, who: { kind: actionable ? "owner" : "system" }, action: "start_runner", where: { href: "/tasks/t1" }, impact: 1, actionable, mine: actionable }] })));
    return renderFeed(feedTask({ canManage: true, task: { state: "BLOCKED", blockReason: "ci" } as TaskDetail["task"] }));
  };

  it.each([["the person can act", true], ["only the system is waited for", false]] as const)("puts the stop on the plate only when %s", async (_, actionable) => {
    await stands(actionable);
    const link = await screen.findByRole("link", { name: /./ });
    const line = link.closest(".feed-event")!;
    expect(line.hasAttribute("data-waits")).toBe(actionable);
    expect(!!line.querySelector(".chat-notice-warning")).toBe(actionable);
  });

  it("keeps the words of a failed step in the text's colour", async () => {
    const step = { id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "FAILED", fence: 2, agentTime: { ms: 0, status: "none" }, report: "",
      attempts: [{ number: 1, runnerId: "r1", fence: 2, state: "FAILED", startedAt: at, finishedAt: at, agent: "claude" }] };
    await renderFeed(feedTask({ task: { state: "COMPLETED" }, execution: { id: "e1", planRevision: 1, planHash: "h", state: "FAILED", createdAt: at, finishedAt: at, steps: [step],
      agentTime: { ms: 0, status: "none" }, summary: "" } as unknown as TaskDetail["execution"] }));
    const log = await screen.findByRole("log");
    await waitFor(() => expect(log.querySelector(".feed-event[data-failed]")).not.toBeNull());
    expect(rules("features/taskFeed/taskFeed.css", /^\.feed-event\[data-failed\] \.chat-notice-head$/)).toContain("color: var(--text)");
  });
});

describe("KIN-679 criterion 2: one quiet line over the field, no frames inside frames", () => {
  it("says everything about a message's limits in one paragraph", async () => {
    server.use(http.get("/api/tasks/t1/talk", () => json(talkOf({ because: "plan_limit", hour: { used: 27, max: 30 } }))));
    await renderFeed();
    const hour = await screen.findByText("Your messages this hour: 27 of 30.");
    expect(screen.getByText(/its messages are used up/).closest("p")).toBe(hour.closest("p"));
    expect(rules("features/taskFeed/taskFeed.css", /^\.task-feed-effect$/)).toContain("flex-wrap: wrap");
  });

  const act = (id: string, cursor: number, over: Partial<OrchestratorAction>): OrchestratorAction =>
    ({ id, cursor, type: "cancel_task", status: "applied", payloadHash: "h", payload: "{}", tasks: [{ id: "t7", title: "Old", state: "RUNNING" }], messageId: "m2", createdAt: at, ...over });

  it("frames only the action that waits for a decision; a refused one is a plain section", async () => {
    server.use(
      http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [{ id: "m2", cursor: 2, role: "assistant", text: "Done.", createdAt: at }] })),
      http.get("/api/projects/p1/orchestrator/actions", () => json({ nextBefore: 0, actions: [
        act("a1", 1, { status: "pending_confirmation", proposal: {} }), act("a2", 2, { status: "rejected", reason: "forbidden" }),
        act("a3", 3, { status: "dismissed" }),
      ] })),
    );
    await wrapped(<ProjectChat projectId="p1" userId="u1" />);
    const list = await screen.findByRole("list", { name: "Actions of the orchestrator" });
    const [waits, refused, dismissed] = list.querySelectorAll<HTMLElement>(":scope > li");
    expect(waits).toHaveAttribute("data-decides");
    expect(refused).not.toHaveAttribute("data-decides");
    // A neutral state is words, not a badge; a refusal keeps its tone.
    expect(within(dismissed!).getByText("Dismissed").closest(".badge")).toBeNull();
    expect(within(refused!).getByText("Refused").closest(".badge")).not.toBeNull();
    const sheet = "features/projectChat/projectChat.css";
    expect(rules(sheet, /^\.action-card$/)).not.toContain("border:");
    expect(rules(sheet, /\.action-card\[data-decides\]/)).toContain("border: 1px solid var(--border)");
    expect(rules(sheet, /\.action-candidate \+ \.action-candidate/)).toBe("");
  });

  const msg = (over: object) => ({ id: "m1", role: "user", author: "u1", planRevision: 1, text: "Why?", status: "ANSWERED", createdAt: at, updatedAt: at, ...over });
  const thread = (messages: object[]) => ({ messages, limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
    canWrite: true, inFlight: false, used: 1, hasSession: true });

  it("puts no card inside a card in the plan discussion", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/tasks/t1/discussion", () => json(thread([
        msg({ id: "s1", role: "system", notice: "revision_created", revision: 1 }),
        msg({ id: "s2", role: "system", notice: "conflict_resolved", details: { count: "1", files: "a.go", pr: "7" } }),
      ]))),
    );
    const { container } = await wrapped(<DiscussionPanel taskId="t1" currentRevision={2} />);
    await screen.findByRole("article", { name: "Version 1" });
    expect(container.querySelector(".card")).toBeNull();
    expect(container.querySelector(".card-section")).toBeNull();
  });

  it("says that a failed question failed, also one that goes on a turn without a reason or a retry", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/tasks/t1/discussion", () => json({ ...thread([
      msg({ id: "f1", status: "FAILED" }), msg({ id: "f2", status: "FAILED", text: "Again?", createdAt: "2026-12-15T10:01:00Z" }),
    ]), canWrite: false })));
    await wrapped(<DiscussionPanel taskId="t1" currentRevision={1} />);
    await screen.findByText("Again?");
    expect(screen.getAllByText("No answer")).toHaveLength(2);
  });

  it("says in a line that wraps, not in the composer's one-line hint, that a changed plan needs approval", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/tasks/t1/discussion", () => json(thread([]))));
    await wrapped(<DiscussionPanel taskId="t1" currentRevision={1} />);
    expect((await screen.findByText("A changed plan needs approval again.")).closest(".composer-hint")).toBeNull();
  });

  it("keeps a message on its way noticeable by its words and spinner, without a frame", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/tasks/t1/discussion", () => json({ ...thread([msg({ status: "DELIVERED" })]), inFlight: true })));
    const { container } = await wrapped(<DiscussionPanel taskId="t1" currentRevision={1} />);
    await screen.findByRole("log");
    const state = await waitFor(() => {
      const found = container.querySelector<HTMLElement>(".discussion-status.status-DELIVERED");
      expect(found).not.toBeNull();
      return found!;
    });
    expect(state.querySelector(".spinner")).not.toBeNull();
    expect(state.closest(".badge")).toBeNull();
    const open = rules("features/planDiscussion/planDiscussion.css", /\.discussion-status\.status-(PENDING|DELIVERED)/);
    expect(open).toContain("color: var(--text)");
    expect(open).not.toContain("border");
  });
});

describe("KIN-679 criterion 3: heads, counters and run states only when there is something to say", () => {
  it("counts neither the plan messages nor the characters while there is plenty of both", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/tasks/t1/discussion", () => json({
      messages: [], limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 }, canWrite: true, inFlight: false, used: 1, hasSession: true })));
    await wrapped(<DiscussionPanel taskId="t1" currentRevision={1} />);
    await screen.findByRole("textbox");
    expect(screen.queryByText(/messages used/)).toBeNull();
    expect(screen.queryByText("0 / 4000")).toBeNull();
  });

  const card = (over: Partial<ReviewCardData>): ReviewCardData => ({
    approvalId: "a", fingerprint: "f", planRevision: 1, planHash: "h", risk: "L1", canDecide: true, ci: "passed",
    pulls: [{ repository: "acme/api", branch: "x", base: "dev", number: 7, files: [], filesTotal: 0, ci: "passed", merged: false }],
    reviewer: { verdict: "approve", findings: 0 }, reworkRound: 0, reworkLimit: 3, ...over } as ReviewCardData);
  const none = () => Promise.resolve({});

  it.each([["passed", "CI passed", false], ["failed", "CI failed", true]] as const)("badges the merge's CI only when it asks for the person: %s", async (ci, words, badge) => {
    await wrapped(<ReviewCard card={card({ ci })} onMerge={none} onRework={none} />);
    expect(!!screen.getByText(words).closest(".badge")).toBe(badge);
    expect(screen.getByText("Reviewer approves").closest(".badge")).toBeNull();
  });
});
