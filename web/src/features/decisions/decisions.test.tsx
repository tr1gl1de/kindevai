// KIN-481: the agent's decision requests in the task's right panel — answer, step-up, closed elsewhere, live states.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentDecision, AgentDecisions, Step, TaskDetail } from "../../api/types";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { json, owner, server } from "../../test/msw";
import { stubViewport } from "../../test/viewport";
import { DECISIONS_POLL_MS, SAY_MS } from "./api";

/** The polite status of the requests: what a screen reader was last told. */
const told = () => [...document.querySelectorAll("output.visually-hidden")].map((o) => o.textContent ?? "").join(" ").trim();

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const step: Step = {
  id: "s1", key: "api", title: "Billing API", repository: "acme/api", dependsOn: [], state: "WAITING", waitReason: "decision", fence: 2,
  agentTime: { ms: 0, status: "complete" }, report: "",
  attempts: [{ number: 1, runnerId: "r1", fence: 2, state: "SUCCEEDED", startedAt: "2026-12-15T10:00:00Z", finishedAt: "2026-12-15T10:05:00Z",
    agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "complete", workMs: 0, role: "implementer" }],
};
const detail: TaskDetail = {
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: null, planning: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  execution: { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: "2026-12-15T10:00:00Z", finishedAt: null, steps: [step],
    agentTime: { ms: 0, status: "complete" }, summary: "" },
  time: { agentMs: 0, agentStatus: "complete", calendarMs: 0, running: true, started: true },
} as TaskDetail;

const decision = (over: Partial<AgentDecision> = {}): AgentDecision => ({
  id: "d1", stepId: "s1", stepKey: "api", fence: 2, kind: "choice", question: "Which migration path?",
  options: [{ id: "copy", label: "Copy to a new table", detail: "Slower, no lock." }, { id: "alter", label: "Alter in place" }],
  recommended: "copy", state: "open", createdAt: "2026-12-15T10:05:00Z", expiresAt: "2026-12-18T10:05:00Z", ...over,
});

function serve(list: AgentDecisions) {
  sessionStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(detail)),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: false, maxMessageChars: 1000 })),
    http.get("/api/tasks/t1/decisions", () => json(list)),
  );
}

const panel = async () => {
  await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
  return screen.findByRole("region", { name: "Talk with the agent" });
};

describe("agent decision requests in the right panel (KIN-481)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("shows the open question as text with its options; a press sends the answer and the card says who answered", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision({ question: "<b>Which</b> migration path?" })] };
    serve(list);
    const answers: unknown[] = [];
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", async ({ request }) => {
      answers.push(await request.json());
      list.decisions = [decision({ state: "answered", answer: "alter", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" })];
      list.canAnswer = false;
      return json(list.decisions[0]);
    }));
    const { container } = await renderApp("/tasks/t1");
    const talk = await panel();
    const card = await within(talk).findByRole("region", { name: "The agent asks you to choose" });
    expect(within(card).getByText("<b>Which</b> migration path?")).toBeInTheDocument();
    expect(within(card).getByText("Step “Billing API”")).toBeInTheDocument();
    expect(within(card).getByText(/Waits for your answer until/)).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Copy to a new table Recommended" })).not.toHaveFocus();
    await expectAccessible(container);
    await userEvent.click(within(card).getByRole("button", { name: "Alter in place" }));
    await waitFor(() => expect(answers).toEqual([{ option: "alter" }]));
    await waitFor(() => expect(within(card).queryByRole("button")).toBeNull());
    expect(within(card).getByText("Answered")).toBeInTheDocument();
    expect(within(card).getByText(/You answered/)).toBeInTheDocument();
    expect(within(card).getByRole("listitem", { name: "Alter in place" })).toHaveTextContent("Chosen");
  });

  it("sends the owner's own words as `text`; the closed card shows them as text", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    const answers: unknown[] = [];
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", async ({ request }) => {
      answers.push(await request.json());
      list.decisions = [decision({ state: "answered", answerText: "<b>Neither</b>", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" })];
      list.canAnswer = false;
      return json(list.decisions[0]);
    }));
    await renderApp("/tasks/t1");
    const card = await within(await panel()).findByRole("region", { name: "The agent asks you to choose" });
    await userEvent.type(within(card).getByRole("textbox", { name: "Or answer in your own words" }), "<b>Neither</b>");
    await userEvent.click(within(card).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(answers).toEqual([{ text: "<b>Neither</b>" }]));
    await waitFor(() => expect(within(card).queryByRole("textbox")).toBeNull());
    expect(within(card).getByText("<b>Neither</b>")).toBeInTheDocument();
    expect(within(card).getByText(/You answered/)).toBeInTheDocument();
  });

  it("a confirmation: the platform's buttons in the reader's language, neither one pre-selected", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: true, decisions: [decision({ kind: "confirm", question: "Drop the table bills_old?", recommended: "deny",
      options: [{ id: "confirm", label: "Confirm" }, { id: "deny", label: "Deny" }] })] });
    await renderApp("/tasks/t1", "ru");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    const card = await screen.findByRole("region", { name: "Агент просит подтвердить" });
    const yes = within(card).getByRole("button", { name: "Подтвердить" });
    const no = within(card).getByRole("button", { name: "Отклонить Рекомендуется" });
    for (const b of [yes, no]) expect(b).not.toHaveFocus();
    expect(yes.className).toBe(no.className);
  });

  it("an answer on an L2 task asks who you are, then sends it again", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    let posts = 0;
    server.use(
      http.post("/api/tasks/t1/decisions/d1/answer", () => {
        if (++posts === 1) return json({ error: "step_up_required", message: "confirm", scope: "decision:d1.copy", tier: "sensitive", methods: ["password"] }, 403);
        list.decisions = [decision({ state: "answered", answer: "copy", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" })];
        return json(list.decisions[0]);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "decision:d1.copy", method: "password", expiresAt: "2026-12-15T10:10:00Z" })),
    );
    await renderApp("/tasks/t1");
    const talk = await panel();
    const user = userEvent.setup();
    await user.click(await within(talk).findByRole("button", { name: "Copy to a new table Recommended" }));
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/decision request/);
    await fill(user, within(stepUp).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(stepUp).getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(posts).toBe(2));
    expect(await within(talk).findByText("Answered")).toBeInTheDocument();
  });

  it("answered elsewhere meanwhile: says so and shows the request as it is now", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", () => {
      list.decisions = [decision({ state: "answered", answer: "copy", answeredBy: "u9", closedAt: "2026-12-15T10:06:00Z" })];
      list.canAnswer = false;
      return json({ error: "decision_closed", message: "closed" }, 409);
    }));
    await renderApp("/tasks/t1");
    const talk = await panel();
    await userEvent.click(await within(talk).findByRole("button", { name: "Alter in place" }));
    expect(await within(talk).findByRole("alert")).toHaveTextContent(/already closed/);
    expect(await within(talk).findByText(/A colleague answered/)).toBeInTheDocument();
    expect(within(talk).getByRole("listitem", { name: "Copy to a new table" })).toHaveTextContent("Chosen");
  });

  it("follows the request live: an answer given in Telegram is announced without a reload", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    await renderApp("/tasks/t1");
    const talk = await panel();
    await within(talk).findByRole("button", { name: "Alter in place" });
    list.decisions = [decision({ state: "answered", answer: "alter", answeredBy: "u9", closedAt: "2026-12-15T10:06:00Z" })];
    list.canAnswer = false;
    // The next read of the requests (every 5 s while one is open) brings the answer.
    await waitFor(() => expect(screen.getByText("Answered: Alter in place. The agent continues.")).toBeInTheDocument(), { timeout: DECISIONS_POLL_MS * 2 });
    expect(within(talk).queryByRole("button", { name: "Alter in place" })).toBeNull();
    expect(within(talk).getByText(/A colleague answered/)).toBeInTheDocument();
  });

  it("expired and cancelled requests say what happened and when; no buttons", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: false, decisions: [
      decision({ id: "d2", state: "cancelled", reason: "runner_lost", closedAt: "2026-12-15T11:00:00Z", createdAt: "2026-12-15T10:30:00Z" }),
      decision({ state: "expired", closedAt: "2026-12-18T10:05:00Z" }),
    ] });
    const { container } = await renderApp("/tasks/t1");
    const talk = await panel();
    expect(await within(talk).findByText("Expired")).toBeInTheDocument();
    expect(within(talk).getByText(/Nobody answered in time/)).toBeInTheDocument();
    expect(within(talk).getByText("Cancelled")).toBeInTheDocument();
    // A closed request speaks in the past.
    expect(within(talk).getAllByRole("region", { name: "The agent asked you to choose" })).toHaveLength(2);
    expect(within(talk).getByText(/the machine that kept the agent’s session went away/)).toBeInTheDocument();
    expect(within(talk).queryByRole("button", { name: /Copy to a new table/ })).toBeNull();
    await expectAccessible(container);
  });

  it("someone who may not answer reads the question and who may", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: false, decisions: [decision()] });
    await renderApp("/tasks/t1");
    const talk = await panel();
    expect(await within(talk).findByText(/an answer from someone who may work on this task/)).toBeInTheDocument();
    expect(within(talk).queryByRole("button", { name: /Copy to a new table/ })).toBeNull();
  });

  it("on a phone the talk screen carries the card", async () => {
    restore = stubViewport(390);
    serve({ canAnswer: true, decisions: [decision()] });
    const { container } = await renderApp("/tasks/t1/talk");
    expect(await screen.findByRole("button", { name: "Alter in place" }, { timeout: 15_000 })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("the classic task page shows the open request above its tabs, to answer there", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: true, decisions: [decision(), decision({ id: "d0", state: "expired", question: "An older question?" })] });
    sessionStorage.setItem("kindevai.shell", "classic");
    const { container } = await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    const card = await screen.findByRole("region", { name: "The agent asks you to choose" });
    expect(within(card).getByRole("button", { name: "Alter in place" })).toBeInTheDocument();
    expect(screen.queryByText("An older question?")).toBeNull();
    await expectAccessible(container);
  });

  // KIN-518: options the planner offers in the plan discussion are a card in the planning stage, plain text, answered the same way.
  it("shows the planner's options as a card while the plan is discussed; a press posts to the decision endpoint", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision({ id: "pd1", stepId: "planner_run1", stepKey: "planner", question: "<i>Which</i> store?",
      options: [{ id: "sqlite", label: "<b>SQLite</b>" }, { id: "files", label: "Files" }] })] };
    serve(list);
    const ready: TaskDetail = { ...detail, task: { ...detail.task, state: "READY" }, execution: null } as TaskDetail;
    server.use(http.get("/api/tasks/t1", () => json(ready)));
    const answers: unknown[] = [];
    server.use(http.post("/api/tasks/t1/decisions/pd1/answer", async ({ request }) => {
      answers.push(await request.json());
      return json({ ...list.decisions[0], state: "answered", answer: "files", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" });
    }));
    sessionStorage.setItem("kindevai.shell", "classic");
    const { container } = await renderApp("/tasks/t1");
    const card = await screen.findByRole("region", { name: "The agent asks you to choose" }, { timeout: 15_000 });
    expect(within(card).getByText("<i>Which</i> store?")).toBeInTheDocument();
    expect(within(card).getByText("Plan discussion")).toBeInTheDocument();
    expect(card.querySelector("b, i")).toBeNull();
    expect(within(card).getByRole("textbox")).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.click(within(card).getByRole("button", { name: "Files" }));
    await waitFor(() => expect(answers).toEqual([{ option: "files" }]));
  });

  it("a message limit on an answer to the planner's options says so on the card and keeps the options (KIN-518 review)", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: true, decisions: [decision({ id: "pd1", stepId: "planner_run1", stepKey: "planner" })] });
    server.use(
      http.get("/api/tasks/t1", () => json({ ...detail, task: { ...detail.task, state: "READY" }, execution: null })),
      http.post("/api/tasks/t1/decisions/pd1/answer", () =>
        json({ error: "hourly_message_limit", message: "limit" }, 429)),
    );
    sessionStorage.setItem("kindevai.shell", "classic");
    await renderApp("/tasks/t1");
    const card = await screen.findByRole("region", { name: "The agent asks you to choose" }, { timeout: 15_000 });
    await userEvent.click(within(card).getByRole("button", { name: "Alter in place" }));
    expect(await within(card).findByText(/hourly message limit/)).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Alter in place" })).toBeInTheDocument();
  });

  it("announces nothing for the requests that were there when the talk opened (review)", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: true, decisions: [decision(), decision({ id: "d0", state: "answered", answer: "copy", answeredBy: owner.id,
      closedAt: "2026-12-15T10:06:00Z", question: "An older question?" })] });
    await renderApp("/tasks/t1");
    const talk = await panel();
    await within(talk).findByRole("button", { name: "Alter in place" });
    // Absence can only be checked after the status would have spoken (SAY_MS after the data came).
    await new Promise((r) => setTimeout(r, SAY_MS * 4));
    expect(told()).toBe("");
  });

  it("a new question is announced even when an older one closes in the same read (review)", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    await renderApp("/tasks/t1");
    const talk = await panel();
    await within(talk).findByRole("button", { name: "Alter in place" });
    list.decisions = [decision({ id: "d2", stepId: "s1", question: "Which currency first?", createdAt: "2026-12-15T10:07:00Z" }),
      decision({ state: "answered", answer: "alter", answeredBy: "u9", closedAt: "2026-12-15T10:06:00Z" })];
    await waitFor(() => expect(told()).toContain("The agent asks for your decision: Which currency first?"), { timeout: DECISIONS_POLL_MS * 2 });
    expect(told()).toContain("Answered: Alter in place.");
  });

  it("keeps the focus in the card when its buttons go away after the answer (review)", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", () => {
      list.decisions = [decision({ state: "answered", answer: "alter", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" })];
      list.canAnswer = false;
      return json(list.decisions[0]);
    }));
    await renderApp("/tasks/t1");
    const talk = await panel();
    const card = await within(talk).findByRole("region", { name: "The agent asks you to choose" });
    const user = userEvent.setup();
    within(card).getByRole("button", { name: "Alter in place" }).focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(within(card).queryByRole("button", { name: "Alter in place" })).toBeNull());
    expect(card).toContainElement(document.activeElement as HTMLElement);
    expect(document.activeElement).toHaveTextContent(/You answered/);
  });

  it("a lost connection while answering says so on the card, and the options stay (review)", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: true, decisions: [decision()] });
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", () => HttpResponse.error()));
    await renderApp("/tasks/t1");
    const talk = await panel();
    await userEvent.click(await within(talk).findByRole("button", { name: "Alter in place" }));
    expect(await within(talk).findByRole("alert")).toHaveTextContent("The server is not reachable.");
    expect(within(talk).getByRole("button", { name: "Alter in place" })).not.toHaveAttribute("aria-disabled");
  });

  it("a double click sends one answer (review)", async () => {
    restore = stubViewport(1440);
    const list: AgentDecisions = { canAnswer: true, decisions: [decision()] };
    serve(list);
    let posts = 0;
    server.use(http.post("/api/tasks/t1/decisions/d1/answer", async () => {
      posts++;
      await new Promise((r) => setTimeout(r, 200)); // the answer takes a moment, as on a real network
      list.decisions = [decision({ state: "answered", answer: "alter", answeredBy: owner.id, closedAt: "2026-12-15T10:06:00Z" })];
      return json(list.decisions[0]);
    }));
    await renderApp("/tasks/t1");
    const talk = await panel();
    await userEvent.dblClick(await within(talk).findByRole("button", { name: "Alter in place" }));
    await within(talk).findByText(/You answered/);
    expect(posts).toBe(1);
  });

  it("without decision requests on the server: no error, no polling (review)", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: false, decisions: [] });
    let reads = 0;
    server.use(http.get("/api/tasks/t1/decisions", () => (reads++, json({ error: "decisions_unavailable", message: "off" }, 503))));
    await renderApp("/tasks/t1");
    const talk = await panel();
    await waitFor(() => expect(reads).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 1000)); // KIN-569: the page's own place may ask once more as it mounts
    const asked = reads;
    expect(asked).toBeLessThanOrEqual(2);
    await new Promise((r) => setTimeout(r, DECISIONS_POLL_MS + 500)); // one poll interval: nothing more may be asked
    expect(reads).toBe(asked);
    expect(within(talk).queryByText("Could not load the agent’s questions.")).toBeNull();
  }, 20_000);

  it("a failed load says so in its place; the rest of the talk stays", async () => {
    restore = stubViewport(1440);
    serve({ canAnswer: false, decisions: [] });
    server.use(http.get("/api/tasks/t1/decisions", () => json({ error: "internal", message: "boom" }, 500)));
    await renderApp("/tasks/t1");
    const talk = await panel();
    expect(await within(talk).findByText("Could not load the agent’s questions.")).toBeInTheDocument();
  });
});
