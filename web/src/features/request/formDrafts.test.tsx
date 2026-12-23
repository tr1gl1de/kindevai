// KIN-609: what was typed into a card's comment and editor, "Interrupt", an approval's comment, the rework of a merge and the
// agent's question survives a reload, is bound to its exact thing, and is never sent by itself.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { AgentDecision, AgentDecisions, ApprovalDetail, IssueComment, IssueDetail, TaskDetail, TaskState } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { fill, renderApp } from "../../test/render";
import { issueFixture, settingsFixture } from "../tracker/issue/fixtures";
import { kept, TAIL } from "./forget";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const at = "2026-12-20T10:00:00Z";
/** A reload: the page goes, with what it held in memory; what is on the device stays. */
const reload = (view: { unmount: () => void }) => {
  view.unmount();
  kept.clear();
};
const stored = () => Object.keys(localStorage).filter((k) => k.startsWith(TAIL)).map((k) => (JSON.parse(localStorage.getItem(k)!) as { value: { text: string } }).value.text);

function card(comments: IssueComment[] = []) {
  let issue = issueFixture({ description: "old words" });
  const list = [...comments];
  const writes: unknown[] = [];
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects/p1/tracker", () => json(settingsFixture())),
    http.get("/api/projects/p1/labels", () => json([])),
    http.get("/api/projects/p1/members", () => json([])),
    http.get("/api/projects/p1/board", () => json({ projectId: "p1", provider: "local", version: 1, columns: [], issues: [], labels: [], doneTruncated: false })),
    http.get("/api/issues/DEMO-5", () => json(issue)),
    http.get("/api/issues/DEMO-5/attachments", () => json({ attachments: [], canUpload: true, limits: { maxFileBytes: 1024, maxCardBytes: 4096, maxCardFiles: 10 } })),
    http.get("/api/issues/DEMO-5/comments", () => json(list)),
    http.get("/api/issues/DEMO-5/history", () => json([])),
    http.get("/api/issues/DEMO-5/runs", () => json([])),
    http.get("/api/blockers", () => json({ generatedAt: at, blockers: [], truncated: false, summary: { total: 0, mine: 0, byKind: {}, byWho: {} } })),
    http.patch("/api/issues/DEMO-5", async ({ request }) => {
      writes.push(await request.json());
      return json(issue);
    }),
    http.post("/api/issues/DEMO-5/comments", async ({ request }) => {
      writes.push(await request.json());
      return json({ id: "m9", authorKind: "user", authorId: owner.id, body: "x", createdAt: at, deleted: false }, 201);
    }),
  );
  return { writes, change: (c: Partial<IssueDetail>) => (issue = { ...issue, ...c, version: issue.version + 1 }), comments: list };
}
const openCard = async () => {
  const view = await renderApp("/issues/demo-5");
  await screen.findByRole("heading", { level: 1, name: "DEMO-5 Show refund status" });
  return view;
};

describe("a card's comment (KIN-609)", () => {
  it("survives a reload, is not sent by itself, and goes once sent", async () => {
    const { writes } = card();
    const user = userEvent.setup();
    const first = await openCard();
    await fill(user, await screen.findByRole("textbox", { name: "Add a comment" }), "half a thought");
    reload(first);
    await openCard();
    const box = await screen.findByRole("textbox", { name: "Add a comment" });
    expect(box).toHaveValue("half a thought");
    expect(screen.getByText("Draft restored")).toBeInTheDocument();
    expect(writes).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Comment" }));
    await waitFor(() => expect(box).toHaveValue(""));
    expect(stored()).toEqual([]);
  });

  const mine: IssueComment = { id: "m1", authorKind: "user", authorId: owner.id, authorName: owner.login, body: "first", createdAt: at, deleted: false };

  it("being edited opens again with the words, and shows a newer text before it is overwritten", async () => {
    const { comments } = card([mine]);
    const user = userEvent.setup();
    const first = await openCard();
    await user.click(await screen.findByRole("button", { name: `Actions for the comment by ${owner.login}` }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    await user.clear(screen.getByRole("textbox", { name: "Edit your comment" }));
    await fill(user, screen.getByRole("textbox", { name: "Edit your comment" }), "second");
    reload(first);
    const second = await openCard();
    expect(await screen.findByRole("textbox", { name: "Edit your comment" })).toHaveValue("second");
    reload(second);
    comments[0] = { ...mine, body: "changed elsewhere", editedAt: at };
    await openCard();
    expect(await screen.findByRole("textbox", { name: "Edit your comment" })).toHaveValue("second");
    expect(screen.getByRole("alert")).toHaveTextContent("changed elsewhere");
  });

  it("whose comment was deleted meanwhile is offered for copying, not sent", async () => {
    const { comments, writes } = card([mine]);
    const user = userEvent.setup();
    const first = await openCard();
    await user.click(await screen.findByRole("button", { name: `Actions for the comment by ${owner.login}` }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    await user.clear(screen.getByRole("textbox", { name: "Edit your comment" }));
    await fill(user, screen.getByRole("textbox", { name: "Edit your comment" }), "second");
    reload(first);
    comments[0] = { ...mine, body: "", deleted: true };
    await openCard();
    const left = await screen.findByRole("region", { name: "Unsent text" });
    expect(left).toHaveTextContent("second");
    await user.click(within(left).getByRole("button", { name: "Delete draft" }));
    expect(screen.queryByRole("region", { name: "Unsent text" })).not.toBeInTheDocument();
    expect(stored()).toEqual([]);
    expect(writes).toEqual([]);
  });
});

describe("a card's editor (KIN-609)", () => {
  const edit = async (user: ReturnType<typeof userEvent.setup>, text: string) => {
    await user.click(await screen.findByRole("button", { name: "Edit title and description" }));
    await user.clear(screen.getByRole("textbox", { name: "Description" }));
    await fill(user, screen.getByRole("textbox", { name: "Description" }), text);
  };

  it("opens again with the typed description, the rest as the card has it now", async () => {
    const { change, writes } = card();
    const user = userEvent.setup();
    const first = await openCard();
    await edit(user, "my words");
    reload(first);
    change({ title: "Renamed meanwhile" });
    await renderApp("/issues/demo-5");
    expect(await screen.findByRole("textbox", { name: "Description" })).toHaveValue("my words");
    expect(screen.getByRole("textbox", { name: "Title" })).toHaveValue("Renamed meanwhile");
    expect(screen.queryByText("The card changed while you were editing")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes).toEqual([{ description: "my words", version: 5 }]));
  });

  it("does not overwrite a newer description: the conflict is shown as today", async () => {
    const { change, writes } = card();
    const user = userEvent.setup();
    const first = await openCard();
    await edit(user, "my words");
    reload(first);
    change({ description: "their words" });
    await openCard();
    expect(await screen.findByRole("textbox", { name: "Their description" })).toHaveValue("their words");
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(writes).toEqual([]);
  });

  it("forgets the words on Cancel, and leaves the page without asking", async () => {
    card();
    const user = userEvent.setup();
    const first = await openCard();
    await edit(user, "my words");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(stored()).toEqual([]);
    reload(first);
    await openCard();
    expect(screen.queryByRole("textbox", { name: "Description" })).not.toBeInTheDocument();
  });
});

const detail = (state: TaskState): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", state, planRevision: 1, createdAt: at, updatedAt: at },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
});

function task(d: () => TaskDetail, decisions?: () => AgentDecisions) {
  const writes: unknown[] = [];
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: at }])),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1", () => json(d())),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
    http.post("/api/tasks/t1/interrupt", async ({ request }) => {
      writes.push(await request.json());
      return json({ note: { id: "n1" }, status: "stopping", steps: [] }, 202);
    }),
    ...(decisions ? [http.get("/api/tasks/t1/decisions", () => json(decisions()))] : []),
  );
  return writes;
}

describe("the message of Interrupt (KIN-609)", () => {
  const openDialog = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(await screen.findByRole("button", { name: "Interrupt" }));
    return screen.findByRole("alertdialog", { name: "Interrupt the agent" });
  };

  it("survives the closed dialog and a reload, and goes once sent", async () => {
    const writes = task(() => detail("RUNNING"));
    const user = userEvent.setup();
    const first = await renderApp("/tasks/t1");
    let dialog = await openDialog(user);
    await fill(user, within(dialog).getByLabelText("Your message to the agent"), "Use OAuth");
    await user.click(within(dialog).getByRole("button", { name: "Do not interrupt" }));
    reload(first);
    await renderApp("/tasks/t1");
    dialog = await openDialog(user);
    expect(within(dialog).getByLabelText("Your message to the agent")).toHaveValue("Use OAuth");
    expect(writes).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Send and interrupt" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(stored()).toEqual([]);
  });

  it("is offered for copying once the task cannot be interrupted any more", async () => {
    let state: TaskState = "RUNNING";
    task(() => detail(state));
    const user = userEvent.setup();
    const first = await renderApp("/tasks/t1");
    await fill(user, within(await openDialog(user)).getByLabelText("Your message to the agent"), "too late");
    reload(first);
    state = "COMPLETED";
    await renderApp("/tasks/t1");
    expect(await screen.findByRole("region", { name: "Unsent text" })).toHaveTextContent("too late");
    expect(screen.queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
  });
});

const approval = (over: Partial<ApprovalDetail["approval"]> = {}): ApprovalDetail => ({
  approval: {
    id: "a2", taskId: "t1", taskTitle: "Add login", projectId: "p1", projectName: "Alpha", scope: "execute", reason: "plan", planRevision: 2,
    planHash: "h".repeat(64), risk: "L2", findings: [], paths: [], state: "pending", requestedAt: at, decidedAt: null, ...over,
  },
  task: { id: "t1", projectId: "p1", title: "Add login", state: "AWAITING_APPROVAL", planRevision: 2 } as ApprovalDetail["task"],
  revision: { number: 2, hash: "h".repeat(64), status: "DRAFT", plan: { summary: "Do it", steps: [], risk: "L2", tests: [], contracts: [], migrations: [], docs: [] }, createdAt: at } as unknown as ApprovalDetail["revision"],
  previous: null, changes: [], related: [], canDecide: true,
});

describe("the comment of an approval (KIN-609)", () => {
  const serve = (d: () => ApprovalDetail) => {
    const writes: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/approvals/:id", () => json(d())),
      http.get("/api/tasks/t1", () => json(detail("AWAITING_APPROVAL"))),
      http.get("/api/tasks/t1/discussion", () => json({ messages: [], canWrite: false, inFlight: false, used: 0, hasSession: false, drafts: [],
        limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 10, answerTimeoutSec: 600 } })),
      http.post("/api/approvals/:id/:what", async ({ request }) => {
        writes.push(await request.json());
        return json(d().approval);
      }),
    );
    return writes;
  };

  it("survives a reload without deciding anything, for its own request only", async () => {
    let d = approval();
    const writes = serve(() => d);
    const user = userEvent.setup();
    const first = await renderApp("/approvals/a2");
    await fill(user, await screen.findByLabelText("Comment"), "why this file?");
    reload(first);
    const second = await renderApp("/approvals/a2");
    expect(await screen.findByLabelText("Comment")).toHaveValue("why this file?");
    expect(screen.getByText("Draft restored")).toBeInTheDocument();
    expect(writes).toEqual([]);
    reload(second);
    d = approval({ id: "a3" });
    await renderApp("/approvals/a3");
    expect(await screen.findByLabelText("Comment")).toHaveValue("");
  });

  it("is offered for copying once the request was decided elsewhere", async () => {
    let d = approval();
    const writes = serve(() => d);
    const user = userEvent.setup();
    const first = await renderApp("/approvals/a2");
    await fill(user, await screen.findByLabelText("Comment"), "my remark");
    reload(first);
    d = approval({ state: "approved", decidedAt: at, approver: "user:u9" });
    await renderApp("/approvals/a2");
    expect(await screen.findByRole("region", { name: "Unsent text" })).toHaveTextContent("my remark");
    expect(screen.queryByLabelText("Comment")).not.toBeInTheDocument();
    expect(writes).toEqual([]);
  });
});

describe("the agent's question (KIN-609)", () => {
  const question = (over: Partial<AgentDecision> = {}): AgentDecision => ({
    id: "d1", stepId: "s1", stepKey: "api", fence: 2, kind: "choice", question: "Which path?", options: [{ id: "copy", label: "Copy" }],
    state: "open", createdAt: at, expiresAt: "2026-12-30T10:00:00Z", ...over,
  });
  const words = () => screen.findByRole("textbox", { name: "Or answer in your own words" });

  it("keeps the words over a reload, and shows them after it closed elsewhere", async () => {
    let list = [question()];
    task(() => detail("RUNNING"), () => ({ canAnswer: true, decisions: list }));
    const user = userEvent.setup();
    const first = await renderApp("/tasks/t1");
    await fill(user, await words(), "neither, rebuild");
    reload(first);
    const second = await renderApp("/tasks/t1");
    expect(await words()).toHaveValue("neither, rebuild");
    reload(second);
    list = [question({ state: "cancelled", closedAt: at })];
    await renderApp("/tasks/t1");
    expect(await screen.findByText("neither, rebuild")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Delete draft" }));
    await waitFor(() => expect(screen.queryByText("neither, rebuild")).not.toBeInTheDocument());
    expect(stored()).toEqual([]);
  });

  it("drops the words once the reader answered", async () => {
    let list = [question()];
    task(() => detail("RUNNING"), () => ({ canAnswer: true, decisions: list }));
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", () => {
      list = [question({ state: "answered", answerText: "rebuild", answeredBy: owner.id, closedAt: at })];
      return HttpResponse.json(list[0]);
    }));
    const user = userEvent.setup();
    await renderApp("/tasks/t1");
    await fill(user, await words(), "rebuild");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(stored()).toEqual([]));
  });
});
