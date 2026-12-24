// KIN-270: the first visit carries only the messages it can show; pages still know every code.
import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import { ApiError } from "../api/client";
import { coreErrorMessage } from "./coreErrors";
import { errorMessage } from "./errors";

const t = ((key: string) => key) as unknown as TFunction;
const refused = (code: string, detail?: string) => new ApiError(400, code, undefined, detail);

describe("messages of a failed request", () => {
  it("names a validation error on a page, and never an unknown one by its code", () => {
    expect(errorMessage(t, refused("validation", "branch_format"))).toBe("validation.branch_format");
    expect(errorMessage(t, refused("validation", "something_new"))).toBe("errors.unknown");
  });

  it.each([
    ["invitation_expired", "invite.invitation_expired"],
    ["recovery_used", "recover.recovery_used"],
    ["already_decided", "approvals.err_already_decided"],
    ["hidden_text", "approvals.err_hidden_text"],
    ["active_tasks", "errors.active_tasks"],
  ])("a page explains %s; the first visit has no string for it", (code, key) => {
    expect(errorMessage(t, refused(code))).toBe(key);
    expect(coreErrorMessage(t, refused(code))).toBe("errors.unknown");
  });

  it.each(["network", "rate_limited", "forbidden", "maintenance", "not_found"])("both explain %s", (code) => {
    expect(coreErrorMessage(t, refused(code))).toBe(`errors.${code}`);
    expect(errorMessage(t, refused(code))).toBe(`errors.${code}`);
  });
});
