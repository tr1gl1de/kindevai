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
import { TaskFeed } from "../taskFeed/TaskFeed";
import { forgetDrafts, kept } from "./forget";

const at = "2026-12-16T10:00:00Z";
const message = (id: string, text: string, author = "u1") => ({ id, role: "user", author, authorId: author, text, createdAt: at, status: "ANSWERED", cursor: 9, planRevision: 1 });
const task = (fence: number, id: string) => ({
  task: { id, projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: at, updatedAt: at },
  revision: null, planning: null, canManage: true, pullRequests: [],
  execution: { id: "e1", steps: [{ id: "s1", title: "Build", attempts: [{ fence, state: "RUNNING", startedAt: at }] }] },
  time: { agentMs: 0, agentStatus: "running", calendarMs: 0, running: true, started: true },
}) as unknown as TaskDetail;

/** The server of all chats, the task's one as `kind`; `net.up` false: nothing gets through. */
function world(kind: "question" | "note" = "question") {
  const net = { up: true, fence: 1, me: owner as typeof owner | null, news: [] as (ReturnType<typeof message> & { requestKey?: string })[], posts: [] as { text: string; requestKey: string; attachments?: string[] }[],
    /** Where they went, and the files waiting in the plan chat. */
    urls: [] as string[], files: [] as object[],
    /** The next post arrives, and its answer is lost. */
    loseAnswer: false, refuse: undefined as (() => Response) | undefined };
  const when = (answer: () => Response | Promise<Response>) => () => (net.up ? answer() : HttpResponse.error());
  const post = (path: string, wrap: (m: object) => object) =>
    http.post(path, async ({ request }) => {
      if (!net.up) return HttpResponse.error();
      const m = (await request.json()) as (typeof net.posts)[number];
      net.posts.push(m);
      net.urls.push(new URL(request.url).pathname);
      if (net.refuse) return net.refuse();
      net.files = net.files.filter((f) => !m.attachments?.includes((f as { id: string }).id));
      // The server stores what a person can see (KIN-620) and gives the author their request key back.
      if (!net.news.some((x) => x.id === m.requestKey)) {
        net.news.push({ ...message(m.requestKey, m.text.replaceAll("\u200b", "").replaceAll("\u2003", " ")), requestKey: m.requestKey });
      }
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
    http.get("/api/tasks/:id", ({ params }) => when(() => json(task(net.fence, String(params.id))))()),
    http.get("/api/tasks/:id/talk", when(() => json({ kind, maxMessageChars: 4000, hour: { used: 0, max: 30 } }))),
    http.get("/api/tasks/:id/chat", when(() => json({ messages: kind === "question" ? net.news : [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 }))),
    http.get("/api/tasks/:id/discussion", when(() => json({ messages: net.news, canWrite: true, inFlight: false, used: 0, hasSession: true,
      drafts: net.files, attachmentLimits: { maxFileBytes: 1000, maxFiles: 3, maxMessageBytes: 3000 },
      limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 } }))),
    http.get("/api/tasks/:id/notes", when(() => json({ notes: (kind === "note" ? net.news : []).map((m) => ({ ...m, read: null })), canWrite: true, maxMessageChars: 4000 }))),
    http.get("/api/projects/:id/orchestrator/messages", when(() => json({ messages: [...net.news].reverse(), nextBefore: 0 }))),
    http.get("/api/projects/:id/orchestrator/actions", when(() => json({ actions: [], nextBefore: 0 }))),
    http.get("/api/projects/:id/orchestrator/live", when(() => json({ running: false }))),
    post("/api/tasks/:id/talk/messages", (m) => (kind === "note" ? { kind, note: { ...m, read: null } } : { kind, question: { message: m, wait: null } })),
    post("/api/tasks/:id/discussion/messages", (m) => m),
    post("/api/projects/:id/orchestrator/messages", (m) => m),
  );
  return net;
}

/** `show(ui)`: other props for the same screen, without mounting it anew. */
async function mount(ui: ReactElement, lng: Locale = "en") {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng });
  await loadFullCatalogue(i18n);
  const all = (x: ReactElement) => (
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>{x}</MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>
  );
  const view = render(all(ui));
  return { ...view, show: (x: ReactElement | null) => view.rerender(all(x ?? <></>)) };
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

const chats: { name: string; label: string; send?: string; ui: (id?: string) => ReactElement; moves: boolean }[] = [
  { name: "task's chat, a question", label: "Message about the task", send: "Ask", ui: (id = "1") => <TaskFeed taskId={`t${id}`} userId="u1" as="screen" />, moves: false },
  { name: "plan chat", label: "Message to the agent", ui: (id = "1") => <DiscussionPanel taskId={`t${id}`} currentRevision={1} />, moves: true },
  { name: "project chat", label: "Message to the orchestrator", ui: (id = "1") => <ProjectChat projectId={`p${id}`} userId="u1" />, moves: true },
  { name: "task's chat, an instruction", label: "Message about the task", send: "Instruct", ui: (id = "1") => <TaskFeed taskId={`t${id}`} userId="u1" as="screen" />, moves: true },
];

describe.each(chats)("the $name without a network (KIN-581)", (c) => {
  const box = () => screen.findByRole("textbox", { name: c.label });
  const send = async (text: string) => {
    const user = userEvent.setup();
    await fill(user, await box(), text);
    await user.click(screen.getByRole("button", { name: c.send ?? "Send" }));
  };

  it("keeps the message in the list and sends it exactly once when the network is back", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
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
    const net = world(c.send === "Instruct" ? "note" : "question");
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
    const net = world(c.send === "Instruct" ? "note" : "question");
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

  // KIN-620: the stored text is not the typed one; only the key tells that it is the same message.
  it("knows a message that arrived although the server cleaned its text", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
    await mount(c.ui());
    await box();
    net.loseAnswer = true;
    await send("zero\u200bwidth and\u2003em");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    net.fence = 2;
    await restore(net);
    await waitFor(() => expect(net.posts).toHaveLength(2));
    await waitFor(() => expect(waits()).not.toBeInTheDocument());
    expect(lines()).toHaveLength(1);
  });

  it("is a draft after a reload, with its key, and does not go by itself", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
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
    await userEvent.click(screen.getByRole("button", { name: c.send ?? "Send" }));
    await waitFor(() => expect(net.posts).toHaveLength(2));
    expect(net.posts[1]!.requestKey).toBe(net.posts[0]!.requestKey);
  });

  it("goes while another screen is open, once", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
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
    const net = world(c.send === "Instruct" ? "note" : "question");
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
    const net = world(c.send === "Instruct" ? "note" : "question");
    await mount(c.ui());
    await box();
    await lose(net);
    await send("stop that");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    net.fence = 2;
    if (c.send !== "Instruct") net.news.push(message("m5", "done, what next?", "u2"));
    await restore(net);
    expect(await screen.findByText(/things have changed here/, { ignore: "output" })).toBeInTheDocument();
    expect(net.posts).toEqual([]);
    await userEvent.click(within(lines().at(-1)!).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(net.posts.map((p) => p.text)).toEqual(["stop that"]));
  });

  it("says why the server refused it, and takes no second message meanwhile", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
    await mount(c.ui());
    await box();
    await lose(net);
    await send("first");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    await send("second");
    expect(await screen.findByText("One message at a time: the one above has not gone yet.")).toBeInTheDocument();
    expect(await box()).toHaveValue("second");
    net.refuse = () => apiError(403, "forbidden");
    await restore(net);
    expect(await screen.findByText(/^Not sent\. /, { ignore: "output" })).toBeInTheDocument();
    expect(await box()).toHaveValue("second");
    await settle();
    expect(net.posts).toHaveLength(1);
  });

  it("goes where it was written, whatever the screen shows by then", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
    const view = await mount(c.ui());
    await box();
    await view.show(c.ui("2")); // read before, as on a visit
    await box();
    view.show(c.ui());
    await box();
    await lose(net);
    await send("for the first one");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    view.show(c.ui("2"));
    await waitFor(() => expect(waits()).not.toBeInTheDocument());
    await restore(net);
    await waitFor(() => expect(net.urls).toHaveLength(1));
    expect(net.urls[0]).toMatch(/\/[tp]1\//);
  });

  it("says that a try without an answer may have arrived, on the line and after Cancel", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
    await mount(c.ui());
    await box();
    net.loseAnswer = true;
    await send("lost");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    expect(screen.getByText("An earlier try may already have arrived.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(await screen.findByText(/^This message may already have arrived/, { ignore: "output" })).toBeInTheDocument();
    await userEvent.clear(await box());
    await waitFor(() => expect(screen.queryByText(/may already have arrived/)).not.toBeInTheDocument());
  });

  it("does not say so of one that never went", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
    await mount(c.ui());
    await box();
    await lose(net);
    await send("never went");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    expect(screen.queryByText(/may already have arrived/)).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByText(/may already have arrived/)).not.toBeInTheDocument();
  });

  it("does not write a secret that waits to the device", async () => {
    const net = world(c.send === "Instruct" ? "note" : "question");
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

it("keeps waiting while a gateway answers for the server, and tries again by itself with the same key (KIN-581)", async () => {
  const net = world();
  await mount(<ProjectChat projectId="p1" userId="u1" />);
  const user = userEvent.setup();
  await fill(user, await screen.findByRole("textbox"), "patience");
  await lose(net);
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(waits()).toBeInTheDocument());
  net.refuse = () => new Response("Bad gateway", { status: 502 });
  await restore(net);
  await waitFor(() => expect(net.posts).toHaveLength(1));
  await waitFor(() => expect(waits()).toBeInTheDocument());
  net.refuse = undefined;
  await waitFor(() => expect(net.posts).toHaveLength(2), { timeout: 4500 });
  expect(net.posts[1]!.requestKey).toBe(net.posts[0]!.requestKey);
  await waitFor(() => expect(waits()).not.toBeInTheDocument());
}, 15_000);

it("holds the message and asks once another tab took its words over (KIN-581)", async () => {
  const net = world();
  await mount(<ProjectChat projectId="p1" userId="u1" />);
  const user = userEvent.setup();
  await fill(user, await screen.findByRole("textbox"), "first version");
  await lose(net);
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(waits()).toBeInTheDocument());
  const key = Object.keys(localStorage).find((k) => k.includes("/waiting#"))!;
  const taken = JSON.stringify({ ...(JSON.parse(localStorage.getItem(key)!) as object), taken: true });
  localStorage.setItem(key, taken); // what the other tab's field does as it comes up (takeLeft)
  act(() => void window.dispatchEvent(new StorageEvent("storage", { key, newValue: taken })));
  expect(await screen.findByText(/^Another tab has this message/, { ignore: "output" })).toBeInTheDocument();
  expect(screen.getByRole("textbox")).toHaveValue("");
  await restore(net);
  await settle();
  expect(net.posts).toEqual([]);
  await user.click(within(lines().at(-1)!).getByRole("button", { name: "Send" }));
  await waitFor(() => expect(net.posts.map((p) => p.text)).toEqual(["first version"]));
});

it("does not send a taken message either when the other tab's word did not come through (KIN-581)", async () => {
  const net = world();
  await mount(<ProjectChat projectId="p1" userId="u1" />);
  const user = userEvent.setup();
  await fill(user, await screen.findByRole("textbox"), "first version");
  await lose(net);
  await user.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(waits()).toBeInTheDocument());
  const key = Object.keys(localStorage).find((k) => k.includes("/waiting#"))!;
  localStorage.setItem(key, JSON.stringify({ ...(JSON.parse(localStorage.getItem(key)!) as object), taken: true }));
  await restore(net);
  expect(await screen.findByText(/^Another tab has this message/, { ignore: "output" })).toBeInTheDocument();
  expect(net.posts).toEqual([]);
});

describe("a file of the plan chat (KIN-581)", () => {
  const file = { id: "a1", name: "notes.md", size: 30, kind: "text", contentType: "text/plain", createdAt: at };
  const plan = <DiscussionPanel taskId="t1" currentRevision={1} />;
  const say = async (text: string) => {
    const user = userEvent.setup();
    await fill(user, await screen.findByRole("textbox"), text);
    await user.click(screen.getByRole("button", { name: "Send" }));
  };

  it("sent while the chat was closed is not in the field again, and the next message goes without it", async () => {
    const net = world();
    net.files = [file];
    const view = await mount(plan);
    await screen.findByText("notes.md");
    await lose(net);
    await say("see the file");
    await waitFor(() => expect(waits()).toBeInTheDocument());
    view.show(null);
    await restore(net);
    await waitFor(() => expect(net.posts).toHaveLength(1));
    expect(net.posts[0]!.attachments).toEqual(["a1"]);
    await act(() => new Promise((r) => setTimeout(r, 50)));
    view.show(plan);
    await waitFor(() => expect(lines()).toHaveLength(1));
    expect(screen.queryByText("notes.md")).not.toBeInTheDocument();
    await say("and the next");
    await waitFor(() => expect(net.posts).toHaveLength(2));
    expect(net.posts[1]!.attachments).toBeUndefined();
  });

  it("sent from another tab leaves this field with the next read", async () => {
    const net = world();
    net.files = [file];
    const view = await mount(plan);
    await screen.findByText("notes.md");
    net.files = [];
    view.show(null);
    view.show(plan);
    await waitFor(() => expect(screen.queryByText("notes.md")).not.toBeInTheDocument());
  });
});

// KIN-684: on the task page the field stands behind "Reply to the plan", but never what is begun, waits or was attached.
describe("the reply to the plan, on demand", () => {
  const ui = <DiscussionPanel taskId="t1" currentRevision={1} onDemand />;
  const reply = () => screen.queryByRole("button", { name: "Reply to the plan" });
  const field = () => screen.findByRole("textbox", { name: "Message to the agent" });
  const write = async (text: string) => {
    await userEvent.click(await screen.findByRole("button", { name: "Reply to the plan" }));
    await fill(userEvent.setup(), await field(), text);
  };

  it("opens by itself with the words that were begun", async () => {
    world();
    const view = await mount(ui);
    await write("half a thought");
    view.show(null);
    expect(screen.queryByRole("textbox")).toBeNull();
    view.show(ui);
    expect(await field()).toHaveValue("half a thought");
    expect(reply()).toBeNull();
  });

  it("opens by itself with a file that was attached", async () => {
    const net = world();
    net.files = [{ id: "f1", name: "shot.png", size: 10, contentType: "image/png", kind: "image", createdAt: at }];
    await mount(ui);
    expect(await field()).toHaveValue("");
    expect(reply()).toBeNull();
  });

  it("opens by itself while a message waits for the network", async () => {
    const net = world();
    const view = await mount(ui);
    await write("later");
    await lose(net);
    await userEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(waits()).toBeInTheDocument());
    net.up = true; // the thread can be read again; nothing was told of it yet
    view.show(null);
    view.show(ui);
    expect(await field()).toHaveValue("");
    expect(reply()).toBeNull();
  });
});
