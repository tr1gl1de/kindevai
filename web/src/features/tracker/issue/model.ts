import { isApiError } from "../../../api/client";
import type { IssueDetail, PatchIssueRequest } from "../../../api/types";

// KIN-246: the card page's pure logic — estimates as people write them, and saving an edit without losing anyone's
// work when the card changed meanwhile. No React.

/** A day is 8 hours and a week 5 days, as in YouTrack. */
const UNIT_MINUTES: Record<string, number> = { w: 2400, d: 480, h: 60, m: 1, н: 2400, д: 480, ч: 60, м: 1 };
/** Ten working years: anything above is a typo. */
const MAX_ESTIMATE = 10 * 52 * 2400;

/** "1d 2h 30m" (or "1д 2ч 30м") in minutes; null for an empty text, undefined when it is not an estimate. */
export function parseEstimate(text: string): number | null | undefined {
  const s = text.trim().toLowerCase();
  if (!s) return null;
  if (s.length > 40 || !/^(\d{1,5}\s*[wdhmндчм]\s*)+$/u.test(s)) return undefined;
  let total = 0;
  for (const [, n = "0", unit = "m"] of s.matchAll(/(\d{1,5})\s*([wdhmндчм])/gu)) total += Number(n) * (UNIT_MINUTES[unit] ?? 0);
  return total > 0 && total <= MAX_ESTIMATE ? total : undefined;
}

/** Minutes in the form parseEstimate reads, in hours and minutes: 90 -> "1h 30m". */
export function estimateText(minutes: number | undefined, lng: string): string {
  if (minutes === undefined) return "";
  const [uh, um] = lng.startsWith("ru") ? ["ч", "м"] : ["h", "m"];
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  return [h > 0 ? `${h}${uh}` : "", m > 0 || h === 0 ? `${m}${um}` : ""].filter(Boolean).join(" ");
}

/** A card key as typed or picked: "pay-3", "PAY-3 Title" or just "3" become "PAY-3"; other text stays, for the server to judge. */
export function cardKey(text: string, like: string): string {
  const first = text.trim().split(/\s+/)[0] ?? "";
  const prefix = like.slice(0, like.lastIndexOf("-"));
  return /^\d+$/.test(first) ? `${prefix}-${first}` : first.toUpperCase();
}

export type IssueChanges = Omit<PatchIssueRequest, "version">;
export type EditedField = keyof IssueChanges;

/** A field's value as PATCH would send it, so the card and an edit compare alike. */
export function fieldValue(issue: IssueDetail, field: EditedField): string {
  switch (field) {
    case "labelIds":
      return [...issue.labelIds].sort().join(",");
    case "estimateMinutes":
      return String(issue.estimateMinutes ?? -1);
    default:
      return issue[field] ?? "";
  }
}

const changeValue = (c: IssueChanges, field: EditedField): string =>
  field === "labelIds" ? [...(c.labelIds ?? [])].sort().join(",") : String(c[field] ?? "");

/** Someone else changed a field this edit also changes: theirs is the card as it is now; nothing was saved. */
export class EditConflict extends Error {
  constructor(
    readonly theirs: IssueDetail,
    readonly fields: EditedField[],
  ) {
    super("edit conflict");
    this.name = "EditConflict";
  }
}

/** The edited fields someone else changed since base (to something other than this edit). */
export function clashes(base: IssueDetail, now: IssueDetail, changes: IssueChanges): EditedField[] {
  return (Object.keys(changes) as EditedField[]).filter((f) => {
    const value = fieldValue(now, f);
    return value !== fieldValue(base, f) && value !== changeValue(changes, f);
  });
}

const MAX_RETRIES = 4;

/**
 * Saves changes made while looking at base. The card's version also grows when the agent moves the card or someone
 * edits another field; such a 409 is no conflict for the user: the card is read again and the save repeated. Only a
 * field that changed under the edit throws EditConflict.
 */
export async function saveChanges(
  io: { current: () => IssueDetail; reload: () => Promise<IssueDetail>; patch: (req: PatchIssueRequest) => Promise<IssueDetail> },
  base: IssueDetail,
  changes: IssueChanges,
): Promise<IssueDetail> {
  let now = io.current();
  for (let tries = 0; ; tries++) {
    const fields = clashes(base, now, changes);
    if (fields.length > 0) throw new EditConflict(now, fields);
    try {
      return await io.patch({ ...changes, version: now.version });
    } catch (e) {
      if (!isApiError(e, "conflict") || tries >= MAX_RETRIES) throw e;
      now = await io.reload();
    }
  }
}

/** KIN-261: the project takes its tasks from YouTrack; its cards are there to read (the server refuses every write). */
export const isArchived = (issue: Pick<IssueDetail, "provider">) => issue.provider === "youtrack";
