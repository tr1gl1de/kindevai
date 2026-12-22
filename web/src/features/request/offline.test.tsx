// KIN-581: what is sent without a network waits in sight, goes once and only as the same person's, or comes back.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { ReactElement } from "react";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import { checkConnection } from "../../api/connection";
import type { TaskDetail } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill } from "../../test/render";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { ProjectChat } from "../projectChat/ProjectChat";
import { TaskChat } from "../taskChat/TaskChat";
import { TaskTalk } from "../workbench/TaskTalk";
import { forgetDrafts, kept } from "./forget";

const at = "2026-12-16T10:00:00Z";
const message = (id: string, text: string, author = "u1") => ({ id, role: "user", author, authorId: author, text, createdAt: at, status: "ANSWERED", cursor: 9, planRevision: 1 });
const task = (fence: number) => ({
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: at, updatedAt: at },
  revision: null, planning: null, canManage: true, pullRequests: [],
  execution: { id: "e1", steps: [{ id: "s1", title: "Build", attempts: [{ fence, state: "RUNNING", startedAt: at }] }] },
  time: { agentMs: 0, agentStatus: "running", calendarMs: 0, running: true, started: true },
}) as unknown as TaskDetail;

/** The server of all four chats; `net.up` false: nothing gets through. */
function world() {
  const net = { up: true, fence: 1, me: owner as typeof owner | null, news: [] as ReturnType<typeof message>[], posts: [] as { text: string; requestKey: string }[],
    /** The next post arrives, and its answer is lost. */
    loseAnswer: false, refuse: undefined as Response | undefined };
  const when = (answer: () => Response | Promise<Response>) => () => (net.up ? answer() : HttpResponse.error());
  const post = (path: string, wrap: (m: object) => object) =>
    http.post(path, async ({ request }) => {
      if (!net.up) return HttpResponse.error();
      const m = (await request.json()) as { text: string; requestKey: string };
      net.posts.push(m);
      if (net.refuse) return net.refuse;
      if (!net.news.some((x) => x.id === m.requestKey)) net.news.push(message(m.requestKey, m.text));
      if (net.loseAnswer) {
        net.loseAnswer = false;
        net.up = false;
        return HttpResponse.error();
      }
      return json(wrap(message(m.requestKey, m.text)), 201);
    });
  server.use(
    http.get("/api/health", when(() => json({ status: "ok", version: "t" }))),
    http.get("/api/auth/session", when(() => json(net.me ? { authenticated: true, user: net.me } : { authenticated: false }))),
    http.get("/api/tasks/t1", when(() => json(task(net.fence)))),
    http.get("/api/tasks/t1/chat", when(() => json({ messages: net.news, active: null, wait: null, canAsk: true, maxMessageChars: 4000 }))),
    http.get("/api/tasks/t1/discussion", when(() => json({ messages: net.news, canWrite: true, inFlight: false, used: 0, hasSession: true,
      limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 } }))),
    http.get("/api/tasks/t1/notes", when(() => json({ notes: net.news.map((m) => ({ ...m, read: null })), canWrite: true, maxMessageChars: 4000 }))),
    http.get("/api/projects/p1/orchestrator/messages", when(() => json({ messages: [...net.news].reverse(), nextBefore: 0 }))),
    http.get("/api/projects/p1/orchestrator/actions", when(() => json({ actions: [], nextBefore: 0 }))),
    http.get("/api/projects/p1/orchestrator/live", when(() => json({ running: false }))),
    post("/api/tasks/t1/chat/messages", (m) => ({ message: m, wait: null })),
    post("/api/tasks/t1/discussion/messages", (m) => m),
    post("/api/tasks/t1/notes", (m) => ({ ...m, read: null })),
    post("/api/projects/p1/orchestrator/messages", (m) => m),
  );
  return net;
}

async function mount(ui: ReactElement, lng: Locale = "en") {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>{ui}</MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

const settle = () => act(async () => void (await checkConnection()));
const lose = async (net: { up: boolean }) => {
  net.up = false;
  await settle();
};
const restore = async (net: { up: boolean }) => {
  net.up = true;
  await settle();
};
/** A reload: the screens and the memory go, the device stays. */
const reload = () => {
  cleanup();
  kept.clear();
};
/** The people's lines. */
const lines = () => screen.queryAllByRole("article").filter((x) => x.matches(".message-user"));
const waits = () => screen.queryByText("Waiting for the network", { ignore: "output" });

const chats = [
  { name: "task chat", label: "Your question to the agent", ui: () => <TaskChat taskId="t1" canManage />, moves: false },
  { name: "plan chat", label: "Message to the AI", ui: () => <DiscussionPanel taskId="t1" currentRevision={1} />, moves: true },
  { name: "project chat", label: "Message to the orchestrator", ui: () => <ProjectChat projectId="p1" userId="u1" />, moves: true },
  { name: "message to the working agent", label: "Message to the agent", ui: () => <TaskTalk taskId="t1" userId="u1" />, moves: true },
];

describe.each(chats)("the $name without a network (KIN-581)", (c) => {
  const box = () => screen.findByRole("textbox", { name: c.label });
  const send = async (text: string) => {
    const user = userEvent.setup();
    await fill(user, await box(), text);
    await user.click(screen.getByRole("button", { name: "Send" }));
  };

  it("keeps the message in the list and sends it exactly once when the network is back", async () => {
    const net = world();
    const view = await mount(c.ui());
    await box();
    await lose(net);
    await send("hello");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    expect(lines().at(-1)).toHaveTextContent("hello");
    expect(await box()).toHaveValue("");
    await expectAccessible(view.container);
    await restore(net);
    await waitFor(() => expect(waits()).not.toBeInTheDocument());
    await waitFor(() => expect(lines()).toHaveLength(1));
    await settle();
    expect(net.posts.map((p) => p.text)).toEqual(["hello"]);
    expect(JSON.stringify(localStorage)).not.toContain("hello");
  });

  it("gives the text back on Cancel, before what was typed meanwhile, and sends nothing", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    await lose(net);
    await send("take me back");
    await fill(userEvent.setup(), await box(), "and this");
    await userEvent.click(await screen.findByRole("button", { name: "Cancel" }));
    expect(await box()).toHaveValue("take me back\n\nand this");
    expect(await box()).toHaveFocus();
    await restore(net);
    await settle();
    expect(net.posts).toEqual([]);
    expect(waits()).not.toBeInTheDocument();
  });

  it("uses the same key again when the answer was lost", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    net.loseAnswer = true;
    await send("once");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    net.fence = 2; // and the work went on: it had arrived all the same
    await restore(net);
    await waitFor(() => expect(net.posts).toHaveLength(2));
    expect(net.posts[1]!.requestKey).toBe(net.posts[0]!.requestKey);
    await waitFor(() => expect(lines()).toHaveLength(1));
  });

  it("is a draft after a reload, with its key, and does not go by itself", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    net.loseAnswer = true;
    await send("not lost");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    reload();
    await restore(net);
    await mount(c.ui());
    await waitFor(async () => expect(await box()).toHaveValue("not lost"));
    await settle();
    expect(net.posts).toHaveLength(1);
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(net.posts).toHaveLength(2));
    expect(net.posts[1]!.requestKey).toBe(net.posts[0]!.requestKey);
  });

  it("goes while another screen is open, once", async () => {
    const net = world();
    const first = await mount(c.ui());
    await box();
    await lose(net);
    await send("from afar");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    first.unmount();
    await restore(net);
    await waitFor(() => expect(net.posts).toHaveLength(1));
    await mount(c.ui());
    expect(await box()).toHaveValue("");
    await waitFor(() => expect(lines()).toHaveLength(1));
  });

  it("never goes as another person, nor after a sign-out", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    await lose(net);
    await send("mine");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    net.me = { ...owner, id: "u2" };
    await restore(net);
    await waitFor(() => expect(waits()).not.toBeInTheDocument());
    await settle();
    expect(net.posts).toEqual([]);
    await lose(net);
    net.me = owner;
    act(() => forgetDrafts());
    await restore(net);
    await settle();
    expect(net.posts).toEqual([]);
    expect(JSON.stringify(localStorage)).not.toContain("mine");
  });

  it.runIf(c.moves)("does not go by itself when things moved on; the person sends it or not", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    await lose(net);
    await send("stop that");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    net.fence = 2;
    if (c.name !== "message to the working agent") net.news.push(message("m5", "done, what next?", "u2"));
    await restore(net);
    expect(await screen.findByText(/things have changed here/, { ignore: "output" })).toBeInTheDocument();
    expect(net.posts).toEqual([]);
    await userEvent.click(within(lines().at(-1)!).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(net.posts.map((p) => p.text)).toEqual(["stop that"]));
  });

  it("says why the server refused it, and takes no second message meanwhile", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    await lose(net);
    await send("first");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    await send("second");
    expect(await screen.findByText("One message at a time: the one above has not gone yet.")).toBeInTheDocument();
    expect(await box()).toHaveValue("second");
    net.refuse = apiError(403, "forbidden");
    await restore(net);
    expect(await screen.findByText(/^Not sent\. /, { ignore: "output" })).toBeInTheDocument();
    expect(await box()).toHaveValue("second");
    await settle();
    expect(net.posts).toHaveLength(1);
  });

  it("does not write a secret that waits to the device", async () => {
    const net = world();
    await mount(c.ui());
    await box();
    await lose(net);
    const token = `ghp_${"a".repeat(36)}`;
    await send(`use ${token}`);
    await waitFor(() => expect(waits()).toBeInTheDocument());
    expect(JSON.stringify(localStorage)).not.toContain(token);
    expect(screen.getByText(/looks like a password or a key/)).toBeInTheDocument();
  });
});

it("offers what waits in another tab as words in an empty field, and leaves that tab its own (KIN-581)", async () => {
  const net = world();
  const key = "kindevai.drafts/u1/chat/project/p1/waiting#othertab";
  localStorage.setItem(key, JSON.stringify({ at: Date.now(), value: { text: "from tab two", requestKey: "k".repeat(32), sent: "from tab two" } }));
  await mount(<ProjectChat projectId="p1" userId="u1" />);
  const box = await screen.findByRole("textbox");
  await waitFor(() => expect(box).toHaveValue("from tab two"));
  expect(localStorage.getItem(key)).toContain("from tab two");
  expect(net.posts).toEqual([]);
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(net.posts).toHaveLength(1));
  expect(net.posts[0]!.requestKey).toBe("k".repeat(32)); // the other tab sends the same one: the server keeps one
});

it("says it in Russian (KIN-581)", async () => {
  const net = world();
  await mount(<ProjectChat projectId="p1" userId="u1" />, "ru");
  const user = userEvent.setup();
  await fill(user, await screen.findByRole("textbox"), "привет");
  await lose(net);
  await user.click(screen.getByRole("button", { name: "Отправить" }));
  expect(await screen.findByText("Ждёт сети", { ignore: "output" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Отменить" })).toBeInTheDocument();
});
