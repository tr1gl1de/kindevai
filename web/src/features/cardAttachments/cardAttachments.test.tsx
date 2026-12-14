import { QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { CardAttachment, CardAttachments as CardFiles } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { json, server } from "../../test/msw";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { CardAttachments } from "./CardAttachments";

const att = (over: Partial<CardAttachment>): CardAttachment => ({
  id: "f1", name: "shot.png", size: 2048, contentType: "image/png", kind: "image", createdAt: "2026-12-11T09:00:00Z",
  uploadedBy: "u1", uploaderName: "alice", canDelete: true, ...over,
});
const limits = { maxFileBytes: 1000, maxCardBytes: 1500, maxCardFiles: 3 };
const file = (name: string, size: number) => new File([new Uint8Array(size)], name, { type: "text/plain" });

function render(locale: "en" | "ru" = "en") {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return renderWithI18n(
    <QueryClientProvider client={client}>
      <CardAttachments issueKey="DEMO-7" />
    </QueryClientProvider>,
    locale,
  );
}

describe("card attachments (KIN-250)", () => {
  it("lists files with previews and removed ones, checks the card's limits before uploading and uploads", async () => {
    const state: { data: CardFiles } = {
      data: { canUpload: true, limits, attachments: [
        att({ size: 200 }),
        att({ id: "f2", name: "old.pdf", kind: "document", contentType: "application/pdf", size: 100, canDelete: false,
          purgedAt: "2026-12-11T10:00:00Z", purgeReason: "card_done" }),
      ] },
    };
    let uploads = 0;
    server.use(
      http.get("/api/issues/DEMO-7/attachments", () => json(state.data)),
      http.post("/api/issues/DEMO-7/attachments", async ({ request }) => {
        const name = /filename="([^"]+)"/.exec(await request.text())?.[1] ?? "";
        uploads++;
        if (name === "tool.exe") return json({ error: "unsupported_type", message: "no" }, 415);
        const a = att({ id: `n${uploads}`, name, kind: "text", contentType: "text/plain", size: 300 });
        state.data = { ...state.data, attachments: [...state.data.attachments, a] };
        return json(a, 201);
      }),
    );
    const { container } = await render();
    const list = await screen.findByRole("list", { name: "Files" });
    expect(within(list).getByRole("img", { name: "shot.png" })).toHaveAttribute("src", "/api/issues/DEMO-7/attachments/f1");
    expect(within(list).getByRole("link", { name: "shot.png" })).toHaveAttribute("href", "/api/issues/DEMO-7/attachments/f1");
    expect(within(list).getByText("Removed after the card was done")).toBeInTheDocument();
    expect(within(list).queryByRole("link", { name: "old.pdf" })).not.toBeInTheDocument();

    const user = userEvent.setup();
    const input = screen.getByLabelText("Attach files");
    expect(input).toHaveAccessibleDescription(/Up to 3 files/);
    await user.upload(input, [file("notes.md", 300), file("big.log", 2000), file("tool.exe", 10), file("more.txt", 10)]);
    const ups = await screen.findByRole("list", { name: "Uploads" });
    expect(within(ups).getByText("The file is larger than 1 kB.")).toBeInTheDocument();
    expect(within(ups).getByText("A card carries at most 3 files.")).toBeInTheDocument(); // 1 stored + 2 picked
    expect(await within(ups).findByText("This file type is not accepted.")).toBeInTheDocument();
    await waitFor(() => expect(uploads).toBe(2)); // refused files never left the browser
    expect(await within(list).findByRole("link", { name: "notes.md" })).toBeInTheDocument();
    await expectAccessible(container);
    await user.click(within(ups).getByRole("button", { name: "Dismiss big.log" }));
    expect(within(ups).queryByText("big.log")).not.toBeInTheDocument();
  });

  it("deletes a file after confirmation, hides upload and delete without rights, and is translated to Russian", async () => {
    const deleted: string[] = [];
    let data: CardFiles = { canUpload: false, limits, attachments: [att({ id: "f1", name: "secret.txt", kind: "text" }),
      att({ id: "f3", name: "theirs.txt", kind: "text", canDelete: false })] };
    server.use(
      http.get("/api/issues/DEMO-7/attachments", () => json(data)),
      http.delete("/api/issues/DEMO-7/attachments/:id", ({ params }) => {
        deleted.push(String(params.id));
        data = { ...data, attachments: data.attachments.map((a) => (a.id === params.id
          ? { ...a, canDelete: false, purgedAt: "2026-12-11T10:00:00Z", purgeReason: "deleted" as const } : a)) };
        return new Response(null, { status: 204 });
      }),
    );
    const { container } = await render("ru");
    const list = await screen.findByRole("list", { name: "Файлы" });
    expect(screen.queryByLabelText("Прикрепить файлы")).not.toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: "Удалить theirs.txt" })).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(within(list).getByRole("button", { name: "Удалить secret.txt" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Удалить secret.txt?" });
    await expectAccessible(container);
    await user.click(within(dialog).getByRole("button", { name: "Удалить файл" }));
    await waitFor(() => expect(deleted).toEqual(["f1"]));
    expect(await within(list).findByText("Удалён")).toBeInTheDocument();
  });

  it("shows an empty state", async () => {
    server.use(http.get("/api/issues/DEMO-7/attachments", () => json({ canUpload: true, limits, attachments: [] })));
    await render();
    expect(await screen.findByText("No files yet.")).toBeInTheDocument();
  });
});
