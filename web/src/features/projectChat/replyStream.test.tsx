// KIN-703: the orchestrator's answer appears while it is written (live `reply`, KIN-700) and gives way to the stored line.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { OrchestratorLive, ProjectChatMessage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { gatherRun } from "./api";
import { OrchestratorChat } from "./OrchestratorChat";

const at = "2026-12-28T10:00:00Z";
const line = (id: string, cursor: number, role: ProjectChatMessage["role"], text: string, over: Partial<ProjectChatMessage> = {}): ProjectChatMessage =>
  ({ id, cursor, role, text, createdAt: at, ...over });
const live = (over: Partial<OrchestratorLive>): OrchestratorLive => ({ runId: "r1", state: "running", running: true, toolsNext: 0, ...over });
const part = (text: string, from = 0): OrchestratorLive["reply"] => ({ text, from, next: from + new TextEncoder().encode(text).length });

describe("gatherRun reply (KIN-703)", () => {
  it("appends what follows the cursor and replaces when the reply began anew", () => {
    const a = gatherRun(undefined, live({ reply: part("Hello ") }), 1);
    const b = gatherRun(a, live({ reply: part("world", 6) }), 1);
    expect(b.reply?.text).toBe("Hello world");
    expect(b.replyAfter).toBe(11);
    const c = gatherRun(b, live({ reply: part("Anew", 12) }), 1);
    expect(c.reply?.text).toBe("Anew");
  });

  it("starts another run from nothing", () => {
    const a = gatherRun(undefined, live({ reply: part("old") }), 1);
    const b = gatherRun(a, live({ runId: "r2" }), 3);
    expect(b.reply).toBeUndefined();
    expect(b.replyAfter).toBe(0);
  });

  it("keeps the words of an answered run for the stored line, drops them on stop, failure and when there are none", () => {
    const a = gatherRun(undefined, live({ reply: part("Done") }), 1);
    expect(gatherRun(a, live({ state: "answered", running: false }), 2).reply).toMatchObject({ text: "Done", base: 1 });
    expect(gatherRun(a, live({ state: "stopped", running: false }), 1).reply).toBeUndefined();
    expect(gatherRun(a, live({ state: "failed", running: false }), 1).reply).toBeUndefined();
    expect(gatherRun(a, live({}), 1).reply).toBeUndefined();
  });
});

const question = line("m1", 1, "user", "Plan it", { authorId: "u1", createdAt: new Date().toISOString() });

/** A chat whose server is a variable: `set` changes it and reads again. */
async function show(lng: Locale = "en", first: OrchestratorLive = live({}), hold?: { chat: () => Promise<void>; live: () => Promise<void> }) {
  const now = { live: first, messages: [question], asked: [] as (string | null)[] };
  const base = "/api/projects/p1/orchestrator";
  server.use(
    http.get(`${base}/messages`, async () => {
      await hold?.chat();
      return json({ nextBefore: 0, messages: [...now.messages].reverse() });
    }),
    http.get(`${base}/actions`, () => json({ nextBefore: 0, actions: [] })),
    http.get(`${base}/live`, async ({ request }) => {
      await hold?.live();
      now.asked.push(new URL(request.url).searchParams.get("replyAfter"));
      return json(now.live);
    }),
    http.get("/api/blockers", () => json({ generatedAt: at, blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
    http.get("/api/projects", () => json([{ id: "p1", name: "Shop", myRole: "owner" }])),
  );
  const i18n = await createI18n({ lng });
  await loadFullCatalogue(i18n);
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter><OrchestratorChat projectId="p1" userId="u1" /></MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  // The query tells its readers on a later tick: waited for here.
  const read = (key: "project-live" | "project-chat") => act(async () => {
    await client.refetchQueries({ queryKey: [key, "p1"] });
    await new Promise((done) => setTimeout(done, 10));
  });
  if (!hold) await within(await screen.findByRole("log")).findByText("Plan it");
  return { view, now, read, client, log: () => screen.getByRole("log") };
}

describe("streamed answer in the chat (KIN-703)", () => {
  it("grows as Markdown, asking after what it has, and does not read the parts out", async () => {
    const { view, now, read, log } = await show("en", live({ reply: part("**Bold** start") }));
    expect((await within(log()).findByText("Bold")).tagName).toBe("STRONG");
    now.live = live({ reply: part(" and more", 14) });
    await read("project-live");
    expect(log()).toHaveTextContent("Bold start and more");
    expect(now.asked.at(-1)).toBe("14");
    expect(log()).toHaveAttribute("aria-live", "off");
    for (const said of view.container.querySelectorAll("output")) expect(said).not.toHaveTextContent("Bold");
    await expectAccessible(view.container);
  });

  it("holds an unfinished table back and draws an unfinished code block as code", async () => {
    const head = "Here:\n\n| Area | State |\n";
    const { now, read, log } = await show("en", live({ reply: part(head) }));
    await within(log()).findByText("Here:");
    expect(log()).not.toHaveTextContent("Area");
    now.live = live({ reply: part("|---|---|\n| api | done |\n\n```go\nfunc main() {", head.length) });
    await read("project-live");
    expect(within(log()).getByRole("table")).toHaveTextContent("api");
    expect(log().querySelector("pre code")).toHaveTextContent("func main() {");
  });

  it("stays until the stored answer is here, which replaces it without a second copy", async () => {
    const { now, read, log } = await show("en", live({ reply: part("The whole answer.") }));
    await within(log()).findByText("The whole answer.");
    await read("project-live"); // as the poll does: by now the chat has been read, and the words know what is older
    now.live = live({ state: "answered", running: false });
    await read("project-live");
    expect(within(log()).getAllByText("The whole answer.")).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
    now.messages = [question, line("m2", 2, "assistant", "The whole answer.")];
    await read("project-chat");
    await waitFor(() => expect(log().querySelectorAll(".message-agent")).toHaveLength(1));
    expect(within(log()).getAllByText("The whole answer.")).toHaveLength(1);
    expect(log().querySelector("[aria-busy]")).toBeNull();
  });

  it("shows the words of a run when the chat read before it was old and lacked an earlier answer", async () => {
    const { now, read, log } = await show("en", live({ runId: "r2", reply: part("Second answer") }));
    await within(log()).findByText("Second answer");
    // The run before had ended while nobody was looking: its answer arrives after the words of this one were first read.
    now.messages = [question, line("m2", 2, "assistant", "First answer")];
    await read("project-chat");
    await read("project-live");
    expect(within(log()).getByText("First answer")).toBeInTheDocument();
    expect(within(log()).getByText("Second answer")).toBeInTheDocument();
  });

  it("shows one copy when the chat is first read, answer and all, while the words are on their way", async () => {
    let asked!: () => void;
    let release!: () => void;
    const liveAsked = new Promise<void>((done) => (asked = done));
    const held = new Promise<void>((done) => (release = done));
    let first = true;
    const { now, read, client, log } = await show("en", live({ reply: part("Only once.") }), {
      chat: () => liveAsked,
      live: () => {
        asked();
        if (!first) return Promise.resolve();
        first = false;
        return held;
      },
    });
    now.messages = [question, line("m2", 2, "assistant", "Only once.")];
    await waitFor(() => expect(client.getQueryData(["project-chat", "p1"])).toBeDefined());
    release();
    await waitFor(() => expect(client.getQueryData(["project-live", "p1"])).toBeDefined());
    now.live = live({ state: "answered", running: false });
    await read("project-live");
    await within(await screen.findByRole("log")).findByText("Plan it");
    expect(within(log()).getAllByText("Only once.")).toHaveLength(1);
  });

  // The server cannot say "running" once the answer can be read (db.AtCommit holds the runs' lock over the commit).
  it("shows one copy when the stored answer comes before the run is said to be over", async () => {
    const { now, read, log } = await show("en", live({ reply: part("Early answer.") }));
    await within(log()).findByText("Early answer.");
    await read("project-live"); // as the poll does: by now the chat has been read, and the words know what is older
    now.messages = [question, line("m2", 2, "assistant", "Early answer.")];
    await read("project-chat");
    expect(within(log()).getAllByText("Early answer.")).toHaveLength(1);
  });

  it.each(["stopped", "failed"] as const)("takes the words away when the run is %s", async (state) => {
    const { now, read, log } = await show("en", live({ reply: part("Half a sentence") }));
    await within(log()).findByText("Half a sentence");
    now.live = live({ state, running: false });
    await read("project-live");
    await waitFor(() => expect(log()).not.toHaveTextContent("Half a sentence"));
  });

  it("takes the words away at the tap on Stop", async () => {
    const { now, log } = await show("en", live({ reply: part("Half a sentence") }));
    server.use(http.post("/api/projects/p1/orchestrator/stop", () => {
      now.live = live({ state: "stopped", running: false });
      return json(line("s1", 2, "system", "Stopped"));
    }));
    await within(log()).findByText("Half a sentence");
    await userEvent.click(screen.getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(log()).not.toHaveTextContent("Half a sentence"));
  });

  it("asks from the start for another run", async () => {
    const { now, read, log } = await show("en", live({ reply: part("First run") }));
    await within(log()).findByText("First run");
    now.live = live({ runId: "r2", reply: part("Second run") });
    now.asked.length = 0;
    await read("project-live");
    expect(now.asked).toEqual(["9", "0"]);
    expect(log()).toHaveTextContent("Second run");
    expect(log()).not.toHaveTextContent("First run");
  });

  it("is as before without any words", async () => {
    const { log } = await show("en");
    await within(log()).findByRole("button", { name: "Stop" });
    expect(log().querySelector(".message-agent .md")).toBeNull();
    expect(log().querySelectorAll(".message-agent .message-meta")).toHaveLength(0);
  });

  it("works in Russian", async () => {
    const { log } = await show("ru", live({ reply: part("Ответ пишется") }));
    await within(log()).findByText("Ответ пишется");
    expect(screen.getByRole("button", { name: "Остановить" })).toBeInTheDocument();
  });
});
