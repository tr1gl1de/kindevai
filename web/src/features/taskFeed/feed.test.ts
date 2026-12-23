import { describe, expect, it } from "vitest";
import type { AgentDecision, Approval, DiscussionMessage, PullRequest, Step, TaskChatMessage, TaskDetail } from "../../api/types";
import type { AgentNote } from "./notesApi";
import { mergeFeed } from "./feed";

const T = (minute: number, second = 0) => `2026-12-23T10:${String(minute).padStart(2, "0")}:${String(second).padStart(2, "0")}Z`;
const detail = (over: Partial<TaskDetail> = {}) => ({ task: { id: "t1", state: "RUNNING", planRevision: 1, updatedAt: T(59) }, pullRequests: [], execution: null, ...over }) as unknown as TaskDetail;
const q = (id: string, createdAt: string) => ({ id, role: "user", author: "u1", text: id, createdAt }) as TaskChatMessage;
const a = (id: string, replyTo: string, createdAt: string) => ({ id, role: "assistant", author: "a", text: id, replyTo, createdAt }) as TaskChatMessage;
const m = (id: string, createdAt: string, over: Partial<DiscussionMessage> = {}) => ({ id, role: "user", author: "u1", text: id, status: "ANSWERED", planRevision: 1, createdAt, updatedAt: createdAt, ...over }) as DiscussionMessage;
const note = (id: string, createdAt: string) => ({ id, author: "u1", text: id, createdAt, read: null }) as AgentNote;
const decision = (id: string, over: Partial<AgentDecision> = {}) => ({ id, stepId: "s1", stepKey: "api", fence: 1, kind: "choice", question: id, options: [], state: "open", createdAt: T(5), expiresAt: T(50), ...over }) as AgentDecision;
const step = (id: string, over: Partial<Step> = {}) => ({ id, key: id, title: id, state: "SUCCEEDED", report: "Done.", attempts: [{ number: 1, state: "SUCCEEDED", role: "implementer", startedAt: T(6), finishedAt: T(8) }], ...over }) as unknown as Step;
const run = (steps: Step[]) => ({ id: "e1", steps }) as unknown as TaskDetail["execution"];
const keys = (s: Parameters<typeof mergeFeed>[0]) => mergeFeed(s).lines.map((l) => l.key);
const waits = (s: Parameters<typeof mergeFeed>[0]) => mergeFeed(s).waiting;

describe("mergeFeed (KIN-435)", () => {
  it("puts the former chats, the decisions, the steps and the merge in one time order", () => {
    expect(keys({
      detail: detail({ execution: run([step("s1")]), pullRequests: [{ repository: "acme/api", number: 7, merge: "merged", updatedAt: T(20) } as PullRequest] }),
      chat: { messages: [q("q1", T(9)), a("a1", "q1", T(10))] },
      plan: { messages: [m("m1", T(1)), m("m2", T(2), { role: "assistant" }), m("m3", T(3), { role: "system", notice: "revision_created", revision: 2 })] },
      notes: [note("n1", T(7))],
      decisions: [decision("d2", { state: "answered", closedAt: T(12) }), decision("d1", { state: "expired", closedAt: T(5) })],
    })).toEqual(["plan-m1", "plan-m2", "plan-m3", "decision-d1", "note-n1", "step-s1", "chat-q1", "chat-a1", "decision-d2", "merged-acme/api#7"]);
  });

  it("keeps one order for lines of one moment, whatever order the reads come in", () => {
    const s = { detail: detail(), chat: { messages: [q("q1", T(1)), a("a1", "q1", T(1))] }, plan: { messages: [m("m1", T(1)), m("m2", T(1))] }, notes: [note("n1", T(1))] };
    expect(keys(s)).toEqual(["chat-q1", "chat-a1", "plan-m1", "plan-m2", "note-n1"]);
    expect(keys({ notes: s.notes, plan: s.plan, chat: s.chat, detail: s.detail })).toEqual(keys(s));
  });

  it("shows nothing twice: a repeated id, an answer that is a message too, a merge GitHub's message tells", () => {
    const answered = decision("d1", { stepKey: "planner", state: "answered", answeredBy: "u1", closedAt: T(4) });
    const feed = mergeFeed({
      detail: detail({ pullRequests: [{ repository: "acme/api", number: 7, merge: "merged", updatedAt: T(20) } as PullRequest] }),
      chat: { messages: [q("q1", T(1)), q("q1", T(1))] },
      plan: { messages: [m("m1", T(4), { text: 'Answer to your question: I choose "a" (A).' }), m("m2", T(20), { role: "system", notice: "merged_on_github", details: { repository: "acme/api", pullRequest: "7" } })] },
      decisions: [answered],
    });
    expect(feed.lines.map((l) => l.key)).toEqual(["chat-q1", "plan-m1", "plan-m2"]);
    expect(feed.lines[1]).toMatchObject({ kind: "plan", answers: { id: "d1" } });
  });

  it("does not take another person's words, or a much later message, for the answer to a question", () => {
    const d = decision("d1", { stepKey: "planner", state: "answered", answeredBy: "u2", closedAt: T(4) });
    expect(keys({ detail: detail(), plan: { messages: [m("m1", T(4), { text: "Answer to your question: x" })] }, decisions: [d] })).toEqual(["plan-m1", "decision-d1"]);
    expect(keys({ detail: detail(), plan: { messages: [m("m1", T(9), { author: "u2", text: "Answer to your question: x" })] }, decisions: [d] })).toEqual(["decision-d1", "plan-m1"]);
  });

  it("starts where the shortest history starts while older messages exist, and never hides what waits", () => {
    const s = {
      detail: detail(), notes: [note("n1", T(1))], decisions: [decision("d1", { createdAt: T(2) })],
      plan: { messages: [m("m1", T(3))] }, chat: { messages: [q("q1", T(10))], earlier: true },
    };
    expect(mergeFeed(s)).toMatchObject({ earlier: ["chat"], waiting: [{ key: "decision-d1" }] });
    expect(keys(s)).toEqual(["chat-q1"]);
    expect(keys({ ...s, chat: { ...s.chat, earlier: false } })).toEqual(["note-n1", "plan-m1", "chat-q1"]);
    // The one that starts later is read further back; however long it is, nothing is shown above its hole.
    const long = Array.from({ length: 1200 }, (_, i) => q(`q${i}`, T(10)));
    expect(mergeFeed({ ...s, plan: { ...s.plan, earlier: true }, chat: { messages: long, earlier: true } })).toMatchObject({ earlier: ["chat"], lines: { 0: { key: "chat-q0" } } });
  });

  it("names what waits on the page, a failed step, and leaves out steps that said nothing", () => {
    const approvals = [{ id: "p1", scope: "execute", state: "pending", planRevision: 2, requestedAt: T(4) }] as Approval[];
    expect(mergeFeed({ detail: detail({ task: { ...detail().task, state: "AWAITING_APPROVAL" } }), approvals }).waiting).toMatchObject([{ kind: "waits", what: "plan", revision: 2 }]);
    const verifying = { ...detail().task, state: "VERIFYING" } as TaskDetail["task"];
    expect(waits({ detail: detail({ task: verifying }), chat: { messages: [], review: {} }, approvals: [] })).toMatchObject([{ kind: "waits", what: "merge" }]);
    expect(waits({ detail: detail(), chat: { messages: [], review: {} }, approvals: [] })).toEqual([]); // decided elsewhere: the read is older than the task
    const failed = step("s2", { state: "FAILED", report: "", attempts: [{ number: 1, state: "FAILED", startedAt: T(6), finishedAt: T(9) }] as Step["attempts"] });
    expect(mergeFeed({ detail: detail({ execution: run([failed, step("s3", { report: "" })]) }) }).lines).toMatchObject([{ kind: "step", failed: true }]);
  });

  it("shows what there is when a source could not be read", () => {
    expect(keys({ detail: detail(), notes: [note("n1", T(1))] })).toEqual(["note-n1"]);
  });
});
