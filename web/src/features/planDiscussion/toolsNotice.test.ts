// KIN-666: the note that a run has no tracker tools is translated, not the server's English text.
import { describe, expect, it } from "vitest";
import type { DiscussionMessage } from "../../api/types";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { noticeText } from "./DiscussionPanel";

const note = { notice: "tracker_tools_off", text: "server text" } as DiscussionMessage;

describe("tracker_tools_off note", () => {
  it.each([["en", /without tracker tools/], ["ru", /без инструментов трекера/]] as const)("reads in %s", async (lng, expected) => {
    const i18n = await createI18n({ lng });
    await loadFullCatalogue(i18n);
    expect(noticeText(i18n.t, note)).toMatch(expected);
  });
});
