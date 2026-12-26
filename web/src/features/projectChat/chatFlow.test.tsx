// KIN-582: the project chat reads as a chat: task cards from the server's refs, proposals with real values, platform
// messages by code, the working line with its reason and Stop, and the first sentences of an empty chat. EN and RU, axe.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import type { OrchestratorAction, OrchestratorLive, ProjectChatMessage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { actionsPace, BLOCKED_POLL_MS, IDLE_POLL_MS } from "./api";
import { ProjectChat } from "./ProjectChat";

const old = "2026-12-16T10:00:00Z";
const base = "/api/projects/p1/orchestrator";
const msg = (id: string, cursor: number, over: Partial<ProjectChatMessage>): ProjectChatMessage =>
  ({ id, cursor, role: "assistant", text: "I did it.", createdAt: old, ...over });
const act = (id: string, over: Partial<OrchestratorAction>): OrchestratorAction =>
  ({ id, cursor: 1, type: "cancel_task", status: "applied", payloadHash: "h", payload: "{}", tasks: [], messageId: "m2", createdAt: old, ...over });
const task = (id: string, title: string, state = "RUNNING") => ({ id, title, state: state as never });

async function show({ messages = [msg("m2", 2, {})], actions = [], live = { running: false, toolsNext: 0 }, locale = "en" as Locale }: {
  messages?: ProjectChatMessage[]; actions?: OrchestratorAction[]; live?: OrchestratorLive; locale?: Locale;
} = {}) {
  server.use(
    http.get(`${base}/messages`, () => json({ nextBefore: 0, messages: [...messages].reverse() })),
    http.get(`${base}/actions`, () => json({ actions, nextBefore: 0 })),
    http.get(`${base}/live`, () => json(live)),
  );
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <ProjectChat projectId="p1" userId="u1" />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

describe("task cards (KIN-582)", () => {
  let restore = () => {};
  afterEach(() => restore());

  it("shows a created task with its title, state and a link to the server's id", async () => {
    restore = stubViewport(375);
    const { container } = await show({ actions: [act("a1", { type: "create_task", payload: '{"title":"model words"}', tasks: [task("t-9f", "Receipt <b>link</b>")] })] });
    const link = await screen.findByRole("link", { name: "Receipt <b>link</b>" });
    expect(link).toHaveAttribute("href", "/tasks/t-9f");
    expect(screen.queryByText("model words")).toBeNull(); // the server's title, not the model's
    expect(screen.getByText("In progress")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("never links an id the model wrote, even one shaped like KIN-12, nor reads the raw payload", async () => {
    await show({ actions: [
      act("a1", { type: "cancel_task", payload: '{"taskId":"KIN-12"}' }),
      act("a2", { type: "create_task", cursor: 2, status: "pending_confirmation", payload: '{"title":"raw words","Title":"other"}', proposal: { title: "See KIN-12", text: "/tasks/KIN-12" } }),
    ] });
    await screen.findByText("See KIN-12");
    expect(within(screen.getByRole("list", { name: "Actions of the orchestrator" })).queryByRole("link")).toBeNull();
    expect(screen.queryByText(/raw words|other/)).toBeNull();
  });

  it("says so when the task is gone, and offers no confirmation for it", async () => {
    await show({ actions: [act("a1", { status: "pending_confirmation", payload: '{"taskId":"KIN-12"}' })] });
    expect(await screen.findByText("The task is no longer available.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Yes, cancel the task" })).toBeNull();
    expect(screen.getByRole("button", { name: "Leave it as it is" })).toBeInTheDocument();
  });

  it("names a new task and the subscription for create_task, another task for the rest", async () => {
    await show({ actions: [
      act("a1", { type: "create_task", status: "pending_confirmation", proposal: { title: "Fix login" } }),
      act("a2", { cursor: 2, status: "pending_confirmation", tasks: [task("t1", "Old export")], proposal: {} }),
    ] });
    const [create, cancel] = within(await screen.findByRole("list", { name: "Actions of the orchestrator" })).getAllByRole("listitem");
    expect(within(create!).getByText(/new task.*your subscription/i)).toBeInTheDocument();
    expect(within(create!).getByText("The orchestrator proposes: create a task")).toBeInTheDocument();
    expect(within(create!).getByRole("button", { name: "Create the task" })).toBeEnabled();
    expect(within(cancel!).getByText(/a task you did not name/i)).toBeInTheDocument();
    expect(within(cancel!).getByRole("link", { name: "Old export" })).toBeInTheDocument();
    // A destructive step: no main button, and words that cannot be mixed up.
    expect(within(cancel!).getByRole("button", { name: "Yes, cancel the task" })).toHaveClass("danger");
    expect(within(cancel!).getByRole("button", { name: "Leave it as it is" })).toBeEnabled();
    expect(within(create!).getByRole("button", { name: "Create the task" })).toHaveClass("primary");
  });

  it("shows all of a long proposal before it is confirmed", async () => {
    const long = "word ".repeat(100).trim();
    await show({ actions: [act("a1", { type: "create_task", status: "pending_confirmation", proposal: { title: "T", text: long } })] });
    await userEvent.click(await screen.findByText("Show the whole text"));
    expect(screen.getByText(long)).toBeVisible();
  });

  it("shows a new plan against the old one: a dropped step in view, every step with its files and order", async () => {
    const { container } = await show({ actions: [act("a1", { type: "revise_plan", status: "pending_confirmation", tasks: [task("t1", "Plan me")], proposal: {
      planRevision: 2,
      steps: [{ key: "tests", title: "Write the tests", repository: "acme/web", scope: ["src/**", "a, b/**"], dependsOn: ["api"], change: "changed", changed: ["scope"] }, { key: "ship", change: "added" }],
      removed: [{ key: "auth", title: "Check the auth" }],
    } })] });
    expect(await screen.findByText("1 step will be dropped")).toBeVisible();
    expect(screen.getByText("Check the auth")).toBeVisible();
    expect(screen.getByRole("button", { name: "Yes, change the plan" })).toHaveClass("danger");
    await userEvent.click(screen.getByText("New plan: 2 steps (added 1, changed 1)"));
    expect(screen.getByText("Repository: acme/web")).toBeVisible();
    // Each path is an item of its own: a comma in one is not a second path.
    const files = screen.getByRole("list", { name: "Files" });
    expect(within(files).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["src/**", "a, b/**"]);
    expect(within(screen.getByRole("list", { name: "After" })).getByRole("listitem")).toHaveTextContent("api");
    expect(screen.getByText("Changed: files")).toBeVisible();
    await expectAccessible(container);
  });

  it("offers no confirmation for what cannot be shown", async () => {
    await show({ actions: [act("a1", { type: "revise_plan", status: "pending_confirmation", tasks: [task("t1", "Plan me")], proposal: { steps: [{ key: "a" }] } })] });
    expect(await screen.findByText("The task has no plan that can be changed now.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Yes/ })).toBeNull();
  });

  it("shows the first tasks of a long reorder and folds the rest", async () => {
    await show({ actions: [act("a1", { type: "reorder", tasks: Array.from({ length: 8 }, (_, i) => task(`t${i}`, `Task ${i}`)) })] });
    await screen.findByText("Task 0");
    expect(screen.getByText("3 more")).toBeInTheDocument();
  });

  it("asks the server on a tap only, with what was shown; the answer replaces the buttons, keeps the focus and is said once", async () => {
    const bodies: unknown[] = [];
    await show({ actions: [act("a1", { status: "pending_confirmation", tasks: [task("t1", "Old")], proposal: {} })] });
    // The list still says "pending": only the tap's answer can take the buttons away.
    server.use(http.post(`${base}/actions/a1/confirm`, async ({ request }) => { bodies.push(await request.json()); return json(act("a1", { tasks: [task("t1", "Old", "CANCELLED")] })); }));
    const button = await screen.findByRole("button", { name: "Yes, cancel the task" });
    expect(bodies).toEqual([]);
    await userEvent.click(button);
    await screen.findByText("Task cancelled");
    expect(bodies).toEqual([{ payloadHash: "h" }]);
    expect(screen.queryByRole("button", { name: /cancel the task/i })).toBeNull();
    expect(screen.getByRole("list", { name: "Actions of the orchestrator" }).querySelector("li")).toHaveFocus();
    expect(screen.getAllByText("Confirmed.")).toHaveLength(1);
  });

  it.each([
    ["not_waiting", "This was already decided."],
    ["changed", "The proposal changed meanwhile. Check it again."],
  ])("says once why a tap did nothing (409 %s) and keeps the focus on the card", async (code, words) => {
    server.use(http.post(`${base}/actions/a1/confirm`, () => json({ error: code, message: code }, 409)));
    await show({ actions: [act("a1", { status: "pending_confirmation", tasks: [task("t1", "Old")], proposal: {} })] });
    await userEvent.click(await screen.findByRole("button", { name: "Yes, cancel the task" }));
    await waitFor(() => expect(screen.getByRole("list", { name: "Actions of the orchestrator" }).querySelector("li")).toHaveFocus());
    expect(screen.getByText(words, { selector: "output > span" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it.each([
    ["wrong_state", "COMPLETED", /Why: the task cannot do this now: it is “Done”\./],
    ["wrong_state", "PAUSED", /it is “Paused”/],
  ])("says what state the task is in when a confirmed step was refused (%s %s), never that it was done", async (reason, result, words) => {
    await show({ actions: [act("a1", { type: "resume_task", status: "pending_confirmation", tasks: [task("t1", "Old")], proposal: {} })] });
    server.use(http.post(`${base}/actions/a1/confirm`, () => json(act("a1", { type: "resume_task", status: "failed", reason, result, tasks: [task("t1", "Old", "COMPLETED")] }))));
    await userEvent.click(await screen.findByRole("button", { name: "Resume the task" }));
    expect(await screen.findByRole("note")).toHaveTextContent(words);
    expect(screen.queryByText(`Result: ${result}`)).toBeNull();
    expect(screen.queryByText("Confirmed.")).toBeNull();
    expect(screen.getByText(words, { selector: "output > span" })).toBeInTheDocument();
  });

  it("takes a failed read of the newest actions for stale: no Confirm on what may have changed (KIN-582)", async () => {
    await show({ actions: [] });
    let reads = 0;
    server.use(http.get(`${base}/actions`, () => (++reads === 1
      ? json({ actions: [act("a1", { status: "pending_confirmation", tasks: [task("t1", "Old")], proposal: {} })], nextBefore: 0 })
      : json({ error: "internal" }, 500))));
    await waitFor(() => expect(reads).toBeGreaterThan(1));
    await screen.findByRole("list", { name: "Actions of the orchestrator" });
    await waitFor(() => expect(screen.getByRole("button", { name: "Yes, cancel the task" })).toBeDisabled());
  });

  it("a read that was in flight does not bring the buttons back after the decision (KIN-582)", async () => {
    let release = () => {};
    const held = new Promise<void>((r) => { release = r; });
    let reads = 0;
    let answered = false;
    const pending = act("a1", { status: "pending_confirmation", tasks: [task("t1", "Old")], proposal: {} });
    await show({ actions: [] });
    server.use(
      http.get(`${base}/actions`, async () => {
        if (++reads > 1) {
          await held;
          answered = true;
        }
        return json({ actions: [pending], nextBefore: 0 });
      }),
      http.post(`${base}/actions/a1/confirm`, () => json(act("a1", { tasks: [task("t1", "Old", "CANCELLED")] }))),
    );
    const button = await screen.findByRole("button", { name: "Yes, cancel the task" });
    await waitFor(() => expect(reads).toBeGreaterThan(1));
    await userEvent.click(button);
    await screen.findByText("Task cancelled");
    release();
    await waitFor(() => expect(answered).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.getByText("Task cancelled")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Yes, cancel the task" })).toBeNull();
  });

  it("writes who and when as one line of text, so the dot stands evenly (KIN-582)", async () => {
    await show({ actions: [] });
    await screen.findByText("I did it.");
    const meta = document.querySelector(".message-meta")!;
    expect(meta.childNodes).toHaveLength(1);
    expect(meta.textContent).toMatch(/^Orchestrator · /);
  });

  it("keeps two colleagues who write one after another apart (KIN-677)", async () => {
    await show({ messages: [msg("m1", 1, { role: "user", authorId: "u7", text: "one" }), msg("m2", 2, { role: "user", authorId: "u8", text: "two" }), msg("m3", 3, { role: "user", authorId: "u8", text: "three" })] });
    await screen.findByText("three");
    expect(["one", "two", "three"].map((words) => !!screen.getByText(words).closest("article")!.querySelector(".message-meta"))).toEqual([true, true, false]);
  });

  it("gives the main button to a card that is on screen", async () => {
    await show({ actions: [
      act("a0", { cursor: 0, type: "create_task", status: "pending_confirmation", messageId: "far-back", proposal: { title: "Hidden" } }),
      act("a1", { type: "create_task", status: "pending_confirmation", proposal: { title: "Shown" } }),
    ] });
    expect(await screen.findByRole("button", { name: "Create the task" })).toHaveClass("primary");
  });
});

describe("actions pace (KIN-582)", () => {
  it("reads slowly while tasks are merely blocked, faster while something moves or waits for a tap", () => {
    expect(actionsPace([act("a", { tasks: [task("t", "T", "COMPLETED")] })])).toBe(false);
    expect(actionsPace([act("a", { tasks: [task("t", "T", "BLOCKED")] })])).toBe(BLOCKED_POLL_MS);
    expect(actionsPace([act("a", { tasks: [task("t", "T", "RUNNING")] })])).toBe(IDLE_POLL_MS);
    expect(actionsPace([act("a", { status: "pending_confirmation" })])).toBe(IDLE_POLL_MS);
  });
});

describe("platform messages (KIN-582)", () => {
  const merged = msg("s1", 1, { role: "system", text: "Login: merged (PR #5)", code: "task_merged", params: { taskId: "t1", pullRequest: 5, untrusted: { title: "Login" } } });

  it("words the codes, links the task the server named", async () => {
    await show({ messages: [
      merged,
      msg("s2", 2, { role: "system", text: "x", code: "task_failed", params: { taskId: "t2", untrusted: { title: "Sync", summary: "tests failed" } } }),
      msg("s3", 3, { role: "system", text: "x", code: "task_completed", params: { taskId: "t3", untrusted: { title: "Docs" } } }),
    ] });
    expect(await screen.findByText("Merged into dev")).toBeInTheDocument();
    expect(screen.getByText("Did not work out")).toBeInTheDocument();
    expect(screen.getByText("tests failed")).toBeInTheDocument();
    expect(screen.getByText("Done")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Login" })).toHaveAttribute("href", "/tasks/t1");
    expect(screen.getByRole("link", { name: "Sync" })).toHaveAttribute("href", "/tasks/t2");
    expect(screen.queryByText("Login: merged (PR #5)")).toBeNull();
  });

  it("says why the orchestrator could not answer and that an answer was stopped, in Russian", async () => {
    await show({ locale: "ru", messages: [
      msg("a1", 1, { text: "x", code: "run_failed", params: { reason: "timeout", retrying: true } }),
      msg("a2", 2, { text: "Stopped.", code: "stopped", params: {} }),
      { ...merged, cursor: 3 },
    ] });
    expect(await screen.findByText("Оркестратор не смог ответить")).toBeInTheDocument();
    expect(screen.getByText(/ответа не было слишком долго/i)).toBeInTheDocument();
    expect(screen.getByText("Остановлено")).toBeInTheDocument();
    expect(screen.getByText("Слито в dev")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Login" })).toBeInTheDocument();
  });

  it("keeps the text of a message without a code and words an unknown code neutrally", async () => {
    await show({ messages: [
      msg("s1", 1, { role: "system", text: "Plain old line" }),
      msg("s2", 2, { role: "system", text: "Something new happened", code: "brand_new_code" }),
    ] });
    expect(await screen.findByText("Plain old line")).toBeInTheDocument();
    expect(screen.getByText("Project update")).toBeInTheDocument();
    expect(screen.queryByText(/brand_new_code/)).toBeNull();
  });
});

describe("working line (KIN-582)", () => {
  const question = () => msg("m1", 1, { role: "user", authorId: "u1", text: "Please", createdAt: new Date().toISOString() });

  it.each([
    ["no_runner", /no machine of the project/i],
    ["runners_busy", /all machines are busy/i],
    ["no_agent", /an AI program: none can answer/i],
  ] as const)("says why it waits: %s", async (wait, words) => {
    await show({ messages: [question()], live: { runId: "r1", state: "waiting", wait, running: false, toolsNext: 0 } });
    expect(await screen.findByText(words)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();
    expect(screen.queryByText("Waiting for the answer…")).toBeNull();
  });

  it("stops the run it showed; the field stays usable all the while and takes the focus", async () => {
    let body: unknown;
    let stopped = false;
    await show({ messages: [question()], live: { runId: "r1", state: "running", running: true, toolsNext: 0 } });
    server.use(
      http.post(`${base}/stop`, async ({ request }) => {
        body = await request.json();
        stopped = true;
        return json(msg("m3", 3, { text: "Stopped.", code: "stopped", params: {} }));
      }),
      http.get(`${base}/live`, () => json(stopped ? { runId: "r1", state: "stopped", running: false, toolsNext: 0 } : { runId: "r1", state: "running", running: true, toolsNext: 0 })),
      http.get(`${base}/messages`, () => json({ nextBefore: 0, messages: [...(stopped ? [msg("m3", 3, { text: "Stopped.", code: "stopped", params: {} })] : []), question()] })),
    );
    expect(await screen.findByText("The orchestrator is working")).toBeInTheDocument();
    const box = screen.getByRole("textbox", { name: "Message to the orchestrator" });
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument(); // steering while it works
    await userEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(body).toEqual({ runId: "r1" });
    expect(await screen.findByText("Stopped")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop" })).toBeNull());
    expect(box).toHaveFocus();
  });

  it("reads again without an alarm when the run was already over", async () => {
    server.use(http.post(`${base}/stop`, () => json({ error: { code: "not_running", message: "over" } }, 409)));
    await show({ messages: [question()], live: { runId: "r1", state: "running", running: true, toolsNext: 0 } });
    await userEvent.click(await screen.findByRole("button", { name: "Stop" }));
    expect(await screen.findByText("This answer had already ended.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Message to the orchestrator" })).toHaveFocus();
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("empty chat (KIN-582)", () => {
  it("offers first sentences that only fill the field", async () => {
    let posts = 0;
    server.use(http.post(`${base}/messages`, () => { posts++; return json({}, 201); }));
    await show({ messages: [] });
    await userEvent.click(await screen.findByRole("button", { name: /What is in progress/ }));
    const box = screen.getByRole("textbox", { name: "Message to the orchestrator" });
    expect(box).toHaveValue("What is in progress now, and what waits for me?");
    expect(box).toHaveFocus();
    expect(posts).toBe(0);
  });

  it("never replaces words that are there: the suggestions go while the field has any", async () => {
    await show({ messages: [] });
    const box = await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    await userEvent.type(box, "mine");
    expect(screen.queryByRole("button", { name: /What is in progress/ })).toBeNull();
    await userEvent.clear(box);
    expect(await screen.findByRole("button", { name: /What is in progress/ })).toBeInTheDocument();
  });
});
