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
    const link = await screen.findByRole("link", { name: "Open task: Receipt <b>link</b>" });
    expect(link).toHaveAttribute("href", "/tasks/t-9f");
    expect(screen.getByText("Receipt <b>link</b>")).toBeInTheDocument();
    expect(screen.getByText("Running")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("never links an id the model wrote, even one shaped like KIN-12", async () => {
    await show({ actions: [
      act("a1", { type: "cancel_task", payload: '{"taskId":"KIN-12"}' }),
      act("a2", { type: "create_task", cursor: 2, status: "pending_confirmation", payload: '{"title":"See KIN-12","text":"/tasks/KIN-12"}' }),
    ] });
    await screen.findByText("See KIN-12");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("says so when the task is gone, and offers no confirmation for it", async () => {
    await show({ actions: [act("a1", { status: "pending_confirmation", payload: '{"taskId":"KIN-12"}' })] });
    expect(await screen.findByText("The task is no longer available.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Cancel the task" })).toBeNull();
    expect(screen.getByRole("button", { name: "Do not do it" })).toBeInTheDocument();
  });

  it("names a new task and the subscription for create_task, another task for the rest", async () => {
    await show({ actions: [
      act("a1", { type: "create_task", status: "pending_confirmation", payload: '{"title":"Fix login"}' }),
      act("a2", { cursor: 2, status: "pending_confirmation", tasks: [task("t1", "Old export")] }),
    ] });
    const [create, cancel] = within(await screen.findByRole("list", { name: "Actions of the orchestrator" })).getAllByRole("listitem");
    expect(within(create!).getByText(/new task.*your subscription/i)).toBeInTheDocument();
    expect(within(create!).getByText("The orchestrator proposes: create a task")).toBeInTheDocument();
    expect(within(create!).getByRole("button", { name: "Create the task" })).toBeEnabled();
    expect(within(cancel!).getByText(/a task you did not name/i)).toBeInTheDocument();
    expect(within(cancel!).getByRole("link", { name: "Open task: Old export" })).toBeInTheDocument();
    expect(within(cancel!).getByRole("button", { name: "Cancel the task" })).toBeEnabled();
  });

  it("shows all of a long proposal before it is confirmed, and the steps of a new plan", async () => {
    const long = "word ".repeat(100).trim();
    await show({ actions: [
      act("a1", { type: "create_task", status: "pending_confirmation", payload: JSON.stringify({ title: "T", text: long }) }),
      act("a2", { cursor: 2, type: "revise_plan", status: "pending_confirmation", tasks: [task("t1", "Plan me")], payload: JSON.stringify({ taskId: "t1", steps: [{ title: "Write the tests" }, { key: "ship" }] }) }),
    ] });
    await userEvent.click(await screen.findByText("Show the whole text"));
    expect(screen.getByText(long)).toBeVisible();
    expect(screen.getByText("Write the tests")).toBeInTheDocument();
    expect(screen.getByText("ship")).toBeInTheDocument();
  });

  it("shows the first tasks of a long reorder and folds the rest", async () => {
    await show({ actions: [act("a1", { type: "reorder", tasks: Array.from({ length: 8 }, (_, i) => task(`t${i}`, `Task ${i}`)) })] });
    await screen.findByText("Task 0");
    expect(screen.getByText("3 more")).toBeInTheDocument();
  });

  it("asks the server on a tap only", async () => {
    let posts = 0;
    server.use(http.post(`${base}/actions/a1/confirm`, () => { posts++; return json(act("a1", {})); }));
    await show({ actions: [act("a1", { status: "pending_confirmation", tasks: [task("t1", "Old")] })] });
    const button = await screen.findByRole("button", { name: "Cancel the task" });
    expect(posts).toBe(0);
    await userEvent.click(button);
    await waitFor(() => expect(posts).toBe(1));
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
    expect(screen.getByRole("link", { name: "Open task: Login" })).toHaveAttribute("href", "/tasks/t1");
    expect(screen.getByRole("link", { name: "Open task: Sync" })).toHaveAttribute("href", "/tasks/t2");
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
    ["no_agent", /no AI agent can answer/i],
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
    await waitFor(() => expect(screen.getByRole("button", { name: "Stop" })).toBeEnabled());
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
});
