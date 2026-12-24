import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Project, TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectStatus, renderApp } from "../../test/render";
import { taskControls } from "./taskActivity";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };

const detail = (state: TaskDetail["task"]["state"], over: Partial<TaskDetail["task"]> = {}, rest: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", state, planRevision: 1, createdAt: "2026-11-24T10:00:00Z",
    updatedAt: "2026-11-24T10:00:00Z", ...over },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false }, ...rest,
});

function serve(d: () => TaskDetail, max = 1000) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1", () => json(d())),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: max })),
  );
}

describe("task controls (KIN-551)", () => {
  it("offers the controls by state, and only to those who work with the task", () => {
    expect(taskControls(detail("RUNNING"))).toEqual({ interrupt: true, pause: true, resume: false });
    expect(taskControls(detail("READY"))).toEqual({ interrupt: false, pause: true, resume: false });
    expect(taskControls(detail("RUNNING", { paused: true }))).toEqual({ interrupt: true, pause: false, resume: true });
    expect(taskControls(detail("BLOCKED"))).toEqual({ interrupt: true, pause: false, resume: false });
    expect(taskControls(detail("COMPLETED"))).toEqual({ interrupt: false, pause: false, resume: false });
    expect(taskControls(detail("RUNNING", {}, { canManage: false }))).toEqual({ interrupt: false, pause: false, resume: false });
  });

  it("sends the message and tells that the agent is stopping", async () => {
    let body: unknown;
    serve(() => detail("RUNNING"));
    server.use(http.post("/api/tasks/t1/interrupt", async ({ request }) => {
      body = await request.json();
      return json({ note: { id: "n1" }, status: "stopping", steps: ["s1"] }, 202);
    }));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Interrupt" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Interrupt the agent" });
    const send = within(dialog).getByRole("button", { name: "Send and interrupt" });
    expect(send).toBeDisabled();
    await user.type(within(dialog).getByLabelText("Your message to the agent"), "Use OAuth instead");
    await user.click(send);
    await expectStatus("Stopping the agent at a safe point; it will read your message.");
    expect(body).toEqual({ message: "Use OAuth instead" });
  });

  it("says when the message waits, and shows a refusal in the dialog", async () => {
    serve(() => detail("RUNNING"));
    let n = 0;
    server.use(http.post("/api/tasks/t1/interrupt", () => (++n === 1
      ? apiError(409, "not_interruptible", "nothing to interrupt")
      : json({ note: { id: "n1" }, status: "queued_for_implementer", steps: [] }, 202))));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Interrupt" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText("Your message to the agent"), "Hi");
    await user.click(within(dialog).getByRole("button", { name: "Send and interrupt" }));
    expect(await within(dialog).findByText("The task is not working now, so there is nothing to interrupt.")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Send and interrupt" }));
    await expectStatus("Only a review or a publish step runs: the next implementation attempt reads your message.");
  });

  it("pauses a running task and resumes it", async () => {
    let paused = false;
    serve(() => detail("RUNNING", { paused }));
    server.use(
      http.post("/api/tasks/t1/pause", () => { paused = true; return json(detail("RUNNING", { paused })); }),
      http.post("/api/tasks/t1/resume", () => { paused = false; return json(detail("RUNNING", { paused })); }),
    );
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    expect(screen.queryByRole("button", { name: "Resume" })).not.toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Pause" }));
    await expectStatus("Task paused: nothing new starts until you resume it.");
    expect(await screen.findByText("Paused")).toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Resume" }));
    await expectStatus("Task resumed.");
    expect(await screen.findByRole("button", { name: "Pause" })).toBeInTheDocument();
  });

  it("is in Russian, and a member without work rights sees no controls", async () => {
    serve(() => detail("RUNNING"));
    const { unmount } = await renderApp("/tasks/t1", "ru");
    expect(await screen.findByRole("button", { name: "Прервать" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Поставить на паузу" })).toBeInTheDocument();
    unmount();
    serve(() => detail("RUNNING", {}, { canManage: false }));
    await renderApp("/tasks/t1");
    await screen.findByText("Add login");
    expect(screen.queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Pause" })).not.toBeInTheDocument();
  });

  it("lets the creator whose starts were turned off pause and resume, but not interrupt", async () => {
    const own = detail("RUNNING", { paused: true }, { canWork: false, canStop: true, canManage: false });
    expect(taskControls(own)).toEqual({ interrupt: false, pause: false, resume: true });
    expect(taskControls(detail("RUNNING", {}, { canWork: false, canStop: true, canManage: false }))).toEqual({ interrupt: false, pause: true, resume: false });
    expect(taskControls(detail("RUNNING", {}, { canWork: true, canStop: false }))).toEqual({ interrupt: true, pause: false, resume: false });
    serve(() => own);
    server.use(http.post("/api/tasks/t1/resume", () => json(detail("RUNNING", {}, { canWork: false, canStop: true, canManage: false }))));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Resume" }));
    await expectStatus("Task resumed.");
    expect(screen.queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
  });

  it("offers interrupt while verifying, and resume of a paused READY task", async () => {
    expect(taskControls(detail("VERIFYING")).interrupt).toBe(true);
    expect(taskControls(detail("READY", { paused: true }))).toEqual({ interrupt: false, pause: false, resume: true });
  });

  it("explains that the message waits when nothing runs", async () => {
    serve(() => detail("BLOCKED"));
    server.use(http.post("/api/tasks/t1/interrupt", () => json({ note: { id: "n1" }, status: "queued", steps: [] }, 202)));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Interrupt" }));
    await user.type(await screen.findByLabelText("Your message to the agent"), "Wait");
    await user.click(screen.getByRole("button", { name: "Send and interrupt" }));
    await expectStatus("Nothing is running right now: the agent reads your message when the task next starts.");
  });

  it("counts characters against the server's limit, not UTF-16 units", async () => {
    serve(() => detail("RUNNING"), 3);
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Interrupt" }));
    const field = await screen.findByLabelText("Your message to the agent");
    expect(await screen.findByText(/At most 3 characters/)).toBeInTheDocument();
    await user.type(field, "😀😀😀"); // three characters, six UTF-16 units
    expect(screen.getByRole("button", { name: "Send and interrupt" })).toBeEnabled();
    await user.type(field, "x");
    expect(screen.getByRole("button", { name: "Send and interrupt" })).toBeDisabled();
    expect(screen.getByText("The message is longer than 3 characters. Shorten it and send it again.")).toBeInTheDocument();
  });

  it("keeps the dialog and the text after an error, and translates the limits and 503", async () => {
    serve(() => detail("RUNNING"));
    const answers = [
      () => apiError(503, "runners_unavailable", "x"),
      () => json({ error: "rate_limited", message: "x", code: "hourly_message_limit", limit: 30, retryAfterSec: 600 }, 429),
      () => json({ error: "rate_limited", message: "x", code: "plan_message_limit", limit: 20, retryAfterSec: 0 }, 429),
    ];
    let n = 0;
    server.use(http.post("/api/tasks/t1/interrupt", () => answers[n++]!()));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Interrupt" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText("Your message to the agent"), "Keep me");
    const send = within(dialog).getByRole("button", { name: "Send and interrupt" });
    await user.click(send);
    expect(await within(dialog).findByText(/machines cannot be reached/)).toBeInTheDocument();
    await user.click(send);
    expect(await within(dialog).findByText("You reached the hourly limit of 30 messages. Try again in 10 min.")).toBeInTheDocument();
    await user.click(send);
    expect(await within(dialog).findByText("This task has reached its limit of 20 messages to the agent.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Your message to the agent")).toHaveValue("Keep me");
  });

  it("shows pause and resume failures in the header (409, 403)", async () => {
    let paused = false;
    serve(() => detail("RUNNING", { paused }));
    let fail = true;
    server.use(
      http.post("/api/tasks/t1/pause", () => (fail ? apiError(409, "invalid_transition", "no") : (paused = true, json(detail("RUNNING", { paused }))))),
      http.post("/api/tasks/t1/resume", () => apiError(403, "forbidden", "no")),
    );
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Pause" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Pause" }));
    await expectStatus("Task paused: nothing new starts until you resume it.");
    await user.click(await screen.findByRole("button", { name: "Resume" }));
    expect(await screen.findByText("You do not have permission to do this.")).toBeInTheDocument();
  });
});
