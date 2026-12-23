// KIN-435: everything said and done about a task, in one time order. Pure: what the sources hold goes in, the lines come
// out; how a line looks is lines.tsx. The histories stay where they are on the server; here they are only read together.
import type { AgentDecision, Approval, DiscussionMessage, PullRequest, Step, TaskChatMessage, TaskDetail } from "../../api/types";
import type { EarlierSource } from "./earlier";
import type { AgentNote } from "./notesApi";

/** The step key of a question asked in the plan discussion (not a step of the execution). */
export const PLANNER_KEY = "planner";
/** How the server words the message that carries an answer to the planner (planningAnswerText). */
const ANSWER = "Answer to your question";
/** The answer and its message are written in one transaction. */
const SAME_MS = 5000;

type Line =
  | { kind: "question"; m: TaskChatMessage }
  | { kind: "answer"; m: TaskChatMessage; to?: TaskChatMessage }
  /** The planner's words, a person's message about the plan (`answers`: it is their answer to the planner's question). */
  | { kind: "plan"; m: DiscussionMessage; answers?: AgentDecision }
  /** What the platform did about the plan or the merge. */
  | { kind: "news"; m: DiscussionMessage }
  | { kind: "note"; n: AgentNote }
  | { kind: "decision"; d: AgentDecision }
  | { kind: "step"; s: Step; failed: boolean }
  | { kind: "merged"; pr: PullRequest }
  /** Something on the page waits for a person: the plan's approval or the merge. */
  | { kind: "waits"; what: "plan" | "merge"; revision: number };

export type FeedLine = Line & { key: string; ms: number };

export interface FeedSources {
  detail: TaskDetail;
  chat?: { messages: TaskChatMessage[]; earlier?: boolean; review?: unknown };
  plan?: { messages: DiscussionMessage[]; earlier?: boolean };
  notes?: AgentNote[];
  decisions?: AgentDecision[];
  approvals?: Approval[];
}

export interface Feed {
  /** What was said and done, in time order. */
  lines: FeedLine[];
  /** What waits for a person now: under all that happened, however old it is. */
  waiting: FeedLine[];
  /** Older messages exist: the histories to read further back, whose beginning is where the feed starts now. */
  earlier: EarlierSource[];
}

const at = (iso: string | null | undefined) => (iso && Date.parse(iso)) || 0;

/**
 * One time order; lines of one moment keep the order of the sources below, and of the source itself. A history that was not
 * read to its beginning cuts the others where it starts: nothing is shown above a gap that nobody can see.
 */
export function mergeFeed({ detail, chat, plan, notes, decisions, approvals }: FeedSources): Feed {
  const all: FeedLine[] = [];
  const seen = new Set<string>();
  const add = (key: string, ms: number, line: Line) => {
    if (seen.has(key)) return;
    seen.add(key);
    all.push({ ...line, key, ms });
  };

  const asked = new Map((chat?.messages ?? []).map((m) => [m.id, m]));
  for (const m of chat?.messages ?? []) {
    add(`chat-${m.id}`, at(m.createdAt), m.role === "user" ? { kind: "question", m } : { kind: "answer", m, to: asked.get(m.replyTo ?? "") });
  }

  const answers = answersByMessage(plan?.messages ?? [], decisions ?? []);
  const told = new Set([...answers.values()].map((d) => d.id));
  for (const m of plan?.messages ?? []) {
    add(`plan-${m.id}`, at(m.createdAt), m.role === "system" ? { kind: "news", m } : { kind: "plan", m, answers: answers.get(m.id) });
  }
  for (const n of notes ?? []) add(`note-${n.id}`, at(n.createdAt), { kind: "note", n });
  // An open one stands where it was asked; a closed one where it closed. An answer that is a message already is that message.
  for (const d of [...(decisions ?? [])].reverse()) {
    if (!told.has(d.id)) add(`decision-${d.id}`, at(d.state === "open" ? d.createdAt : (d.closedAt ?? d.createdAt)), { kind: "decision", d });
  }
  for (const s of detail.execution?.steps ?? []) {
    const last = s.attempts.at(-1);
    const done = [...s.attempts].reverse().find((a) => a.state === "SUCCEEDED" && a.role !== "reviewer" && a.role !== "publisher");
    if (s.state === "FAILED" && last) add(`step-${s.id}`, at(last.finishedAt ?? last.startedAt), { kind: "step", s, failed: true });
    else if (s.report && done) add(`step-${s.id}`, at(done.finishedAt ?? done.startedAt), { kind: "step", s, failed: false });
  }
  // GitHub's own merge is told by the platform's message, with who did it.
  const saidMerged = new Set((plan?.messages ?? []).filter((m) => m.notice?.startsWith("merged_")).map((m) => `${m.details?.repository}#${m.details?.pullRequest}`));
  for (const pr of detail.pullRequests ?? []) {
    if (pr.current === false || pr.merge !== "merged" || saidMerged.has(`${pr.repository}#${pr.number}`)) continue;
    add(`merged-${pr.repository}#${pr.number}`, at(pr.updatedAt), { kind: "merged", pr });
  }
  const pending = (approvals ?? []).filter((a) => a.state === "pending");
  const waitsPlan = pending.find((a) => a.scope === "execute");
  if (waitsPlan && detail.task.state === "AWAITING_APPROVAL") {
    add(`waits-${waitsPlan.id}`, at(waitsPlan.requestedAt), { kind: "waits", what: "plan", revision: waitsPlan.planRevision });
  }
  if (chat?.review && detail.task.state === "VERIFYING") { // a merge decided elsewhere no longer waits
    const a = pending.find((x) => x.scope === "integrate_dev");
    add("waits-merge", at(a?.requestedAt ?? detail.task.updatedAt), { kind: "waits", what: "merge", revision: detail.task.planRevision });
  }

  // Array.prototype.sort is stable: one moment keeps the order above.
  all.sort((a, b) => a.ms - b.ms);
  const waiting = all.filter(isOpen);
  const lines = all.filter((l) => !isOpen(l));
  const starts = [["chat", chat] as const, ["plan", plan] as const]
    .flatMap(([source, s]) => (s?.earlier && s.messages[0] ? [{ source, from: Math.min(...s.messages.map((m) => at(m.createdAt))) }] : []));
  if (starts.length === 0) return { lines, waiting, earlier: [] };
  const from = Math.max(...starts.map((s) => s.from));
  return { lines: lines.filter((l) => l.ms >= from), waiting, earlier: starts.filter((s) => s.from === from).map((s) => s.source) };
}

const isOpen = (l: FeedLine) => l.kind === "waits" || (l.kind === "decision" && l.d.state === "open");

/**
 * The person's answer to the planner is stored twice: on the question and as their next message in the plan discussion. By
 * who and when: the message has no id of the question.
 */
function answersByMessage(messages: DiscussionMessage[], decisions: AgentDecision[]): Map<string, AgentDecision> {
  const out = new Map<string, AgentDecision>();
  const free = messages.filter((m) => m.role === "user" && m.text.startsWith(ANSWER));
  for (const d of decisions) {
    if (d.stepKey !== PLANNER_KEY || d.state !== "answered") continue;
    const away = (m: DiscussionMessage) => Math.abs(at(m.createdAt) - at(d.closedAt));
    const m = free.filter((x) => !out.has(x.id) && x.author === d.answeredBy && away(x) < SAME_MS).sort((x, y) => away(x) - away(y))[0];
    if (m) out.set(m.id, d);
  }
  return out;
}
