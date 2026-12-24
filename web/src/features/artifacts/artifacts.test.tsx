import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Artifact, ArtifactList, ArtifactShare, DiscussionMessage, DiscussionThread, Project, TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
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

const art = (over: Partial<Artifact>): Artifact => ({
  id: "a1", name: "report.md", size: 2048, kind: "markdown", contentType: "text/markdown", sha256: "b".repeat(64),
  stepId: "s1", fence: 1, inline: true, createdAt: "2026-11-24T10:06:00Z", ...over,
});

const thread = (messages: DiscussionMessage[] = []): DiscussionThread => ({
  messages,
  limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
  canWrite: false, inFlight: false, used: 0, hasSession: true,
});

function page(list: ArtifactList, messages: DiscussionMessage[] = [], task: TaskDetail = detail) {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/tasks/t1", () => json(task)),
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/discussion", () => json(thread(messages))),
    http.get("/api/tasks/t1/artifacts", () => json(list)),
  );
}

const one = (...artifacts: Artifact[]): ArtifactList => ({ groups: [{ stepId: "s1", fence: 1, artifacts }], canDelete: false });

/** KIN-186: a file card's secondary actions sit in its "…" menu. */
async function fromMenu(within_: HTMLElement, file: string, item: string, more = "More actions for") {
  await userEvent.click(await within(within_).findByRole("button", { name: `${more} ${file}` }));
  await userEvent.click(screen.getByRole("menuitem", { name: item }));
}

/** The artifacts panel (a region named "Files"). */
const panel = async () => screen.findByRole("region", { name: "Files" });

let blobs: Blob[] = [];
beforeEach(() => {
  blobs = [];
  vi.stubGlobal("URL", Object.assign(URL, {
    createObjectURL: vi.fn<(b: Blob) => string>((b) => {
      blobs.push(b);
      return `blob:test/${blobs.length}`;
    }),
    revokeObjectURL: vi.fn<(url: string) => void>(),
  }));
});
afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "canShare");
  Reflect.deleteProperty(navigator, "share");
});

describe("artifacts panel", () => {
  it("opens the file named by a Telegram link (#file-<id>) once the list loads (KIN-134)", async () => {
    page(one(art({}), art({ id: "a2", name: "data.csv", kind: "csv", contentType: "text/csv" })));
    server.use(http.get("/api/tasks/t1/artifacts/a2", () => new HttpResponse("a,b\n1,2", { headers: { "Content-Type": "text/plain" } })));
    await renderApp("/tasks/t1#file-a2");
    const dialog = await screen.findByRole("dialog", { name: "data.csv" });
    expect(within(dialog).getByRole("link", { name: /Download/ })).toHaveAttribute("href", "/api/tasks/t1/artifacts/a2");
  });

  it("ignores a #file- link to a file the task does not have (KIN-134)", async () => {
    page(one(art({})));
    await renderApp("/tasks/t1#file-zz");
    await within(await panel()).findByRole("heading", { name: "report.md" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("lists the files of each attempt newest first with size, time and a download link, filters by kind", async () => {
    page({
      groups: [
        { stepId: "s2", fence: 2, artifacts: [art({ id: "a3", name: "shot.png", kind: "image", contentType: "image/png" })] },
        { stepId: "s1", fence: 1, artifacts: [art({}), art({ id: "a2", name: "data.csv", kind: "csv", contentType: "text/csv" })] },
      ],
      canDelete: false,
    });
    const { container } = await renderApp("/tasks/t1");
    const p = await panel();
    const items = await within(p).findAllByRole("listitem");
    expect(items.map((i) => within(i).getByRole("heading").textContent)).toEqual(["shot.png", "report.md", "data.csv"]);
    expect(within(items[1]!).getByText(/2 kB/)).toBeInTheDocument();
    const dl = within(items[1]!).getByRole("link", { name: "Download report.md" });
    expect(dl).toHaveAttribute("href", "/api/tasks/t1/artifacts/a1");
    expect(dl).toHaveAttribute("download", "report.md");

    await userEvent.selectOptions(within(p).getByRole("combobox", { name: "Type" }), "image");
    expect(within(p).getAllByRole("listitem")).toHaveLength(1);
    await expectAccessible(container);
  });

  it("captions each attempt's files with its step title, never the step ID; sizes pluralised (KIN-184)", async () => {
    const step = { id: "2ISCDRV2KYTYHBEAJ2L3DUS2ZW", key: "implement", title: "Show a receipt link", repository: "acme/app",
      dependsOn: [], state: "SUCCEEDED" as const, fence: 1, attempts: [], agentTime: { ms: 0, status: "none" as const } };
    page({ groups: [{ stepId: step.id, fence: 1, artifacts: [art({ size: 169 })] },
      { stepId: "OLDSTEPOFANEARLIERRUN000000", fence: 2, artifacts: [art({ id: "a9", name: "old.md", size: 1 })] }],
    canDelete: false });
    server.use(http.get("/api/tasks/t1", () => json({ ...detail, execution: { id: "e1", planRevision: 1, state: "RUNNING",
      steps: [step] } as unknown as TaskDetail["execution"] })));
    await renderApp("/tasks/t1");
    const p = await panel();
    expect(await within(p).findByRole("heading", { name: "Show a receipt link · attempt 1" })).toBeInTheDocument();
    expect(within(p).getByRole("heading", { name: "Step attempt 2" })).toBeInTheDocument();
    expect(p).not.toHaveTextContent(/2ISCDRV2|OLDSTEP/);
    expect(within(p).getByText(/169 bytes/)).toBeInTheDocument();
    expect(within(p).getByText(/1 byte\b/)).toBeInTheDocument();
  });

  it("shows no section for a task with no files (KIN-563)", async () => {
    let asked = false;
    page({ groups: [], canDelete: false });
    server.use(http.get("/api/tasks/t1/artifacts", () => {
      asked = true;
      return json({ groups: [], canDelete: false });
    }));
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1 });
    await waitFor(() => expect(asked).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("region", { name: "Files" })).toBeNull();
  });

  it("shows an error with retry when the list fails", async () => {
    page({ groups: [], canDelete: false });
    server.use(http.get("/api/tasks/t1/artifacts", () => apiError(500, "internal")));
    await renderApp("/tasks/t1");
    const p = await panel();
    expect(await within(p).findByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  // KIN-186: an attempt's files are headed by its step's title, never by the step's ULID.
  it("names each group by its step title and attempt, without IDs, in EN and RU", async () => {
    const step = "01JD2ISCDQ7ZW8X4K5M3N2P1ZW";
    const running = { ...detail, execution: {
      id: "e1", planRevision: 1, planHash: "a".repeat(64), state: "RUNNING", createdAt: "2026-11-24T10:05:00Z", finishedAt: null,
      agentTime: { ms: 0, status: "none" },
      steps: [{ id: step, key: "api", title: "Login API and page", repository: "acme/app", dependsOn: [], state: "SUCCEEDED",
        fence: 2, attempts: [], agentTime: { ms: 0, status: "none" } }],
    } } as unknown as TaskDetail;
    page({
      groups: [
        { stepId: step, fence: 2, artifacts: [art({ stepId: step, fence: 2 })] },
        { stepId: "01JD2OLDSTEPNOTINEXECUTION", fence: 1, artifacts: [art({ id: "a2", stepId: "01JD2OLDSTEPNOTINEXECUTION" })] },
      ],
      canDelete: false,
    }, [], running);
    const { unmount } = await renderApp("/tasks/t1");
    const p = await panel();
    const headings = (await within(p).findAllByRole("heading", { level: 3 })).map((h) => h.textContent);
    expect(headings).toEqual(["Login API and page · attempt 2", "Step attempt 1"]);
    expect(p.textContent).not.toMatch(/01JD2/);
    unmount();
    await renderApp("/tasks/t1", "ru");
    const ru = await screen.findByRole("region", { name: "Файлы" });
    expect((await within(ru).findAllByRole("heading", { level: 3 })).map((h) => h.textContent)).toEqual([
      "Login API and page · попытка 2",
      "Попытка шага 1",
    ]);
  });

  // KIN-195: screen readers announce the card's heading as the file name; opening the preview is its description.
  it("names a card's heading by the file name and describes the preview action separately", async () => {
    page(one(art({})));
    await renderApp("/tasks/t1");
    const p = await panel();
    expect(await within(p).findByRole("heading", { level: 4, name: "report.md" })).toBeInTheDocument();
    expect(within(p).getByRole("button", { name: "report.md" })).toHaveAccessibleDescription("Preview");
  });

  it("speaks Russian", async () => {
    page(one(art({})));
    await renderApp("/tasks/t1", "ru");
    const p = await screen.findByRole("region", { name: "Файлы" });
    expect(await within(p).findByRole("link", { name: "Скачать report.md" })).toBeInTheDocument();
    expect(within(p).getByRole("button", { name: "report.md" })).toHaveAccessibleDescription("Просмотр");
  });
});

describe("file cards in the plan chat", () => {
  it("shows the files of an AI answer as cards that open the preview", async () => {
    const answer: DiscussionMessage = { id: "m2", role: "assistant", author: "planner/claude", planRevision: 1, text: "Here.",
      status: "ANSWERED", createdAt: "2026-11-24T10:06:00Z", updatedAt: "2026-11-24T10:06:00Z",
      artifacts: [art({ id: "a9", name: "notes.txt", kind: "text", contentType: "text/plain" })] };
    page({ groups: [], canDelete: false }, [answer]);
    server.use(http.get("/api/tasks/t1/artifacts/a9", () => new HttpResponse("hello from the agent", { headers: { "Content-Type": "text/plain" } })));
    await renderApp("/tasks/t1");
    const log = await screen.findByRole("log");
    await userEvent.click(await within(log).findByRole("button", { name: "notes.txt" }));
    const dialog = await screen.findByRole("dialog", { name: "notes.txt" });
    expect(await within(dialog).findByText("hello from the agent")).toBeInTheDocument();
  });
});

describe("previews", () => {
  async function open(a: Artifact) {
    page(one(a));
    const r = await renderApp("/tasks/t1");
    await userEvent.click(await within(await panel()).findByRole("button", { name: a.name }));
    return { ...r, dialog: await screen.findByRole("dialog", { name: a.name }) };
  }

  it("renders markdown without raw HTML, fetching only the first 1 MiB inline", async () => {
    let range: string | null = null;
    let inline: string | null = null;
    server.use(http.get("/api/tasks/t1/artifacts/a1", ({ request }) => {
      range = request.headers.get("Range");
      inline = new URL(request.url).searchParams.get("inline");
      return new HttpResponse("# Report\n\n<script>window.pwned=1</script>", { headers: { "Content-Type": "text/plain" } });
    }));
    const { dialog } = await open(art({}));
    expect(await within(dialog).findByRole("heading", { name: "Report" })).toBeInTheDocument();
    expect(dialog.querySelector("script")).toBeNull();
    expect(within(dialog).getByText("<script>window.pwned=1</script>")).toBeInTheDocument();
    expect(range).toBe("bytes=0-1048575");
    expect(inline).toBe("1");
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(within(await panel()).getByRole("button", { name: "report.md" })).toHaveFocus();
  });

  it("shows a CSV as a table capped at 1,000 rows", async () => {
    const csv = ["id,name", ...Array.from({ length: 1200 }, (_, i) => `${i},n${i}`)].join("\n");
    server.use(http.get("/api/tasks/t1/artifacts/a2", () => new HttpResponse(csv)));
    const { dialog } = await open(art({ id: "a2", name: "data.csv", kind: "csv", contentType: "text/csv" }));
    const table = await within(dialog).findByRole("table");
    expect(within(table).getByRole("columnheader", { name: "name" })).toBeInTheDocument();
    expect(within(table).getAllByRole("row")).toHaveLength(1000);
    expect(within(dialog).getByText("Showing 999 of 1,200 rows.")).toBeInTheDocument();
  });

  it("says a large text file is cut at 1 MiB", async () => {
    server.use(http.get("/api/tasks/t1/artifacts/a4", () => new HttpResponse('{"a":1}')));
    const { dialog } = await open(art({ id: "a4", name: "big.json", kind: "json", contentType: "application/json", size: 3 << 20 }));
    expect(await within(dialog).findByText('{"a":1}')).toBeInTheDocument();
    expect(within(dialog).getByText(/Only the first 1 MiB is shown/)).toBeInTheDocument();
  });

  it("shows an image through a blob URL", async () => {
    server.use(http.get("/api/tasks/t1/artifacts/a3", () => new HttpResponse(new Uint8Array([137, 80, 78, 71]), { headers: { "Content-Type": "image/png" } })));
    const { dialog } = await open(art({ id: "a3", name: "shot.png", kind: "image", contentType: "image/png" }));
    const img = await within(dialog).findByRole("img", { name: "shot.png" });
    expect(img.getAttribute("src")).toMatch(/^blob:/);
    await userEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(URL.revokeObjectURL).toHaveBeenCalledWith(img.getAttribute("src")));
  });

  it("does not preview an image over 25 MiB", async () => {
    const { dialog } = await open(art({ id: "a7", name: "huge.png", kind: "image", contentType: "image/png", size: 30 << 20 }));
    expect(within(dialog).getByText(/too large to preview/)).toBeInTheDocument();
    expect(within(dialog).queryByRole("img")).toBeNull();
  });

  it("reads no more than 1 MiB even when the server ignores the Range", async () => {
    server.use(http.get("/api/tasks/t1/artifacts/a8", () => new HttpResponse(`a${"é".repeat(1 << 20)}`)));
    const { dialog } = await open(art({ id: "a8", name: "huge.txt", kind: "text", contentType: "text/plain", size: 2 << 20 }));
    const pre = await within(dialog).findByLabelText("File contents");
    expect(pre.textContent).toHaveLength(1 << 19);
    expect(pre.textContent).not.toContain("\uFFFD");
  });

  it("frames a PDF from its inline URL and always offers a new tab and download", async () => {
    const { dialog } = await open(art({ id: "a5", name: "spec.pdf", kind: "pdf", contentType: "application/pdf" }));
    expect(within(dialog).getByTitle("spec.pdf")).toHaveAttribute("src", "/api/tasks/t1/artifacts/a5?inline=1");
    expect(within(dialog).getByRole("link", { name: /Open in a new tab/ })).toHaveAttribute("rel", "noopener noreferrer");
    expect(within(dialog).getByRole("link", { name: "Download spec.pdf" })).toBeInTheDocument();
  });

  it("offers only details and download for archives and binaries", async () => {
    const { dialog } = await open(art({ id: "a6", name: "out.zip", kind: "archive", contentType: "application/zip", inline: false }));
    expect(within(dialog).getByText(/No preview for this type/)).toBeInTheDocument();
    expect(within(dialog).getByText("b".repeat(64))).toBeInTheDocument();
    expect(within(dialog).getByRole("link", { name: "Download out.zip" })).toBeInTheDocument();
  });

  it("explains a failed preview and still offers the download", async () => {
    server.use(http.get("/api/tasks/t1/artifacts/a1", () => apiError(404, "not_found")));
    const { dialog } = await open(art({}));
    expect(await within(dialog).findByText(/Could not load the preview/)).toBeInTheDocument();
    expect(within(dialog).getByRole("link", { name: "Download report.md" })).toBeInTheDocument();
  });
});

describe("share", () => {
  // KIN-186: Download is the card's one visible action; the name opens the preview; the rest is in the "…" menu.
  it("shows one visible action per file card and the rest in its menu", async () => {
    page({ ...one(art({})), canDelete: true });
    await renderApp("/tasks/t1");
    const p = await panel();
    const card = (await within(p).findByRole("link", { name: "Download report.md" })).closest(".file-card") as HTMLElement;
    expect(within(card).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual([
      "report.md",
      "More actions for report.md",
    ]);
    expect(card.querySelector(".button.danger")).toBeNull();
    await userEvent.click(within(card).getByRole("button", { name: "More actions for report.md" }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Delete"]);
  });

  it("is hidden where the device cannot share files", async () => {
    page(one(art({})));
    await renderApp("/tasks/t1");
    const p = await panel();
    await within(p).findByRole("button", { name: "report.md" });
    expect(within(p).queryByRole("button", { name: /Share/ })).toBeNull();
  });

  it("shares the file itself through the device's share sheet where supported", async () => {
    const share = vi.fn<(d: ShareData) => Promise<void>>(() => Promise.resolve());
    Object.defineProperty(navigator, "canShare", { configurable: true, value: () => true });
    Object.defineProperty(navigator, "share", { configurable: true, value: share });
    page(one(art({})));
    server.use(http.get("/api/tasks/t1/artifacts/a1", () => new HttpResponse("# hi")));
    await renderApp("/tasks/t1");
    await fromMenu(await panel(), "report.md", "Share");
    await waitFor(() => expect(share).toHaveBeenCalledTimes(1));
    const arg = share.mock.calls[0]?.[0];
    expect(arg?.files?.[0]?.name).toBe("report.md");
  });
});

describe("share links (KIN-133)", () => {
  const share = (over: Partial<ArtifactShare> = {}): ArtifactShare => ({ id: "sh1", artifactId: "a1", oneTime: true, createdBy: "owner",
    createdAt: "2026-12-07T10:00:00Z", expiresAt: "2026-12-08T10:00:00Z", uses: 0, canRevoke: true, ...over });

  it("creates a one-time link with a TTL, shows it once with copy, lists and revokes live links", async () => {
    let shares: ArtifactShare[] = [];
    let posted: unknown;
    const revoked: string[] = [];
    page(one(art({})));
    server.use(
      http.get("/api/tasks/t1/artifacts/a1", () => new HttpResponse("# hi")),
      http.get("/api/tasks/t1/artifacts/:art/shares", () => json({ shares, canShare: true })),
      http.post("/api/tasks/t1/artifacts/a1/shares", async ({ request }) => {
        posted = await request.json();
        const s = share({ id: "sh2", oneTime: false, expiresAt: "2026-12-14T10:00:00Z" });
        shares = [s, ...shares];
        return json({ url: "https://kin.example/s/tok123", share: s }, 201);
      }),
      http.delete("/api/tasks/t1/artifacts/a1/shares/:id", ({ params }) => {
        revoked.push(String(params.id));
        shares = shares.filter((s) => s.id !== params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    shares = [share()];
    const { container } = await renderApp("/tasks/t1");
    await fromMenu(await panel(), "report.md", "Share");
    const dialog = await screen.findByRole("dialog", { name: "report.md" });
    const region = await within(dialog).findByRole("region", { name: "Share link" });
    expect(await within(region).findByText(/One-time/)).toBeInTheDocument();
    await userEvent.selectOptions(within(region).getByRole("combobox", { name: "Link works for" }), "604800");
    await userEvent.click(within(region).getByRole("checkbox", { name: /Works once/ }));
    await userEvent.click(within(region).getByRole("button", { name: "Create link" }));
    expect(await within(region).findByDisplayValue("https://kin.example/s/tok123")).toBeInTheDocument();
    expect(posted).toEqual({ ttl: 604800, oneTime: false });
    expect(within(region).getByRole("button", { name: /Copy/ })).toBeInTheDocument();
    await expectAccessible(container);
    const items = await within(region).findAllByRole("listitem");
    expect(items).toHaveLength(2);
    await userEvent.click(within(items[1]!).getByRole("button", { name: /Revoke/ }));
    await waitFor(() => expect(revoked).toEqual(["sh1"]));
    await waitFor(() => expect(within(region).getAllByRole("listitem")).toHaveLength(1));
    // KIN-635: said, the focus stays in the section, and the link just made is still offered while it lives.
    await expectStatus("Link revoked.");
    const heading = within(region).getByRole("heading", { name: "Share link" });
    await waitFor(() => expect(heading).toHaveFocus());
    expect(within(region).getByDisplayValue("https://kin.example/s/tok123")).toBeInTheDocument();
    await userEvent.click(within(region).getByRole("button", { name: /Revoke/ }));
    await waitFor(() => expect(within(region).queryByRole("listitem")).not.toBeInTheDocument());
    expect(within(region).queryByDisplayValue("https://kin.example/s/tok123")).not.toBeInTheDocument();
    expect(heading).toHaveFocus();
  });

  it("explains why links are unavailable inside the preview and hides the card's Share button", async () => {
    page(one(art({})));
    server.use(
      http.get("/api/tasks/t1/artifacts/a1", () => new HttpResponse("# hi")),
      http.get("/api/tasks/t1/artifacts/:art/shares", () => json({ shares: [], canShare: false, unavailable: "public_url_required" })),
    );
    await renderApp("/tasks/t1");
    const p = await panel();
    await userEvent.click(await within(p).findByRole("button", { name: "report.md" }));
    expect(within(p).queryByRole("button", { name: "More actions for report.md" })).toBeNull(); // no Share, no Delete
    const dialog = await screen.findByRole("dialog", { name: "report.md" });
    expect(within(dialog).queryByRole("button", { name: /Share/ })).toBeNull();
  });

  it("lets only the Owner delete a file, from its card or the preview, after confirming (KIN-159)", async () => {
    let deleted: string[] = [];
    let list: ArtifactList = { ...one(art({}), art({ id: "a2", name: "data.csv", kind: "csv", contentType: "text/csv" })), canDelete: true };
    page(list);
    server.use(
      http.get("/api/tasks/t1/artifacts", () => json(list)),
      http.get("/api/tasks/t1/artifacts/a2", () => new HttpResponse("a,b")),
      http.delete("/api/tasks/t1/artifacts/:art", ({ params }) => {
        deleted.push(String(params.art));
        list = { ...list, groups: list.groups.map((g) => ({ ...g, artifacts: g.artifacts.filter((a) => a.id !== params.art) })) };
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { container } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const p = await panel();
    await fromMenu(p, "report.md", "Delete");
    let confirm = await screen.findByRole("alertdialog", { name: "Delete “report.md”?" });
    expect(within(confirm).getByText(/cannot be undone/)).toBeInTheDocument();
    await user.click(within(confirm).getByRole("button", { name: "Keep the file" }));
    expect(deleted).toEqual([]);
    await fromMenu(p, "report.md", "Delete");
    confirm = await screen.findByRole("alertdialog", { name: "Delete “report.md”?" });
    await user.click(within(confirm).getByRole("button", { name: "Delete file" }));
    await waitFor(() => expect(within(p).queryByRole("heading", { name: "report.md" })).toBeNull());
    expect(deleted).toEqual(["a1"]);
    expect(await screen.findByText("File “report.md” deleted.")).toBeInTheDocument();
    await waitFor(() => expect(within(p).getByRole("heading", { name: "Files" })).toHaveFocus()); // not lost on <body>

    await user.click(within(p).getByRole("button", { name: "data.csv" }));
    const dialog = await screen.findByRole("dialog", { name: "data.csv" });
    await user.click(within(dialog).getByRole("button", { name: "Delete data.csv" }));
    confirm = await screen.findByRole("alertdialog", { name: "Delete “data.csv”?" });
    await user.click(within(confirm).getByRole("button", { name: "Delete file" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "data.csv" })).toBeNull());
    expect(deleted).toEqual(["a1", "a2"]);
    await waitFor(() => expect(within(p).getByRole("heading", { name: "Files" })).toHaveFocus());
    await expectAccessible(container);
  });

  it("shows no Delete to anyone but the Owner and explains a refused delete", async () => {
    page(one(art({})));
    server.use(http.get("/api/tasks/t1/artifacts/a1", () => new HttpResponse("# hi")));
    await renderApp("/tasks/t1");
    const p = await panel();
    await within(p).findByRole("heading", { name: "report.md" });
    expect(within(p).queryByRole("button", { name: "More actions for report.md" })).toBeNull();
    await userEvent.click(within(p).getByRole("button", { name: "report.md" }));
    const dialog = await screen.findByRole("dialog", { name: "report.md" });
    expect(within(dialog).queryByRole("button", { name: /Delete/ })).toBeNull();
  });

  it("keeps the file and says why when the delete fails, in Russian", async () => {
    page({ ...one(art({})), canDelete: true });
    server.use(http.delete("/api/tasks/t1/artifacts/a1", () => apiError(403, "forbidden")));
    await renderApp("/tasks/t1", "ru");
    const p = await screen.findByRole("region", { name: "Файлы" });
    await fromMenu(p, "report.md", "Удалить", "Другие действия с");
    const confirm = await screen.findByRole("alertdialog", { name: "Удалить «report.md»?" });
    await userEvent.click(within(confirm).getByRole("button", { name: "Удалить файл" }));
    expect(await within(confirm).findByRole("alert")).toBeInTheDocument();
    expect(within(p).getByRole("heading", { name: "report.md" })).toBeInTheDocument();
  });
});
