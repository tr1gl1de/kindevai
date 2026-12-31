// The files of the orchestrator's chat as the server gives them: the fields of a file, its kinds, the limits of one
// message, the codes of a refusal and how a file is uploaded and sent are pinned by a Go golden file
// (internal/orchestrator/adapters/httpapi/testdata/chat_attachments.golden.json, written by the handler's own test).
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { AttachmentErrorCode, AttachmentKind, AttachmentLimits, ChatAttachment } from "../../api/types";
import { json, server } from "../../test/msw";
import { attachmentCodes, attachmentError } from "../planDiscussion/api";
import { chatFiles, chatFileUrl } from "./api";

const path = join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/orchestrator/adapters/httpapi/testdata/chat_attachments.golden.json");

interface Golden {
  attachment: ChatAttachment;
  attachmentFields: string[];
  errors: Record<string, number>;
  kinds: string[];
  limits: Record<string, number>;
  messageErrors: Record<string, number>;
  postFields: string[];
  refusal: { error: string; message: string; limit: number };
  unavailable: Record<string, number>;
  upload: { method: string; part: string; path: string };
}

// A key the type gains or loses does not compile here until this list follows it.
const FIELDS: Record<keyof ChatAttachment, true> = { id: true, name: true, size: true, contentType: true, kind: true, createdAt: true };
const KINDS: Record<AttachmentKind, true> = { image: true, video: true, text: true, document: true, archive: true };
const LIMITS: Record<keyof AttachmentLimits, true> = { maxFileBytes: true, maxMessageBytes: true, maxFiles: true };
const CODES: Record<AttachmentErrorCode, true> = { file_too_large: true, message_too_large: true, too_many_files: true, unsupported_type: true,
  empty_file: true, quota_exceeded: true, upload_busy: true, drafts_too_large: true };

// The golden file comes with the server's part of the feature: a checkout from before it has nothing to compare with.
describe.skipIf(!existsSync(path))("chat attachments contract (Go golden file)", () => {
  const golden = () => JSON.parse(readFileSync(path, "utf8")) as Golden;

  it("a file has the server's fields and one of its kinds", () => {
    const g = golden();
    expect(Object.keys(FIELDS).sort()).toEqual([...g.attachmentFields].sort());
    expect(Object.keys(g.attachment).sort()).toEqual(Object.keys(FIELDS).sort());
    expect(Object.keys(KINDS).sort()).toEqual([...g.kinds].sort());
  });

  it("the limits of one message are the server's three", () => {
    expect(Object.keys(LIMITS).sort()).toEqual(Object.keys(golden().limits).sort());
  });

  it("every refusal of a file is a code the page words, with its limit", () => {
    const g = golden();
    expect(Object.keys(CODES).sort()).toEqual(Object.keys(g.errors).sort());
    expect([...attachmentCodes].sort()).toEqual(Object.keys(g.errors).sort());
    expect(g.refusal.error in CODES).toBe(true);
    expect(typeof g.refusal.limit).toBe("number");
    // What the page is told when a message names a draft the server no longer has, and when files are off.
    expect(g.messageErrors).toHaveProperty("unknown_attachment", 400);
    expect(g.unavailable).toHaveProperty("attachments_unavailable", 503);
  });

  it("a file is uploaded the way the server takes it, refused the way it refuses, and sent by its id", async () => {
    const g = golden();
    const seen: { method: string; url: string; body: string }[] = [];
    server.use(
      http.all("/api/projects/p1/orchestrator/*", async ({ request }) => {
        seen.push({ method: request.method, url: new URL(request.url).pathname, body: await request.text() });
        return seen.length === 1 ? json(g.attachment, 201) : json(g.refusal, g.errors[g.refusal.error]);
      }),
    );
    const file = new File(["x"], "shot.png", { type: "image/png" });
    await expect(chatFiles("p1").upload(file, () => {}).done).resolves.toEqual(g.attachment);
    expect(seen[0]).toMatchObject({ method: g.upload.method, url: `/api/projects/p1/orchestrator/${g.upload.path}` });
    expect(seen[0]!.body).toContain(`name="${g.upload.part}"; filename="shot.png"`);
    expect(chatFileUrl("p1", g.attachment.id)).toBe(`/api/projects/p1/orchestrator/${g.upload.path}/${g.attachment.id}`);
    const refused = await chatFiles("p1").upload(file, () => {}).done.catch((e: unknown) => e);
    expect(attachmentError(refused)).toEqual({ code: g.refusal.error, limit: g.refusal.limit });
    // A message names its files in `attachments`, beside the words and the draft's key.
    expect(g.postFields).toEqual(expect.arrayContaining(["attachments", "requestKey", "text"]));
  });
});
