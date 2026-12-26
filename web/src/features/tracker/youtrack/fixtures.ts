import type { YouTrackBoard, YouTrackBoardStatus, YouTrackIssue, YouTrackIssuePage } from "../../../api/types";

// KIN-380: test data of a project on YouTrack.

export const AT = "2026-12-01T08:55:00Z";

export const status = (over: Partial<YouTrackBoardStatus> = {}): YouTrackBoardStatus => ({
  shortName: "SHOP",
  href: "https://yt.example/issues/SHOP",
  access: "members",
  reading: false,
  read: 0,
  syncedAt: AT,
  truncated: false,
  columns: "field",
  ...over,
});

export const issue = (n: number, over: Partial<YouTrackIssue> = {}): YouTrackIssue => ({
  id: `SHOP-${n}`,
  columnId: "c0",
  summary: `Issue ${n}`,
  state: "Open",
  priority: "Normal",
  tags: [],
  updatedAt: AT,
  resolved: false,
  ...over,
});

export const youtrackBoard = (over: Partial<YouTrackBoard> = {}): YouTrackBoard => ({
  status: status(),
  columns: [
    { id: "c0", name: "Open", states: ["Open"], resolved: false, count: 2, shown: 2 },
    { id: "c1", name: "In progress", states: ["In progress"], resolved: false, count: 1, shown: 1 },
    { id: "c2", name: "Done", states: ["Done"], resolved: true, count: 130, shown: 1 },
  ],
  issues: [
    issue(1, { summary: "Pay by card", priority: "Show-stopper", assigneeLogin: "anna", assigneeName: "Anna K", tags: ["checkout"] }),
    issue(2),
    issue(3, { columnId: "c1", state: "In progress", task: { id: "t3", state: "AWAITING_APPROVAL" },
      blockers: [{ kind: "approval_plan", since: AT, who: { kind: "owner" }, action: "approve_plan" }] }),
    issue(4, { columnId: "c2", state: "Done", resolved: true }),
  ],
  facets: { assignees: [{ login: "anna", name: "Anna K" }], priorities: ["Normal", "Show-stopper"], tags: ["checkout"], states: ["Open", "In progress", "Done"] },
  ...over,
});

export const issuePage = (over: Partial<YouTrackIssuePage> = {}): YouTrackIssuePage => ({
  status: status(),
  issue: issue(1, { summary: "Pay by card", priority: "Show-stopper", assigneeLogin: "anna", assigneeName: "Anna K", tags: ["checkout"] }),
  href: "https://yt.example/issue/SHOP-1",
  readAt: AT,
  loading: false,
  detail: {
    description: "Let people **pay by card**.",
    descriptionCut: false,
    reporter: "Maria",
    createdAt: AT,
    comments: [{ author: "Anna K", at: AT, text: "Visa first.", cut: false }],
    olderComments: false,
    attachments: [{ name: "mock-up.png", mime: "image/png", size: 2048 }],
    links: [
      { kind: "blocked_by", relation: "depends on", issueId: "SHOP-2", summary: "Issue 2", resolved: true, href: "https://yt.example/issue/SHOP-2", here: true },
      { kind: "relates", relation: "relates to", issueId: "OPS-9", resolved: false, href: "https://yt.example/issue/OPS-9", here: false },
    ],
  },
  ...over,
});
