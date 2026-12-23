// KIN-422: an interrupt stops what the person confirmed, when they confirmed it: never later by itself, never something else.
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { checkConnection } from "../../api/connection";
import type { TaskDetail } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill } from "../../test/render";
import { feedTask, renderFeed, talkOf } from "../../test/taskFeed";
import { SETTLE_MS } from "../../ui/settle";
import { kept } from "../request/forget";
import type { Talk, TalkStop } from "./api";
import type { AgentNote } from "./notesApi";

const at = "2026-12-16T10:00:00Z";
interface Post { as: string; text: string; requestKey: string; stops?: { stepId: string; fence: number }[] }

/** A server that keeps the rule of workflow/app/talk.go: the same key gives the note back, other attempts are refused. */
function world() {
  const net = { up: true, fence: 1, runs: true, title: "Billing API", posts: [] as Post[], notes: [] as AgentNote[], stopped: [] as number[], lose: undefined as "before" | "after" | undefined };
  const stops = (): TalkStop[] => (net.runs ? [{ stepId: "s1", fence: net.fence, title: net.title }] : []);
  const talk = (): Talk => talkOf({ kind: "note", modes: [
    { kind: "question", maxMessageChars: 4000 }, { kind: "note", maxMessageChars: 1000 },
    { kind: "interrupt", maxMessageChars: 1000, ...(net.runs ? { stops: stops() } : { because: "nothing" }) }] });
  const when = (answer: () => Response) => () => (net.up ? answer() : HttpResponse.error());
  const detail = () => feedTask({ canManage: true, task: { state: "RUNNING" }, execution: { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: at, finishedAt: null, summary: "",
    agentTime: { ms: 0, status: "running" }, steps: [{ id: "s1", key: "api", title: net.title, repository: "acme/api", dependsOn: [], state: net.runs ? "RUNNING" : "READY", fence: net.fence, report: "",
      agentTime: { ms: 0, status: "running" }, attempts: [{ number: net.fence, runnerId: "r1", fence: net.fence, state: net.runs ? "RUNNING" : "FAILED", startedAt: at, finishedAt: null, agent: "claude" }] }] } } as unknown as Partial<Omit<TaskDetail, "task">>);
  const start = async () => {
    const view = await renderFeed(detail());
    server.use(
      http.get("/api/health", when(() => json({ status: "ok", version: "t" }))),
      http.get("/api/auth/session", when(() => json({ authenticated: true, user: owner }))),
      http.get("/api/tasks/t1", when(() => json(detail()))),
    );
    return view;
  };
  server.use(
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/talk", when(() => json(talk()))),
    http.get("/api/tasks/t1/notes", when(() => json({ canWrite: true, maxMessageChars: 1000, notes: net.notes }))),
    http.post("/api/tasks/t1/talk/messages", async ({ request }) => {
      if (!net.up) return HttpResponse.error();
      const m = (await request.json()) as Post;
      net.posts.push(m);
      if (net.lose === "before") {
        net.lose = undefined;
        net.up = false;
        return HttpResponse.error();
      }
      const before = net.notes.find((n) => n.requestKey === m.requestKey);
      if (before) return json({ kind: "note", note: before });
      if (!net.runs) return HttpResponse.json({ error: "talk_moved", message: "x", now: "note" }, { status: 409 });
      if (m.stops?.length !== 1 || m.stops[0]!.fence !== net.fence) return HttpResponse.json({ error: "talk_moved", message: "x", now: "interrupt", stops: stops() }, { status: 409 });
      const note: AgentNote = { id: m.requestKey, author: "u1", text: m.text, createdAt: at, requestKey: m.requestKey, read: null };
      net.notes = [...net.notes, note];
      net.stopped.push(net.fence);
      if (net.lose === "after") {
        net.lose = undefined;
        net.up = false;
        return HttpResponse.error();
      }
      return json({ kind: "interrupt", note, interrupted: { status: "stopping", steps: ["api"] } }, 202);
    }),
  );
  return { net, start };
}

const box = () => screen.findByRole("textbox", { name: "Message about the task" });
const settle = () => act(async () => void (await checkConnection()));
const online = async (net: { up: boolean }, up: boolean) => {
  net.up = up;
  await settle();
};
const words = "Use the bills table";
const user = userEvent.setup();
const press = () => user.click(screen.getByRole("button", { name: "Interrupt" }));
const write = async () => {
  await box();
  await user.click(screen.getByRole("radio", { name: "Interrupt" }));
  await fill(user, await box(), words);
};
const dialog = () => screen.findByRole("alertdialog", { name: "Interrupt the agent" });
const confirm = async () => user.click(within(await dialog()).getByRole("button", { name: "Interrupt and pass it on" }));
const nothingWaits = () => {
  expect(screen.queryByText("Waiting for the network", { ignore: "output" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Send" })).toBeNull();
};

describe("an interrupt without a network (KIN-422)", () => {
  it.each([["the same attempt", 1], ["another attempt", 2]])("does not wait: the words stay and the field says why; back online with %s nothing goes by itself", async (_, fence) => {
    const { net, start } = world();
    const { container } = await start();
    await write();
    await online(net, false);
    await press();
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent: no network. An interrupt does not wait for one.");
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(await box()).toHaveValue(words);
    nothingWaits();
    await expectAccessible(container);
    net.fence = fence;
    await online(net, true);
    await settle();
    expect(net.posts).toEqual([]);
    expect(await box()).toHaveValue(words);
    await press();
    await confirm();
    await waitFor(() => expect(net.stopped).toEqual([fence]));
    await waitFor(async () => expect(await box()).toHaveValue(""));
  });

  it("a network that goes while the question is open: nothing waits, the words stay", async () => {
    const { net, start } = world();
    await start();
    await write();
    await press();
    await dialog();
    await online(net, false);
    await confirm();
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent: no network.");
    await online(net, true);
    await settle();
    expect(net.posts).toEqual([]);
    expect(await box()).toHaveValue(words);
  });

  it("a connection lost midway, the interrupt had arrived: its key among the stored notes says so, and nothing is sent again", async () => {
    const { net, start } = world();
    await start();
    await write();
    net.lose = "after";
    await press();
    await confirm();
    expect(await screen.findByText(/^This message may already have arrived/, { ignore: "output" })).toBeInTheDocument();
    expect(await box()).toHaveValue(words);
    nothingWaits();
    net.fence = 2; // the agent went on in a new attempt
    await online(net, true);
    await waitFor(async () => expect(await box()).toHaveValue(""));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(net.posts).toHaveLength(1);
    expect(net.stopped).toEqual([1]);
    expect(screen.getByRole("radio", { name: "Instruct" })).toBeChecked();
  });

  it("a connection lost midway, the interrupt had not arrived: it is asked about anew, with what runs by then, under its key", async () => {
    const { net, start } = world();
    await start();
    await write();
    net.lose = "before";
    await press();
    await confirm();
    await screen.findByText(/^This message may already have arrived/, { ignore: "output" });
    net.fence = 2;
    net.title = "Billing API again";
    // The same words under another key are another message.
    net.notes = [{ id: "n9", author: "u1", text: words, createdAt: at, requestKey: "another-key", read: null }];
    await online(net, true);
    await waitFor(() => expect(screen.getAllByRole("article").some((x) => x.textContent!.includes(words))).toBe(true));
    await settle();
    expect(net.posts).toHaveLength(1);
    expect(await box()).toHaveValue(words);
    nothingWaits();
    await waitFor(async () => expect(await screen.findByText(/The agent works on “Billing API again”/)).toBeInTheDocument());
    await press();
    expect(net.posts).toHaveLength(1);
    await confirm();
    await waitFor(() => expect(net.stopped).toEqual([2]));
    expect(net.posts[1]!.requestKey).toBe(net.posts[0]!.requestKey);
  });

  it.each([["had arrived", "after", ""], ["had not arrived", "before", words]] as const)("a reload in between, the interrupt %s", async (_, lose, left) => {
    const { net, start } = world();
    await start();
    await write();
    net.lose = lose;
    await press();
    await confirm();
    await screen.findByText(/^This message may already have arrived/, { ignore: "output" });
    cleanup();
    kept.clear();
    await online(net, true);
    await start();
    await screen.findByRole("radio", { name: "Interrupt" });
    await waitFor(async () => expect(await box()).toHaveValue(left));
    await settle();
    expect(net.posts).toHaveLength(1);
    if (!left) return;
    expect(screen.getByRole("radio", { name: "Interrupt" })).toBeChecked();
    await press();
    await dialog();
    expect(net.posts).toHaveLength(1);
  });
});

describe("an interrupt of what was confirmed (KIN-422)", () => {
  it("sends the attempts it named; when others run by then it names those and asks again", async () => {
    const { net, start } = world();
    await start();
    await write();
    await press();
    expect(within(await dialog()).getByRole("listitem")).toHaveTextContent("Billing API");
    net.fence = 2;
    net.title = "Billing API again";
    await confirm();
    await waitFor(async () => expect(within(await dialog()).getByRole("listitem")).toHaveTextContent("Billing API again"));
    expect(within(await dialog()).getByText(/^The work has changed meanwhile\. Nothing was stopped/)).toBeInTheDocument();
    expect(net.posts.map((p) => p.stops)).toEqual([[{ stepId: "s1", fence: 1 }]]);
    expect(net.stopped).toEqual([]);
    await confirm(); // the second press of a double one: not an answer to the new question
    expect(net.posts).toHaveLength(1);
    await act(() => new Promise((r) => setTimeout(r, SETTLE_MS)));
    await confirm();
    await waitFor(() => expect(net.stopped).toEqual([2]));
    await waitFor(async () => expect(await box()).toHaveValue(""));
  });

  it("stops nothing when the step has ended and nothing new runs", async () => {
    const { net, start } = world();
    await start();
    await write();
    await press();
    await dialog();
    net.runs = false;
    await confirm();
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent: the task has changed.");
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(net.stopped).toEqual([]);
    expect(net.notes).toEqual([]);
    expect(await box()).toHaveValue(words);
  });
});
