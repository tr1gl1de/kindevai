import "fake-indexeddb/auto";
import { act, createEvent, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { Project, RequestLimits, TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { dropDraft, loadDraft, saveFiles, saveNow, saveText, watchDraft } from "./drafts";
import { pastedFiles } from "./files";
import { forgetDrafts, session, tidyDrafts } from "./forget";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const LIMITS: RequestLimits = { files: true, maxFileBytes: 100, maxTotalBytes: 150, maxFiles: 3, maxDescription: 40, finishedGraceSec: 3600, failedGraceSec: 604_800, maxAgeDays: 30 };
const created = (over: Partial<TaskDetail> = {}) =>
  ({
    task: { id: "t9", projectId: "p1", title: "Receipt link", state: "CREATED", planRevision: 0, createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
    revision: null, planning: null, execution: null, canManage: true, pullRequests: [], artifacts: [], files: [], canAddFiles: true,
    time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false }, ...over,
  }) as unknown as TaskDetail;

const file = (name: string, size = 10) => new File(["x".repeat(size)], name, { type: "text/plain" });

/** A panel that creates task t9, and what was sent to it. */
function panel({ limits = LIMITS, detail = created() } = {}) {
  const sent: { created: unknown[]; files: string[] } = { created: [], files: [] };
  const upload = async (request: Request, where: string) => {
    // jsdom's multipart body is not parsed by undici's formData().
    const name = /filename="([^"]+)"/.exec(await request.text())?.[1] ?? "";
    sent.files.push(`${where} ${name}`);
    return json({ id: `f${sent.files.length}`, name, size: 10, kind: "text", contentType: "text/plain", createdAt: "2026-11-24T10:00:00Z" }, 201);
  };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/tasks", () => json({ tasks: [], total: { ms: 0, status: "none" } })),
    http.get("/api/tasks/t9", () => json(detail)),
    http.get("/api/attachments/limits", () => json(limits)),
    http.post("/api/tasks", async ({ request }) => {
      sent.created.push(await request.json());
      return json(detail, 201);
    }),
    http.post("/api/tasks/t9/files", ({ request }) => upload(request, "task")),
    http.post("/api/issues/:key/attachments", ({ request, params }) => upload(request, String(params.key))),
  );
  return sent;
}

async function open(lng: "en" | "ru" = "en") {
  const view = await renderApp("/tasks?new=1", lng);
  const form = await screen.findByRole("dialog", { name: lng === "en" ? "New task" : "Новая задача" });
  await within(form).findByLabelText(lng === "en" ? "What should be done" : "Что нужно сделать");
  await waitFor(() => expect(form.querySelector("input[type=file]")).not.toBeNull());
  return { ...view, form, user: userEvent.setup() };
}
const picker = (form: HTMLElement) => form.querySelector<HTMLInputElement>("input[type=file]")!;

describe("a new task", () => {
  it("takes a title, the text and files, says what follows, and opens the task with them", async () => {
    const sent = panel();
    const { form, user } = await open();
    expect(within(form).getByLabelText("Title")).toHaveFocus();
    expect(within(form).getByText(/The agent starts only when you press “Make a plan”/)).toBeInTheDocument();
    expect(within(form).getByText(/They are deleted 1 hr after the task is finished or 7 days after it failed, and after 30 days at the latest\./)).toBeInTheDocument();
    await expectAccessible(form);
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await fill(user, within(form).getByLabelText("What should be done"), "Show the **link**.");
    await user.upload(picker(form), [file("spec.md"), file("log.txt")]);
    const list = within(form).getByRole("list", { name: "Files" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    await user.click(within(list).getByRole("button", { name: "Remove log.txt" }));
    expect(sent.created).toEqual([]); // nothing is sent before the task is
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await expectStatus("Task “Receipt link” created.");
    expect(sent).toEqual({ created: [{ projectId: "p1", title: "Receipt link", description: "Show the **link**.", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) }], files: ["task spec.md"] });
    expect(await screen.findByRole("heading", { level: 1, name: "Receipt link" })).toBeInTheDocument();
    expect(await loadDraft("u1/task")).toBeUndefined();
  });

  it("puts the files of a task with a card on the card", async () => {
    const sent = panel({ detail: created({ task: { ...created().task, issue: { provider: "local", key: "ALPHA-3" } } }) });
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await user.upload(picker(form), file("spec.md"));
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent.files).toEqual(["ALPHA-3 spec.md"]));
  });

  it("sends with Ctrl+Enter from the text, but not while an input method is choosing a word", async () => {
    const sent = panel();
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    const text = within(form).getByLabelText("What should be done");
    fireEvent.keyDown(text, { key: "Enter", ctrlKey: true, isComposing: true });
    fireEvent.keyDown(text, { key: "Enter" });
    expect(sent.created).toEqual([]);
    fireEvent.keyDown(text, { key: "Enter", ctrlKey: true });
    fireEvent.keyDown(text, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(sent.created).toHaveLength(1));
    await expectStatus("Task “Receipt link” created.");
    expect(sent.created).toHaveLength(1);
  });

  it("keeps everything when the request fails, and creates one task in the end", async () => {
    const sent = panel();
    server.use(http.post("/api/tasks", () => apiError(500, "internal"), { once: true }));
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await fill(user, within(form).getByLabelText("What should be done"), "Show it.");
    await user.upload(picker(form), file("spec.md"));
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    expect(await within(form).findByRole("alert")).toBeInTheDocument();
    expect(within(form).getByLabelText("Title")).toHaveValue("Receipt link");
    expect(within(form).getByLabelText("What should be done")).toHaveValue("Show it.");
    expect(within(form).getByText("spec.md")).toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent.files).toEqual(["task spec.md"]));
    expect(sent.created).toHaveLength(1);
  });

  it("sends every try of one submission with the same key, also after a reload, so a lost answer makes no second task (KIN-397)", async () => {
    const sent = panel();
    const lost: { requestKey?: string }[] = [];
    server.use(http.post("/api/tasks", async ({ request }) => {
      lost.push((await request.json()) as { requestKey?: string });
      return HttpResponse.error(); // the task may exist: the answer never came
    }, { once: true }));
    const first = await open();
    await fill(first.user, within(first.form).getByLabelText("Title"), "Receipt link");
    await first.user.click(within(first.form).getByRole("button", { name: "Create task" }));
    expect(await within(first.form).findByRole("alert")).toBeInTheDocument();
    const key = lost[0]?.requestKey;
    expect(key).toMatch(/^[0-9a-f]{32}$/);
    first.unmount(); // the page is reloaded
    const again = await open();
    expect(await within(again.form).findByLabelText("Title")).toHaveValue("Receipt link");
    await again.user.click(within(again.form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent.created).toHaveLength(1));
    expect(sent.created[0]).toMatchObject({ title: "Receipt link", requestKey: key });
  });

  it("takes a new key when the text is changed after a lost answer: it asks for something else (KIN-397)", async () => {
    const sent = panel();
    const lost: { requestKey?: string }[] = [];
    server.use(http.post("/api/tasks", async ({ request }) => {
      lost.push((await request.json()) as { requestKey?: string });
      return HttpResponse.error();
    }, { once: true }));
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    expect(await within(form).findByRole("alert")).toBeInTheDocument();
    await user.type(within(form).getByLabelText("Title"), "s");
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent.created).toHaveLength(1));
    expect(sent.created[0]).toMatchObject({ title: "Receipt links" });
    expect((sent.created[0] as { requestKey: string }).requestKey).not.toBe(lost[0]?.requestKey);
  });

  it("gives the next task a new key", async () => {
    const sent = panel();
    const first = await open();
    await fill(first.user, within(first.form).getByLabelText("Title"), "One");
    await first.user.click(within(first.form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent.created).toHaveLength(1));
    first.unmount();
    const second = await open();
    await fill(second.user, within(second.form).getByLabelText("Title"), "Two");
    await second.user.click(within(second.form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent.created).toHaveLength(2));
    const [a, b] = sent.created as { requestKey: string }[];
    expect(a!.requestKey).not.toBe(b!.requestKey);
  });

  it("names the fields that are wrong and goes to the first", async () => {
    const sent = panel();
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("What should be done"), "я".repeat(21)); // 42 bytes of 40
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    expect(within(form).getByRole("alert")).toHaveTextContent("Please fix 2 fields.");
    expect(within(form).getByLabelText("Title")).toHaveAccessibleDescription("Enter a title.");
    expect(within(form).getByLabelText("What should be done")).toHaveAccessibleDescription(/longer than 0 KiB|shorten it/);
    await waitFor(() => expect(within(form).getByLabelText("Title")).toHaveFocus());
    expect(sent.created).toEqual([]);
  });

  it("shows the text as it will look", async () => {
    panel();
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("What should be done"), "Show the **link**.<script>x</script>");
    await user.click(within(form).getByRole("button", { name: "Preview" }));
    const preview = within(form).getByRole("region", { name: "What should be done" });
    expect(within(preview).getByText("link").tagName).toBe("STRONG");
    expect(preview.querySelector("script")).toBeNull();
  });
});

describe("the draft", () => {
  it("outlives a closed form, with the files, and can be thrown away", async () => {
    panel();
    const first = await open();
    await fill(first.user, within(first.form).getByLabelText("Title"), "Receipt link");
    await first.user.upload(picker(first.form), file("spec.md"));
    await first.user.keyboard("{Escape}");
    await expectStatus("The draft is kept on this device for a day.");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument(); // nothing is lost: nothing to ask
    await first.user.click(screen.getByRole("button", { name: "New task" }));
    const form = await screen.findByRole("dialog", { name: "New task" });
    expect(await within(form).findByLabelText("Title")).toHaveValue("Receipt link");
    expect(within(form).getByText("spec.md")).toBeInTheDocument();
    await first.user.click(within(form).getByRole("button", { name: "Start over" }));
    expect(within(form).getByLabelText("Title")).toHaveValue("");
    expect(within(form).getByLabelText("Title")).toHaveFocus();
    expect(within(form).queryByText("spec.md")).not.toBeInTheDocument();
    expect(await loadDraft("u1/task")).toBeUndefined();
  });

  it("is kept for a day, and is gone after signing out", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    try {
      await saveText("a/task", { title: "Mine", text: "" }, session());
      await saveFiles("a/task", [file("spec.md")], session());
      expect((await loadDraft("a/task"))?.files.map((f) => f.name)).toEqual(["spec.md"]);
      expect(await loadDraft("b/task")).toBeUndefined(); // someone else's form on the same device
      vi.setSystemTime(Date.now() + 25 * 60 * 60 * 1000);
      expect(await loadDraft("a/task")).toBeUndefined();
      await saveText("a/task", { title: "Mine", text: "" }, session());
      const before = session();
      forgetDrafts();
      expect(await loadDraft("a/task")).toBeUndefined();
      await saveText("a/task", { title: "Mine", text: "" }, before); // a form that was open at the sign-out
      expect(await loadDraft("a/task")).toBeUndefined();
    } finally {
      vi.useRealTimers();
      await dropDraft("a/task");
    }
  });
});

describe("drafts nobody comes back to", () => {
  it("go when the app starts a day later, or when someone else signs in; one's own wait", async () => {
    const keep = async () => {
      await saveText("a/task", { title: "Mine", text: "" }, session());
      await saveFiles("a/card/p1", [file("secret.env")], session());
    };
    await keep();
    tidyDrafts();
    tidyDrafts("a");
    expect((await loadDraft("a/task"))?.title).toBe("Mine");
    tidyDrafts("b");
    expect(await loadDraft("a/card/p1")).toBeUndefined();
    vi.useFakeTimers({ toFake: ["Date"] });
    try {
      await keep();
      vi.setSystemTime(Date.now() + 72 * 60 * 60 * 1000); // past every clock an earlier test set
      tidyDrafts();
      vi.setSystemTime(Date.now() - 72 * 60 * 60 * 1000); // not only out of date: gone
      await waitFor(async () => expect(await loadDraft("a/card/p1")).toBeUndefined());
    } finally {
      vi.useRealTimers();
    }
  });

  it("are not there when nothing is left in them", async () => {
    await saveText("a/task", { title: " ", text: "", projectId: "p1" }, session());
    await saveFiles("a/task", [], session());
    expect(await loadDraft("a/task")).toBeUndefined();
  });
});

describe("leaving while it is being created", () => {
  it("still sends the files, and says so when one of them fails", async () => {
    const sent = panel();
    let answer: (() => void) | undefined;
    server.use(
      http.post("/api/tasks", async () => {
        await new Promise<void>((resolve) => (answer = resolve));
        return json(created(), 201);
      }),
      http.post("/api/tasks/t9/files", async ({ request }) => {
        const name = /filename="([^"]+)"/.exec(await request.text())?.[1] ?? "";
        sent.files.push(name);
        return name === "b.txt" ? apiError(507, "quota_exceeded") : json({ id: "f1", name, size: 10, kind: "text", contentType: "text/plain", createdAt: "2026-11-24T10:00:00Z" }, 201);
      }),
    );
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await user.upload(picker(form), [file("a.txt"), file("b.txt")]);
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(answer).toBeDefined());
    fireEvent.click(document.querySelector(`a[href="/inbox"]`)!); // what the browser's Back does
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    answer!();
    await waitFor(() => expect([...sent.files].sort()).toEqual(["a.txt", "b.txt"]));
    await expectStatus("The task is created, but some files were not uploaded.");
    expect(await loadDraft("u1/task")).toBeUndefined();
  });
});

describe("the files", () => {
  it("are checked against the limits at once, and a refused one is for the person to leave out", async () => {
    const sent = panel();
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await user.upload(picker(form), [file("big.log", 101), file("empty.txt", 0), file("a.txt", 90), file("b.txt", 70), file("c.txt", 10), file("d.txt", 10), file("e.txt", 10)]);
    const row = (name: string) => within(form).getByText(name).closest("li")!;
    expect(row("big.log")).toHaveTextContent(/larger than/);
    expect(row("empty.txt")).toHaveTextContent("The file is empty.");
    expect(row("b.txt")).toHaveTextContent(/Together the files/);
    expect(row("e.txt")).toHaveTextContent("No more than 3 files.");
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    expect(sent.created).toEqual([]);
    expect(within(form).getAllByRole("alert").some((a) => /Remove them/.test(a.textContent ?? ""))).toBe(true);
    for (const n of ["big.log", "empty.txt", "b.txt", "e.txt"]) await user.click(within(form).getByRole("button", { name: `Remove ${n}` }));
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect([...sent.files].sort()).toEqual(["task a.txt", "task c.txt", "task d.txt"]));
  });

  it("show the read-only limits as the use against them (KIN-409)", async () => {
    panel();
    const { form, user } = await open();
    const files = within(form).getByRole("progressbar", { name: "Files attached" });
    expect(files).toHaveAttribute("aria-valuetext", "0 of 3 files (0%)");
    await user.upload(picker(form), [file("a.txt", 90), file("c.txt", 10), file("big.log", 101)]);
    // The refused file takes no room.
    await waitFor(() => expect(files).toHaveAttribute("aria-valuetext", "2 of 3 files (67%)"));
    expect(within(form).getByRole("progressbar", { name: "Size together" })).toHaveAttribute("aria-valuetext", expect.stringMatching(/\(67%\)$/));
  });

  it("that fail are sent again without a second task, or left out", async () => {
    const sent = panel();
    server.use(http.post("/api/tasks/t9/files", () => apiError(507, "quota_exceeded"), { once: true }));
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Receipt link");
    await user.upload(picker(form), file("spec.md"));
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    expect(await within(form).findByText("The task is created, but some files were not uploaded.")).toBeInTheDocument();
    expect(within(form).getByText("The file storage is full. Ask the Owner to free some space.")).toBeInTheDocument();
    expect(within(form).getByRole("button", { name: "Open without them" })).toBeInTheDocument();
    await user.click(within(form).getByRole("button", { name: "Upload again" }));
    await waitFor(() => expect(sent.files).toEqual(["task spec.md"]));
    expect(sent.created).toHaveLength(1);
    expect(await screen.findByRole("heading", { level: 1, name: "Receipt link" })).toBeInTheDocument();
  });

  it("can be dropped anywhere on the form and pasted as a screenshot", async () => {
    panel();
    const { form } = await open();
    const text = within(form).getByLabelText("What should be done");
    const drop = createEvent.drop(text);
    Object.defineProperty(drop, "dataTransfer", { value: { files: [file("dropped.md")], types: ["Files"] } });
    act(() => void fireEvent(text, drop));
    expect(drop.defaultPrevented).toBe(true); // the browser would open it
    expect(await within(form).findByText("dropped.md")).toBeInTheDocument();
    const shot = new File(["x"], "image.png", { type: "image/png" });
    fireEvent.paste(text, { clipboardData: { files: [shot], getData: () => "" } });
    expect(await within(form).findByText(/^screenshot-\d{4}-\d\d-\d\d-\d{6}\.png$/)).toBeInTheDocument();
  });

  it("of a paste are left out when it is text that brings a picture of itself", () => {
    const paste = (data: Record<string, string>, names: string[]) =>
      pastedFiles({ files: names.map((n) => file(n)), getData: (k: string) => data[k] ?? "" } as unknown as DataTransfer, new Date(2026, 0, 2, 3, 4, 5)).map((f) => f.name);
    expect(paste({ "text/plain": "a cell", "text/html": "<b>a cell</b>" }, ["image.png"])).toEqual([]);
    expect(paste({ "text/html": "<img>" }, ["image.png"])).toEqual(["screenshot-2026-01-02-030405.png"]);
    expect(paste({ "text/plain": "report.pdf" }, ["report.pdf"])).toEqual(["report.pdf"]);
  });

  it("are not offered where uploads are off, and the form works", async () => {
    const sent = panel({ limits: { ...LIMITS, files: false } });
    await renderApp("/tasks?new=1", "ru");
    const form = await screen.findByRole("dialog", { name: "Новая задача" });
    expect(await within(form).findByText("Загрузка файлов выключена на этом сервере.")).toBeInTheDocument();
    const user = userEvent.setup();
    await fill(user, within(form).getByLabelText("Название"), "Ссылка на чек");
    await user.click(within(form).getByRole("button", { name: "Создать задачу" }));
    await waitFor(() => expect(sent.created).toEqual([{ projectId: "p1", title: "Ссылка на чек", requestKey: expect.any(String) }]));
  });
});

describe("what was asked, on the task's page", () => {
  it("shows the text and the files, and takes more until there is a plan", async () => {
    const given = created({ description: "Show the **link**.", files: [{ id: "f1", name: "spec.md", size: 10, contentType: "text/plain", kind: "text", createdAt: "2026-11-24T10:00:00Z" }] });
    const sent = panel({ detail: given });
    const { container } = await renderApp("/tasks/t9");
    const asked = await screen.findByRole("region", { name: "What should be done" });
    expect(within(asked).getByText("link").tagName).toBe("STRONG");
    expect(within(asked).getByRole("link", { name: "spec.md" })).toHaveAttribute("href", expect.stringContaining("/api/tasks/t9/"));
    await expectAccessible(container);
    await waitFor(() => expect(picker(asked)).not.toBeNull());
    await userEvent.setup().upload(picker(asked), file("log.txt"));
    await waitFor(() => expect(sent.files).toEqual(["task log.txt"]));
  });

  it("KIN-635: says that the limits could not be read, and offers to read them again", async () => {
    panel({ detail: created({ description: "Show it." }) });
    server.use(http.get("/api/attachments/limits", () => apiError(500, "internal")));
    await renderApp("/tasks/t9");
    const asked = await screen.findByRole("region", { name: "What should be done" });
    expect(await within(asked).findByText(/^Files cannot be attached yet:/)).toBeInTheDocument();
    server.use(http.get("/api/attachments/limits", () => json(LIMITS)));
    await userEvent.click(within(asked).getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(picker(asked)).not.toBeNull());
  });

  it("leads to the card that has the files", async () => {
    panel({ detail: created({ description: "Show it.", canAddFiles: false, task: { ...created().task, issue: { provider: "local", key: "ALPHA-3" } } }) });
    await renderApp("/tasks/t9");
    const asked = await screen.findByRole("region", { name: "What should be done" });
    expect(within(asked).getByRole("link", { name: /ALPHA-3/ })).toHaveAttribute("href", "/issues/ALPHA-3");
    expect(picker(asked)).toBeNull();
  });
});

// KIN-580: the form's draft and the second tab, the secrets and the Mini App.
describe("the draft of a new task in two tabs", () => {
  it("drops what is older than a day from the database when the app starts", async () => {
    await saveText("u1/card/p9", { title: "Old", text: "" }, session());
    const tomorrow = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 365 * 24 * 60 * 60 * 1000); // past every clock an earlier test set
    await saveText("u1/task", { title: "New", text: "" }, session());
    const count = () => new Promise<number>((resolve) => {
      const opening = indexedDB.open("kindevai-drafts", 1);
      opening.onsuccess = () => {
        const ask = opening.result.transaction("drafts").objectStore("drafts").getAllKeys();
        ask.onsuccess = () => {
          resolve(ask.result.length);
          opening.result.close();
        };
      };
    });
    expect(await count()).toBe(2);
    tidyDrafts("u1");
    await waitFor(async () => expect(await count()).toBe(1));
    tomorrow.mockRestore();
  });

  it("takes a copy left by a page that closed into the database, and removes the plain one", async () => {
    saveNow("u1/task", { title: "Left behind", text: "" }, session());
    expect((await loadDraft("u1/task"))?.title).toBe("Left behind");
    expect(localStorage.getItem("kindevai.drafts/u1/task")).toBeNull();
    expect((await loadDraft("u1/task"))?.title).toBe("Left behind");
  });

  const otherTab = async (value: { title: string; text: string } | undefined) => {
    const channel = new BroadcastChannel("kindevai.drafts");
    await act(async () => {
      channel.postMessage({ key: "u1/task", value });
      await new Promise((r) => setTimeout(r, 30));
    });
    channel.close();
  };

  it("follows the other tab while nothing was typed here, and asks once something was", async () => {
    panel();
    const { form, user } = await open();
    const title = within(form).getByLabelText("Title");
    await otherTab({ title: "From there", text: "" });
    expect(title).toHaveValue("From there");
    await fill(user, title, " and here");
    await otherTab({ title: "Something else", text: "" });
    expect(title).toHaveValue("From there and here");
    await user.click(within(form).getByRole("button", { name: "Use them" }));
    expect(title).toHaveValue("Something else");
    expect(within(form).queryByText("Another tab has different words here.")).not.toBeInTheDocument();
  });

  it("keeps its words on the device when the other tab has created its task", async () => {
    panel();
    const { form, user } = await open();
    await otherTab({ title: "From there", text: "" });
    await fill(user, within(form).getByLabelText("Title"), ", changed here");
    await otherTab(undefined);
    await waitFor(async () => expect((await loadDraft("u1/task"))?.title).toBe("From there, changed here"));
  });

  it("forgets what it holds in memory, files too, when the other tab has created the task", async () => {
    await saveText("u1/task", { title: "Created there", text: "" }, session());
    await saveFiles("u1/task", [file("spec.md")], session());
    // The other tab removes it from the database, then says so.
    await new Promise<void>((resolve) => {
      const opening = indexedDB.open("kindevai-drafts", 1);
      opening.onsuccess = () => {
        const tx = opening.result.transaction("drafts", "readwrite");
        tx.objectStore("drafts").delete("u1/task");
        tx.objectStore("drafts").delete("u1/task/files");
        tx.oncomplete = () => {
          opening.result.close();
          resolve();
        };
      };
    });
    await otherTab(undefined);
    expect(await loadDraft("u1/task")).toBeUndefined();
  });

  it("tells the others after the deletes, and a tab with its own words saves them and its files again", async () => {
    panel();
    const { form, user } = await open();
    await user.upload(picker(form), file("spec.md"));
    await fill(user, within(form).getByLabelText("Title"), "Mine");
    const order: string[] = [];
    const remove = IDBObjectStore.prototype.delete;
    const spy = vi.spyOn(IDBObjectStore.prototype, "delete").mockImplementation(function (this: IDBObjectStore, key) {
      order.push("delete");
      return remove.call(this, key);
    });
    const stop = watchDraft("u1/task", {}, (v) => void (v === undefined && order.push("told")));
    await act(() => dropDraft("u1/task", {}));
    stop();
    spy.mockRestore();
    expect(order).toEqual(["delete", "delete", "told"]);
    await waitFor(async () => {
      const d = await loadDraft("u1/task");
      expect(d?.title).toBe("Mine");
      expect(d?.files.map((f) => f.name)).toEqual(["spec.md"]);
    });
  });

  it("leaves no plain copy once the database has the words", async () => {
    panel();
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), "Do not leave me around");
    act(() => void window.dispatchEvent(new Event("pagehide")));
    await waitFor(() => expect(localStorage.getItem("kindevai.drafts/u1/task")).toBeNull());
    expect((await loadDraft("u1/task"))?.title).toBe("Do not leave me around");
  });

  it("says that a key among the words is not saved", async () => {
    panel();
    const { form, user } = await open();
    await fill(user, within(form).getByLabelText("Title"), `use ghp_${"a".repeat(36)}`);
    expect(within(form).getByText(/this text is not stored/)).toBeInTheDocument();
  });
});
