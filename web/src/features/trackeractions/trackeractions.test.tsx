// KIN-487: the tracker actions of a task in the right panel — outcomes, reasons in both languages, untrusted text as text.
import { QueryClientProvider } from "@tanstack/react-query";
import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { TrackerAction } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { en } from "../../i18n/locales/en";
import { ru } from "../../i18n/locales/ru";
import { json, server } from "../../test/msw";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { TRACKER_ACTIONS_POLL_MS, trackerPollMs } from "./api";
import { TRACKER_REASONS, TrackerActionsPanel } from "./TrackerActionsPanel";

const sha = "a".repeat(40);
const base = { createdAt: "2026-12-17T10:00:00Z", updatedAt: "2026-12-17T10:00:00Z" };
const actions: TrackerAction[] = [
  { ...base, kind: "close", issue: "KIN-5", commit: sha, commitUrl: `https://github.com/acme/app/commit/${sha}`, status: "rejected", reason: "commit_not_referencing_issue" },
  { ...base, kind: "comment", issue: "KIN-6", text: "<img src=x onerror=alert(1)> **done**", textCut: true, status: "applied" },
  { ...base, kind: "stage", issue: "KIN-7", stage: "In Review", commit: sha, status: "pending", reason: "awaiting_merge" },
];

async function show(list: TrackerAction[], locale: "en" | "ru" = "en") {
  server.use(http.get("/api/tasks/t1/tracker-actions", () => json({ actions: list })));
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  return renderWithI18n(<QueryClientProvider client={client}><TrackerActionsPanel taskId="t1" live={false} /></QueryClientProvider>, locale);
}

describe("tracker actions panel (KIN-487)", () => {
  it("lists who asked for what, its status and why it was refused, with a link to the commit", async () => {
    const { container } = await show(actions);
    const region = await screen.findByRole("region", { name: "Tracker actions" });
    const rows = within(region).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    expect(within(rows[0]!).getByText("Rejected")).toBeTruthy();
    expect(within(rows[0]!).getByText("The commit message does not name this issue.")).toBeTruthy();
    const link = within(rows[0]!).getByRole("link", { name: "Commit aaaaaaa on GitHub" });
    expect(link.getAttribute("href")).toBe(`https://github.com/acme/app/commit/${sha}`);
    expect(within(rows[1]!).getByText("Applied")).toBeTruthy();
    expect(within(rows[2]!).getByText("Move to “In Review”")).toBeTruthy();
    expect(within(rows[2]!).getByText("Waits until the commit is merged.")).toBeTruthy();
    await expectAccessible(container);
  });

  it("shows the agent's comment as plain text, never as markup", async () => {
    const { container } = await show(actions);
    await screen.findByRole("region", { name: "Tracker actions" });
    expect(container.querySelector("img")).toBeNull();
    expect(screen.getByText(/<img src=x onerror=alert\(1\)> \*\*done\*\*/)).toBeTruthy();
  });

  it("speaks Russian", async () => {
    await show(actions, "ru");
    const region = await screen.findByRole("region", { name: "Действия в трекере" });
    expect(within(region).getByText("Отклонено")).toBeTruthy();
    expect(within(region).getByText("В сообщении коммита нет номера этой задачи.")).toBeTruthy();
  });

  it("shows nothing while the agent asked for nothing", async () => {
    const { container } = await show([]);
    await new Promise((r) => setTimeout(r, 50));
    expect(container.querySelector(".tracker-actions")).toBeNull();
  });

  it("has an EN and a RU sentence for every reason code", () => {
    for (const code of TRACKER_REASONS) {
      expect([code, (en.trackerActions as Record<string, string>)[`reason_${code}`]]).toEqual([code, expect.any(String)]);
      expect([code, (ru.trackerActions as Record<string, string>)[`reason_${code}`]]).toEqual([code, expect.any(String)]);
    }
  });

  // Review: an action that waits for its merge is applied after the task stopped, so the list keeps being read.
  it("keeps reading while the task works or an action is pending, and stops otherwise", () => {
    expect(trackerPollMs({ live: true, pending: false })).toBe(TRACKER_ACTIONS_POLL_MS);
    expect(trackerPollMs({ live: false, pending: true })).toBe(TRACKER_ACTIONS_POLL_MS);
    expect(trackerPollMs({ live: false, pending: false })).toBe(false);
  });

  it("reads the list again while an action is pending although the task is not working", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let reads = 0;
      server.use(http.get("/api/tasks/t1/tracker-actions", () => {
        reads++;
        return json({ actions: actions.slice(2) });
      }));
      const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
      await renderWithI18n(<QueryClientProvider client={client}><TrackerActionsPanel taskId="t1" live={false} /></QueryClientProvider>);
      await screen.findByRole("region", { name: "Tracker actions" });
      expect(reads).toBe(1);
      await vi.advanceTimersByTimeAsync(TRACKER_ACTIONS_POLL_MS + 100);
      await vi.waitFor(() => expect(reads).toBeGreaterThan(1));
    } finally {
      vi.useRealTimers();
    }
  });
});
