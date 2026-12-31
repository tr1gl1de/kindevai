// Files in the orchestrator's chat: the Attach button, drop and paste add them; each is listed before it is sent, with
// Remove; a message may be files alone; a sent message shows its files; a refused file says why. EN and RU, axe.
import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import type { AttachmentLimits, ChatAttachment, ProjectChatMessage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { stubViewport } from "../../test/viewport";
import { OrchestratorChat } from "./OrchestratorChat";

const at = "2026-12-16T10:00:00Z";
const limits: AttachmentLimits = { maxFileBytes: 1000, maxMessageBytes: 1500, maxFiles: 2 };
const msg = (id: string, cursor: number, over: Partial<ProjectChatMessage>): ProjectChatMessage =>
  ({ id, cursor, role: "assistant", text: "Done.", createdAt: at, ...over });
const stored = (over: Partial<ChatAttachment>): ChatAttachment =>
  ({ id: "a1", name: "shot.png", size: 300, contentType: "image/png", kind: "image", createdAt: at, ...over });
const file = (name: string, size: number, type = "text/plain") => new File([new Uint8Array(size)], name, { type });

interface Server {
  uploads: string[];
  removed: string[];
  posted: unknown[];
}

/** The chat of a project (`p1`) or over all projects (`null`), on a server that keeps what it was sent. */
async function show({ projectId = "p1", messages = [], files = limits, locale = "en", upload, post }: {
  projectId?: string | null;
  messages?: ProjectChatMessage[];
  /** null: the server stores no chat files. */
  files?: AttachmentLimits | null;
  locale?: Locale;
  upload?: (name: string) => Response | undefined;
  post?: () => Response;
} = {}) {
  const base = projectId === null ? "/api/orchestrator" : `/api/projects/${projectId}/orchestrator`;
  const state: Server = { uploads: [], removed: [], posted: [] };
  const list = [...messages];
  server.use(
    http.get("/api/projects/p1", () => json({ id: "p1", slug: "shop", name: "Shop", myRole: "project_admin", createdAt: at })),
    http.get(`${base}/messages`, () => json({ nextBefore: 0, messages: [...list].reverse() })),
    http.get(`${base}/actions`, () => json({ actions: [], nextBefore: 0 })),
    http.get(`${base}/live`, () => json({ running: false, toolsNext: 0 })),
    http.get(`${base}/attachments/limits`, () => (files ? json(files) : apiError(503, "attachments_unavailable"))),
    http.post(`${base}/attachments`, async ({ request }) => {
      // jsdom's multipart body is not parsed by undici's formData(): the part's header says the name.
      const name = /name="file"; filename="([^"]+)"/.exec(await request.text())?.[1] ?? "";
      const refused = upload?.(name);
      if (refused) return refused;
      state.uploads.push(name);
      return json(stored({ id: `a${state.uploads.length}`, name, kind: name.endsWith(".png") ? "image" : "text", contentType: name.endsWith(".png") ? "image/png" : "text/plain" }), 201);
    }),
    http.delete(`${base}/attachments/:id`, ({ params }) => {
      state.removed.push(String(params.id));
      return new Response(null, { status: 204 });
    }),
    http.post(`${base}/messages`, async ({ request }) => {
      const body = (await request.json()) as { text: string; attachments?: string[] };
      state.posted.push(body);
      if (post) return post();
      const m = msg(`m${list.length + 10}`, list.length + 10, { role: "user", authorId: "u1", text: body.text,
        attachments: body.attachments?.map((id) => stored({ id, name: state.uploads[Number(id.slice(1)) - 1] ?? id, kind: "text", contentType: "text/plain" })) });
      list.push(m);
      return json(m, 201);
    }),
  );
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  const view = render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <OrchestratorChat projectId={projectId} userId="u1" />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return { ...view, state };
}

const drafts = () => screen.getByRole("list", { name: "Files to send" });

describe("files in the orchestrator's chat", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
    sessionStorage.clear();
  });

  it("adds files by the Attach button and by drop, lists them with Remove, and sends them without words", async () => {
    const user = userEvent.setup();
    const { state, container } = await show();
    const attach = await screen.findByLabelText("Attach files");
    // What may be attached is said with the button, from the server's limits.
    expect(attach).toHaveAccessibleDescription(/Up to 2 files, 1 kB each, 1.5 kB per message\./);
    await user.upload(attach, file("notes.md", 300));
    fireEvent.drop(screen.getByRole("textbox", { name: "Message to the orchestrator" }).closest(".composer")!,
      { dataTransfer: { files: [file("log.txt", 200)], types: ["Files"] } });
    await waitFor(() => expect(state.uploads).toEqual(["notes.md", "log.txt"]));
    expect(await within(drafts()).findAllByRole("listitem")).toHaveLength(2);
    await waitFor(() => expect(screen.getByText("2 of 2 files uploaded")).toBeInTheDocument());
    await expectAccessible(container);

    // Before it is sent a file can be taken out: the server drops the draft.
    await user.click(screen.getByRole("button", { name: "Remove notes.md" }));
    await waitFor(() => expect(state.removed).toEqual(["a1"]));
    await waitFor(() => expect(within(drafts()).getAllByRole("listitem")).toHaveLength(1));

    // Files alone are a message.
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(state.posted).toHaveLength(1));
    expect(state.posted[0]).toMatchObject({ text: "", attachments: ["a2"] });
    expect(screen.queryByText("Write a message first.")).toBeNull();
    // The sent message carries the file as a link to its download; the field has none left.
    const link = await screen.findByRole("link", { name: "log.txt" });
    expect(link).toHaveAttribute("href", "/api/projects/p1/orchestrator/attachments/a2");
    expect(link).toHaveAttribute("download", "log.txt");
    await waitFor(() => expect(screen.queryByRole("list", { name: "Files to send" })).toBeNull());
  });

  it("sends words and files as one message, and an empty one without files is still refused", async () => {
    const user = userEvent.setup();
    const { state } = await show();
    await user.click(await screen.findByRole("button", { name: "Send" }));
    expect(await screen.findByText("Write a message first.")).toBeInTheDocument();
    expect(state.posted).toHaveLength(0);

    await user.upload(screen.getByLabelText("Attach files"), file("spec.md", 100));
    await waitFor(() => expect(screen.getByText("1 of 1 files uploaded")).toBeInTheDocument());
    await user.type(screen.getByRole("textbox", { name: "Message to the orchestrator" }), "Read the spec");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(state.posted).toEqual([expect.objectContaining({ text: "Read the spec", attachments: ["a1"] })]));
  });

  it("takes a pasted screenshot as a file of the message", async () => {
    const { state } = await show();
    await screen.findByLabelText("Attach files");
    const box = screen.getByRole("textbox", { name: "Message to the orchestrator" });
    const pasted = fireEvent.paste(box, { clipboardData: { files: [file("image.png", 400, "image/png")], types: ["Files"], getData: () => "" } });
    expect(pasted).toBe(false); // the file was taken: nothing is pasted as text
    await waitFor(() => expect(state.uploads).toEqual(["image.png"]));
    expect(await within(drafts()).findByText("image.png")).toBeInTheDocument();
    expect(box).toHaveValue("");
  });

  it("names a file that is too large and one over the limit of files, aloud, and does not upload them", async () => {
    const user = userEvent.setup();
    const { state } = await show();
    await user.upload(await screen.findByLabelText("Attach files"), [file("huge.bin", 1001), file("a.txt", 100), file("b.txt", 100), file("c.txt", 100)]);
    await waitFor(() => expect(state.uploads).toEqual(["a.txt", "b.txt"]));
    const alerts = await screen.findAllByRole("alert");
    expect(alerts.map((a) => a.textContent)).toEqual(expect.arrayContaining(["The file is larger than 1 kB.", "A message carries at most 2 files."]));
    const rows = within(drafts()).getAllByRole("listitem");
    expect(within(rows[0]!).getByRole("alert")).toHaveTextContent("The file is larger than 1 kB.");
    expect(within(rows[3]!).getByRole("alert")).toHaveTextContent("A message carries at most 2 files.");

    // A refused file stays in sight until it is removed: the message does not go without the person knowing.
    await waitFor(() => expect(screen.getByText("2 of 4 files uploaded")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Some files were not accepted. Remove them, then send.")).toBeInTheDocument();
    expect(state.posted).toHaveLength(0);
    await user.click(screen.getByRole("button", { name: "Remove huge.bin" }));
    await user.click(screen.getByRole("button", { name: "Remove c.txt" }));
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(state.posted).toEqual([expect.objectContaining({ attachments: ["a1", "a2"] })]));
  });

  it("words the server's refusals: the storage is full, the files of one message are too large", async () => {
    const user = userEvent.setup();
    await show({ upload: (name) => (name === "full.txt"
      ? json({ error: "quota_exceeded", message: "the attachment storage is full" }, 507)
      : json({ error: "message_too_large", message: "x", limit: 2 << 20 }, 413)) });
    await user.upload(await screen.findByLabelText("Attach files"), [file("full.txt", 10), file("big.txt", 10)]);
    expect(await screen.findByText("The attachment storage is full. Ask the Owner to free space.")).toHaveAttribute("role", "alert");
    expect(await screen.findByText("The files of one message may not exceed 2 MiB.")).toHaveAttribute("role", "alert");
  });

  it("says that a draft is gone from the server and keeps the words and the files", async () => {
    const user = userEvent.setup();
    await show({ post: () => apiError(400, "unknown_attachment") });
    await user.upload(await screen.findByLabelText("Attach files"), file("old.txt", 10));
    await waitFor(() => expect(screen.getByText("1 of 1 files uploaded")).toBeInTheDocument());
    const box = screen.getByRole("textbox", { name: "Message to the orchestrator" });
    await user.type(box, "See the file");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("A file of this message is no longer on the server. Remove the files, attach them again and send.")).toBeInTheDocument();
    expect(box).toHaveValue("See the file");
    expect(within(drafts()).getByText("old.txt")).toBeInTheDocument();
  });

  it("shows the files of sent messages: a picture with its preview, a colleague's files alone by their names", async () => {
    restore = stubViewport(375);
    const { container } = await show({ messages: [
      msg("m1", 1, { role: "user", authorId: "u1", text: "Look at this", attachments: [stored({ name: "<b>shot</b>.png" })] }),
      msg("m2", 2, {}),
      msg("m3", 3, { role: "user", authorId: "u2", text: "", attachments: [stored({ id: "a2", name: "report.pdf", size: 2048, kind: "document", contentType: "application/pdf" })] }),
    ] });
    const mine = await screen.findByRole("link", { name: "<b>shot</b>.png" }); // a name is text, never markup
    expect(mine).toHaveAttribute("href", "/api/projects/p1/orchestrator/attachments/a1");
    expect(screen.getByRole("img", { name: "<b>shot</b>.png" })).toHaveAttribute("src", "/api/projects/p1/orchestrator/attachments/a1");
    const theirs = screen.getByRole("link", { name: "report.pdf" });
    expect(theirs.closest("li")).toHaveTextContent("2 kB · document");
    expect(container.querySelector(".chat-plain-text:empty")).not.toBeNull(); // no words: the paragraph is hidden by the stylesheet
    await expectAccessible(container);
  });

  it("takes no files where the server stores none: no button, a pasted file is left to the browser", async () => {
    const { state } = await show({ files: null });
    const box = await screen.findByRole("textbox", { name: "Message to the orchestrator" });
    await waitFor(() => expect(screen.queryByLabelText("Attach files")).toBeNull());
    expect(fireEvent.paste(box, { clipboardData: { files: [file("image.png", 10, "image/png")], types: ["Files"], getData: () => "" } })).toBe(true);
    expect(state.uploads).toEqual([]);
  });

  it("works the same in the chat over all projects, in Russian", async () => {
    const user = userEvent.setup();
    const { state, container } = await show({ projectId: null, locale: "ru" });
    await user.upload(await screen.findByLabelText("Прикрепить файлы"), [file("план.md", 100), file("огромный.zip", 5000)]);
    await waitFor(() => expect(state.uploads).toEqual(["план.md"]));
    expect(await screen.findByRole("alert")).toHaveTextContent("Файл больше 1 кБ.");
    await expectAccessible(container);
    await user.click(screen.getByRole("button", { name: "Убрать огромный.zip" }));
    await waitFor(() => expect(screen.getByText("Загружено файлов: 1 из 1")).toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "Отправить" }));
    await waitFor(() => expect(state.posted).toEqual([expect.objectContaining({ text: "", attachments: ["a1"] })]));
    expect(await screen.findByRole("link", { name: "план.md" })).toHaveAttribute("href", "/api/orchestrator/attachments/a1");
  });
});
