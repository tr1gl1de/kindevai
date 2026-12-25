// KIN-658: from a task back to the chats; the place in a chat is kept; no panel that comes in late; the tracker-tools word.
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DiscussionMessage, TaskDetail } from "../../api/types";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { noticeText } from "../planDiscussion/DiscussionPanel";

const at = "2026-12-16T10:00:00Z";
const shop = { id: "p1", slug: "shop", name: "Shop", myRole: "project_admin", createdAt: at, members: [] };
const admin = { id: "u2", login: "ann", role: "member", mustChangePassword: false };
const task = {
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: at, updatedAt: at },
  revision: null, planning: null, canManage: true, canWork: true, canMergeWithoutCI: false, execution: null, pullRequests: [],
  time: { agentMs: 0, agentStatus: "complete", calendarMs: 0, running: false, started: false },
} as unknown as TaskDetail;

let restore = () => {};
afterEach(() => {
  restore();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

describe("the ways between the chats", () => {
  it("lead from a task to its project's chat and to the main chat", async () => {
    restore = stubViewport(390);
    sessionStorage.setItem("kindevai.shell", "ide");
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([shop])),
      http.get("/api/projects/p1", () => json(shop)),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
      http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
      http.get("/api/tasks/t1", () => json(task)),
    );
    await renderApp("/tasks/t1");
    const ways = await screen.findByRole("navigation", { name: "Chats" }, { timeout: 15_000 });
    expect(within(ways).getByRole("link", { name: "Project chat" })).toHaveAttribute("href", "/projects/p1/chat");
    expect(within(ways).getByRole("link", { name: "Main chat" })).toHaveAttribute("href", "/");
  });

  it("find the main chat where it was read", async () => {
    restore = stubViewport(390);
    // jsdom lays nothing out: a log 1000 tall in a 200 tall box, whose place is what was set.
    const places = new WeakMap<Element, number>();
    const log = (el: Element) => el.getAttribute("role") === "log";
    vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(function (this: Element) { return log(this) ? 1000 : 0; });
    vi.spyOn(Element.prototype, "clientHeight", "get").mockImplementation(function (this: Element) { return log(this) ? 200 : 0; });
    vi.spyOn(Element.prototype, "scrollTop", "get").mockImplementation(function (this: Element) { return places.get(this) ?? 0; });
    vi.spyOn(Element.prototype, "scrollTop", "set").mockImplementation(function (this: Element, v: number) { places.set(this, v); });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([shop])),
      http.get("/api/orchestrator/messages", () => json({ nextBefore: 0, messages: [{ id: "m1", cursor: 1, role: "assistant", text: "Here.", createdAt: at }] })),
    );
    await renderApp("/");
    const read = await screen.findByRole("log", {}, { timeout: 15_000 });
    fireEvent.wheel(read);
    read.scrollTop = 120;
    fireEvent.scroll(read);
    const user = userEvent.setup();
    const tabs = screen.getByRole("navigation", { name: "Main" });
    await user.click(within(tabs).getByRole("link", { name: "Tasks" }));
    await waitFor(() => expect(screen.queryByRole("log")).toBeNull());
    await user.click(within(tabs).getByRole("link", { name: "Chat" }));
    await waitFor(() => expect(screen.getByRole("log").scrollTop).toBe(120));
  });
});

describe("the frame of a project's admin on a computer", () => {
  it("is drawn once, with the chat's panel already in it, not before the projects are known", async () => {
    restore = stubViewport(1440);
    sessionStorage.setItem("kindevai.shell", "ide");
    server.use(
      http.get("/api/auth/me", () => json(admin)),
      http.get("/api/projects", async () => {
        await delay(150);
        return json([shop]);
      }),
    );
    const { container } = await renderApp("/");
    // The first frame that is drawn has the panel: it does not come in beside a page already there.
    let without = 0;
    const watch = new MutationObserver(() => {
      if (container.querySelector(".workbench") && !container.querySelector("#wb-right")) without++;
    });
    watch.observe(container, { subtree: true, childList: true });
    expect(await screen.findByRole("complementary", { name: "Task panel" }, { timeout: 15_000 })).toBeInTheDocument();
    watch.disconnect();
    expect(without).toBe(0);
  });
});

describe("the agent without tracker tools", () => {
  it.each([["en", /without tracker tools/], ["ru", /без инструментов трекера/]] as const)("is said in %s", async (lng, words) => {
    const i18n = await createI18n({ lng });
    await loadFullCatalogue(i18n);
    expect(noticeText(i18n.t, { notice: "tracker_tools_off", text: "server's English" } as DiscussionMessage)).toMatch(words);
  });
});
