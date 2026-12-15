import type { IssueDetail, TrackerSettings } from "../../../api/types";

// KIN-246: test data for the card page.

export const issueFixture = (over: Partial<IssueDetail> = {}): IssueDetail => ({
  id: "i5",
  key: "DEMO-5",
  number: 5,
  columnId: "todo",
  rank: "i",
  title: "Show refund status",
  priority: "normal",
  labelIds: [],
  updatedAt: "2026-12-01T09:00:00Z",
  version: 4,
  projectId: "p1",
  description: "# Goal\nShow the **refund** state.",
  createdBy: "u1",
  createdByName: "owner",
  createdAt: "2026-11-30T09:00:00Z",
  links: [],
  canRun: true,
  canManage: true,
  runVersion: "rv1",
  provider: "local",
  ...over,
});

export const settingsFixture = (over: Partial<TrackerSettings> = {}): TrackerSettings => ({
  projectId: "p1",
  provider: "local",
  key: "DEMO",
  keyLocked: true,
  version: 1,
  stateMap: {},
  defaultStateMap: {},
  columns: [
    { id: "todo", name: "To do", position: 0, category: "todo", count: 1 },
    { id: "doing", name: "In progress", position: 1, category: "in_progress", count: 0 },
    { id: "stuck", name: "Blocked", position: 2, category: "blocked", count: 0 },
    { id: "done", name: "Shipped", position: 3, category: "done", count: 0 },
  ],
  ...over,
});
