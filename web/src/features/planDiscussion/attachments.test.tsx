import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { DiscussionAttachment, DiscussionMessage, DiscussionThread, Project, TaskDetail } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const detail: TaskDetail = {
  task: { id: "t1", projectId: "p1", title: "Add login", state: "AWAITING_APPROVAL", planRevision: 1,
    createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:05:00Z" },
  revision: { number: 1, hash: "a".repeat(64), risk: "L2", summary: "Login", createdBy: "planner/claude",
    createdAt: "2026-11-24T10:04:00Z", maxParallel: 1, steps: [], contracts: [], migrations: [], tests: [], docs: [] },
  planning: null,
  execution: null,
  canManage: true,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
};
const att = (over: Partial<DiscussionAttachment>): DiscussionAttachment => ({
  id: "a1", name: "shot.png", size: 2048, contentType: "image/png", kind: "image", createdAt: "2026-11-24T10:06:00Z", ...over,
});
const base = (over: Partial<DiscussionThread> = {}): DiscussionThread => ({
  messages: [],
  limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
  canWrite: true,
  inFlight: false,
  used: 0,
  hasSession: true,
  drafts: [],
  attachmentLimits: { maxFileBytes: 1000, maxMessageBytes: 1500, maxFiles: 3 },
  ...over,
});

function page(th: () => DiscussionThread) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/tasks/t1", () => json(detail)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/discussion", () => json(th())),
  );
}

const file = (name: string, size: number, type = "text/plain") => new File([new Uint8Array(size)], name, { type });

describe("plan chat attachments", () => {
  it("checks limits before uploading, uploads, removes a draft and sends a message with attachments only", async () => {
    const state = { th: base() };
    page(() => state.th);
    let uploads = 0;
    const removed: string[] = [];
    let posted: unknown;
    server.use(
      http.post("/api/tasks/t1/discussion/attachments", async ({ request }) => {
        // jsdom's multipart body is not parsed by undici's formData(): read the part header ourselves.
        const body = await request.text();
        const name = /filename="([^"]+)"/.exec(body)?.[1] ?? "";
        const f = { name, size: name === "notes.md" ? 300 : 200 };
        uploads++;
        if (f.name === "tool.exe") return json({ error: "unsupported_type", message: "no" }, 415);
        return json(att({ id: `a${uploads}`, name: f.name, size: f.size, kind: "text", contentType: "text/plain" }), 201);
      }),
      http.delete("/api/tasks/t1/discussion/attachments/:id", ({ params }) => {
        removed.push(String(params.id));
        return new Response(null, { status: 204 });
      }),
      http.post("/api/tasks/t1/discussion/messages", async ({ request }) => {
        posted = await request.json();
        const m: DiscussionMessage = { id: "m1", role: "user", author: "u1", planRevision: 1, text: "", status: "PENDING",
          createdAt: "2026-11-24T10:07:00Z", updatedAt: "2026-11-24T10:07:00Z",
          attachments: [att({ id: "a1", name: "notes.md", size: 300, kind: "text", contentType: "text/plain" })] };
        state.th = base({ messages: [m], used: 1, inFlight: true });
        return json(m, 202);
      }),
    );
    const { container } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Attach files");
    expect(input).toHaveAccessibleDescription(/Up to 3 files/);
    await user.upload(input, [file("notes.md", 300), file("big.log", 2000), file("tool.exe", 10), file("b.txt", 200)]);
    const list = await screen.findByRole("list", { name: "Files to send" });
    expect(within(list).getByText("big.log")).toBeInTheDocument();
    expect(within(list).getByText("The file is larger than 1 kB.")).toBeInTheDocument();
    expect(await within(list).findByText("This file type is not accepted.")).toBeInTheDocument();
    await waitFor(() => expect(uploads).toBe(3)); // the oversized file never left the browser
    await expectAccessible(container);

    await user.click(within(list).getByRole("button", { name: "Remove b.txt" }));
    await waitFor(() => expect(removed).toEqual(["a3"]));
    await user.click(within(list).getByRole("button", { name: "Remove big.log" }));
    await user.click(within(list).getByRole("button", { name: "Remove tool.exe" }));

    await user.click(screen.getByRole("button", { name: "Send" }));
    await expectStatus("Message sent. The agent will answer here.");
    expect(posted).toEqual({ text: "", attachments: ["a1"], requestKey: expect.any(String) });
    expect(screen.queryByRole("list", { name: "Files to send" })).not.toBeInTheDocument();
    const log = await screen.findByRole("log", { name: "Task activity" });
    const link = await within(log).findByRole("link", { name: "notes.md" });
    expect(link).toHaveAttribute("href", "/api/tasks/t1/discussion/attachments/a1");
  });

  it("shows sent images with a preview, keeps drafts after a reload and is translated to Russian", async () => {
    const m: DiscussionMessage = { id: "m1", role: "user", author: "u1", planRevision: 1, text: "Look", status: "ANSWERED",
      createdAt: "2026-11-24T10:07:00Z", updatedAt: "2026-11-24T10:07:00Z", attachments: [att({})] };
    page(() => base({ messages: [m], used: 1, drafts: [att({ id: "d1", name: "draft.zip", kind: "archive", size: 100 })],
      attachmentLimits: { maxFileBytes: 20 << 20, maxMessageBytes: 50 << 20, maxFiles: 10 } }));
    const { container } = await renderApp("/tasks/t1", "ru");
    const log = await screen.findByRole("log", { name: "Ход работы над задачей" });
    expect(await within(log).findByRole("img", { name: "shot.png" })).toHaveAttribute("src", "/api/tasks/t1/discussion/attachments/a1");
    expect(within(log).getByText(/картинка/)).toBeInTheDocument();
    const drafts = screen.getByRole("list", { name: "Файлы к отправке" });
    expect(within(drafts).getByText("draft.zip")).toBeInTheDocument();
    expect(within(drafts).getByRole("button", { name: "Убрать draft.zip" })).toBeInTheDocument();
    expect(screen.getByLabelText("Прикрепить файлы")).toHaveAccessibleDescription(/до 20 МиБ каждый, до 50 МиБ на сообщение/);
    await expectAccessible(container);
  });

  it("shows removed files with the reason instead of a link and lets a manager delete a sent file after confirming (KIN-229)", async () => {
    const sent = (over: Partial<DiscussionMessage> = {}): DiscussionMessage => ({ id: "m1", role: "user", author: "u1", planRevision: 1,
      text: "Files", status: "ANSWERED", createdAt: "2026-11-24T10:07:00Z", updatedAt: "2026-11-24T10:07:00Z", ...over });
    const files = {
      gone: att({ id: "g1", name: "old.log", kind: "text", purgedAt: "2026-11-25T10:00:00Z", purgeReason: "task_finished" }),
      live: att({ id: "s1", name: "secret.txt", kind: "text" }),
    };
    const state = { th: base({ messages: [sent({ attachments: [files.gone, files.live] })], used: 1, canDeleteAttachments: true }) };
    page(() => state.th);
    const deleted: string[] = [];
    server.use(
      http.delete("/api/tasks/t1/discussion/attachments/:id", ({ params }) => {
        deleted.push(String(params.id));
        state.th = base({ messages: [sent({ attachments: [files.gone,
          { ...files.live, purgedAt: "2026-11-25T11:00:00Z", purgeReason: "deleted" }] })], used: 1, canDeleteAttachments: true });
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/tasks/t1");
    const log = await screen.findByRole("log", { name: "Task activity" });
    const list = await within(log).findByRole("list", { name: "Attachments" });
    expect(within(list).getByText("old.log")).toBeInTheDocument();
    expect(within(list).queryByRole("link", { name: "old.log" })).not.toBeInTheDocument();
    expect(within(list).getByText("Removed after the task finished")).toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: "Delete old.log" })).not.toBeInTheDocument();
    await userEvent.click(within(list).getByRole("button", { name: "Delete secret.txt" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Delete secret.txt?" });
    await expectAccessible(container);
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete file" }));
    await waitFor(() => expect(deleted).toEqual(["s1"]));
    expect(await within(list).findByText("Deleted by a manager")).toBeInTheDocument();
    expect(within(list).queryByRole("link", { name: "secret.txt" })).not.toBeInTheDocument();
  });

  it("offers no delete without the right and words removed files in Russian", async () => {
    const m: DiscussionMessage = { id: "m1", role: "user", author: "u1", planRevision: 1, text: "x", status: "ANSWERED",
      createdAt: "2026-11-24T10:07:00Z", updatedAt: "2026-11-24T10:07:00Z",
      attachments: [att({ id: "e1", name: "old.png", purgedAt: "2026-12-24T10:00:00Z", purgeReason: "expired" }), att({ id: "a2", name: "b.png", keepUntil: "2027-01-11T10:00:00Z" })] };
    page(() => base({ messages: [m], used: 1 }));
    await renderApp("/tasks/t1", "ru");
    const log = await screen.findByRole("log", { name: "Ход работы над задачей" });
    expect(await within(log).findByText("Удалён по сроку хранения")).toBeInTheDocument();
    expect(within(log).queryByRole("img", { name: "old.png" })).not.toBeInTheDocument();
    expect(within(log).getByRole("img", { name: "b.png" })).toBeInTheDocument();
    expect(within(log).getByText("Хранится до 11 января 2027 г.")).toBeInTheDocument(); // KIN-297
    expect(within(log).queryByRole("button", { name: /Удалить/ })).not.toBeInTheDocument();
  });

  it("uploads at most two files at once, counts quick picks together and holds the message until every file is in", async () => {
    page(() => base({ attachmentLimits: { maxFileBytes: 1000, maxMessageBytes: 100_000, maxFiles: 4 } }));
    let active = 0;
    let most = 0;
    let n = 0;
    const gate: (() => void)[] = [];
    server.use(http.post("/api/tasks/t1/discussion/attachments", async () => {
      most = Math.max(most, ++active);
      await new Promise<void>((r) => gate.push(r));
      active--;
      return json(att({ id: `q${++n}`, name: `f${n}`, kind: "text" }), 201);
    }));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Attach files");
    await act(async () => {
      fireEvent.change(input, { target: { files: [file("1", 5), file("2", 5), file("3", 5)] } });
      fireEvent.change(input, { target: { files: [file("4", 5), file("5", 5)] } }); // before any render
    });
    expect(screen.getByText("A message carries at most 4 files.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(screen.getByText("Wait until the files are uploaded, then send.")).toBeInTheDocument();
    for (let i = 0; i < 4; i++) {
      await waitFor(() => expect(gate.length).toBeGreaterThan(i));
      gate[i]?.();
    }
    expect(await screen.findByText("4 of 5 files uploaded")).toBeInTheDocument();
    expect(most).toBe(2);
    // The refused fifth file is never dropped silently.
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(screen.getByText("Some files were not accepted. Remove them, then send.")).toBeInTheDocument();
  });

  it("keeps a draft whose removal failed, treats a missing one as removed and shows drafts of another tab", async () => {
    const state = { th: base({ drafts: [att({ id: "d1", name: "one.png" }), att({ id: "d2", name: "two.png" })] }) };
    page(() => state.th);
    server.use(http.delete("/api/tasks/t1/discussion/attachments/:id", ({ params }) =>
      params.id === "d1" ? json({ error: "internal", message: "" }, 500) : json({ error: "not_found", message: "" }, 404)));
    const { client } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove one.png" }));
    expect(await screen.findByText("Could not remove the file. Try again.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Remove two.png" }));
    await waitFor(() => expect(screen.queryByText("two.png")).not.toBeInTheDocument());
    state.th = base({ drafts: [...(state.th.drafts ?? []), att({ id: "d3", name: "other-tab.png" })] });
    await act(() => client.invalidateQueries({ queryKey: ["plan-discussion", "t1"] }));
    expect(await screen.findByText("other-tab.png")).toBeInTheDocument();
    expect(screen.queryByText("two.png")).not.toBeInTheDocument(); // an older poll does not bring it back
  });

  it("takes dropped files", async () => {
    page(() => base());
    server.use(http.post("/api/tasks/t1/discussion/attachments", () => json(att({ id: "x", name: "dropped.txt", kind: "text" }), 201)));
    await renderApp("/tasks/t1");
    const zone = (await screen.findByLabelText("Attach files")).parentElement as HTMLElement;
    fireEvent.drop(zone, { dataTransfer: { files: [file("dropped.txt", 5)], types: ["Files"] } });
    expect(await screen.findByText("1 of 1 files uploaded")).toBeInTheDocument();
  });

  it("stops showing progress for a file the server refused and says why the message cannot go", async () => {
    page(() => base());
    server.use(http.post("/api/tasks/t1/discussion/attachments", () => json({ error: "unsupported_type", message: "" }, 415)));
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.upload(await screen.findByLabelText("Attach files"), file("tool.exe", 5));
    expect(await screen.findByText("This file type is not accepted.")).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(screen.getByText("Some files were not accepted. Remove them, then send.")).toBeInTheDocument();
  });
});
