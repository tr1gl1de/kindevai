import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../../api/client";
import type { IssueDetail, PatchIssueRequest } from "../../../api/types";
import { issueFixture } from "./fixtures";
import { cardKey, EditConflict, estimateText, parseEstimate, saveChanges } from "./model";

describe("estimates", () => {
  it.each([
    ["2h", 120],
    ["1d", 480],
    ["1w", 2400],
    ["1d 2h 30m", 630],
    ["1д 2ч", 600],
    ["45 м", 45],
    ["", null],
    ["soon", undefined],
    ["2", undefined],
    ["0h", undefined],
    ["99999w", undefined],
  ])("reads %j as %j minutes", (text, minutes) => expect(parseEstimate(text)).toBe(minutes));

  it("writes what it reads, in the user's language", () => {
    expect(estimateText(undefined, "en")).toBe("");
    expect(estimateText(90, "en")).toBe("1h 30m");
    expect(estimateText(480, "ru")).toBe("8ч");
    for (const m of [1, 59, 60, 480, 631]) for (const l of ["en", "ru"]) expect(parseEstimate(estimateText(m, l))).toBe(m);
  });
});

it("card keys: any case, a bare number, a picked suggestion", () => {
  expect(cardKey(" pay-3 ", "PAY-5")).toBe("PAY-3");
  expect(cardKey("3", "PAY-5")).toBe("PAY-3");
  expect(cardKey("PAY-3 Add a thing", "PAY-5")).toBe("PAY-3");
});

describe("saveChanges", () => {
  const base = issueFixture({ version: 4, description: "old" });
  /** A server with the card as `now`; the page still has `seen`. */
  function io(seen: IssueDetail, now: IssueDetail) {
    let server = now;
    let cached = seen;
    const patch = vi.fn<(req: PatchIssueRequest) => Promise<IssueDetail>>((req) => {
      if (req.version !== server.version) return Promise.reject(new ApiError(409, "conflict"));
      const { version: _v, ...changes } = req;
      server = { ...server, ...(changes as Partial<IssueDetail>), version: server.version + 1 };
      return Promise.resolve(server);
    });
    return { patch, current: () => cached, reload: () => Promise.resolve((cached = server)) };
  }

  it("repeats the save when something else on the card changed (the agent moved it)", async () => {
    const x = io(base, { ...base, columnId: "doing", version: 5 });
    const saved = await saveChanges(x, base, { description: "mine" });
    expect(saved).toMatchObject({ description: "mine", columnId: "doing", version: 6 });
    expect(x.patch).toHaveBeenCalledTimes(2);
  });

  it("stops when the same field changed, with the other text, and saves nothing", async () => {
    const x = io(base, { ...base, description: "theirs", version: 5 });
    const err = await saveChanges(x, base, { description: "mine", title: base.title }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(EditConflict);
    expect((err as EditConflict).fields).toEqual(["description"]);
    expect((err as EditConflict).theirs.description).toBe("theirs");
  });

  it("also stops when the page already polled the other change: it never overwrites it silently", async () => {
    const theirs = { ...base, description: "theirs", version: 5 };
    const x = io(theirs, theirs);
    await expect(saveChanges(x, base, { description: "mine" })).rejects.toBeInstanceOf(EditConflict);
    expect(x.patch).not.toHaveBeenCalled();
  });

  it("is no conflict when both wrote the same", async () => {
    const x = io(base, { ...base, labelIds: ["b", "a"], version: 5 });
    await expect(saveChanges(x, base, { labelIds: ["a", "b"] })).resolves.toMatchObject({ version: 6 });
  });

  it("passes other errors on", async () => {
    const x = { ...io(base, base), patch: () => Promise.reject(new ApiError(403, "forbidden")) };
    await expect(saveChanges(x, base, { title: "x" })).rejects.toMatchObject({ code: "forbidden" });
  });
});
