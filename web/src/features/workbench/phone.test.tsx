// KIN-395: on a phone and in the Mini App the hybrid is screens one at a time: list, task, talk; the bottom bar stays.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TaskDetail } from "../../api/types";
import type { TelegramLaunch } from "../telegram/webapp";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const detail: TaskDetail = {
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: true },
} as TaskDetail;

function serve() {
  sessionStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(detail)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
    http.get("/api/tasks/t1/notes", () => json({ notes: [], canWrite: true, maxMessageChars: 1000 })),
  );
}

describe("hybrid on a phone (KIN-395)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("goes from the task to the talk as screens, with the bottom bar and no side panels", async () => {
    restore = stubViewport(390);
    serve();
    const { container } = await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    expect(screen.queryByRole("navigation", { name: "Open tasks" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "Task panel" })).toBeNull();
    await userEvent.click(await screen.findByRole("link", { name: "Talk with the agent" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Talk with the agent" })).toBeInTheDocument();
    const talk = screen.getByRole("region", { name: "Talk with the agent" });
    expect(await within(talk).findByRole("textbox", { name: "Message to the agent" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Add billing" })).toHaveAttribute("href", "/tasks/t1");
    await expectAccessible(container);
  });

  it("opens a Telegram chat link of the Mini App on the talk", async () => {
    restore = stubViewport(390);
    serve();
    const tg: TelegramLaunch = { initData: "query_id=AAQ&hash=abc", startParam: "", languageCode: "en" };
    await renderApp("/tasks/t1#chat", "en", tg);
    expect(await screen.findByRole("heading", { level: 1, name: "Talk with the agent" }, { timeout: 15_000 })).toBeInTheDocument();
  });

  // KIN-428: the task chat is a screen of its own in the Mini App, in Russian too, with the task as its way back.
  it.each([["en", "Ask the agent about the task", "Chat with the agent", "Your question to the agent"], ["ru", "Спросить агента о задаче", "Чат с агентом", "Ваш вопрос агенту"]] as const)(
    "opens the task chat as a screen in the Mini App (%s)", async (lng, open, title, field) => {
      restore = stubViewport(375);
      serve();
      const tg: TelegramLaunch = { initData: "query_id=AAQ&hash=abc", startParam: "", languageCode: lng };
      const { container } = await renderApp("/tasks/t1", lng, tg);
      await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
      expect(screen.queryByRole("tab")).toBeNull();
      await userEvent.click(await screen.findByRole("link", { name: open }));
      expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
      expect(await screen.findByRole("textbox", { name: field })).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Add billing" })).toHaveAttribute("href", "/tasks/t1");
      await expectAccessible(container);
    });

  it("sends the old ?tab=chat address of the task to the chat screen on a phone", async () => {
    restore = stubViewport(375);
    serve();
    await renderApp("/tasks/t1?tab=chat");
    expect(await screen.findByRole("heading", { level: 1, name: "Chat with the agent" }, { timeout: 15_000 })).toBeInTheDocument();
  });

  it("leads the chat's address to the desk's chat tab on a computer", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/tasks/t1/chat");
    expect(await screen.findByRole("tab", { name: "Ask the agent" }, { timeout: 15_000 })).toHaveAttribute("aria-selected", "true");
  });

  it("keeps the chat a screen in the Mini App on a wide window (no right panel there)", async () => {
    restore = stubViewport(1440);
    serve();
    const tg: TelegramLaunch = { initData: "query_id=AAQ&hash=abc", startParam: "", languageCode: "en" };
    await renderApp("/tasks/t1/chat", "en", tg);
    expect(await screen.findByRole("heading", { level: 1, name: "Chat with the agent" }, { timeout: 15_000 })).toBeInTheDocument();
  });

  it("leads the chat's address to the task page's chat tab in the classic shell", async () => {
    restore = stubViewport(390);
    serve();
    sessionStorage.setItem("kindevai.shell", "classic");
    await renderApp("/tasks/t1/chat");
    expect(await screen.findByRole("tab", { name: "Ask the agent" }, { timeout: 15_000 })).toHaveAttribute("aria-selected", "true");
  });

  it("leads the talk's address to the task on a computer, where the talk is in the right panel", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/tasks/t1/talk");
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    expect(screen.getAllByRole("region", { name: "Talk with the agent" })).toHaveLength(1);
  });
});
