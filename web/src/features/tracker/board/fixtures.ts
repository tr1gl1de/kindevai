import type { Board, BoardColumn, IssueCard } from "../../../api/types";

// KIN-245: test data for the board (a small board with three columns).

export const column = (over: Partial<BoardColumn> & { id: string }): BoardColumn => ({
  name: over.id,
  position: 0,
  category: "todo",
  count: 0,
  ...over,
});

export const card = (over: Partial<IssueCard> & { id: string; columnId: string }): IssueCard => ({
  key: `DEMO-${over.id.replace(/\D/g, "") || "1"}`,
  number: Number(over.id.replace(/\D/g, "") || "1"),
  rank: "i",
  title: `Card ${over.id}`,
  priority: "normal",
  labelIds: [],
  updatedAt: "2026-12-01T09:00:00Z",
  version: 1,
  ...over,
});

/** Backlog (empty), To do (c1, c2, c3), In progress (c4, WIP limit 1, one card). */
export function boardFixture(over: Partial<Board> = {}): Board {
  return {
    projectId: "p1",
    provider: "local",
    version: 7,
    columns: [
      column({ id: "backlog", name: "Backlog", position: 0, category: "backlog", count: 0 }),
      column({ id: "todo", name: "To do", position: 1, category: "todo", count: 3 }),
      column({ id: "doing", name: "In progress", position: 2, category: "in_progress", wipLimit: 1, count: 1 }),
    ],
    issues: [
      card({ id: "c1", columnId: "todo", rank: "a", title: "Set up CI" }),
      card({ id: "c2", columnId: "todo", rank: "b", title: "Add login page", priority: "high", assignee: "agent",
        assigneeName: "", labelIds: ["l-ui"], estimateMinutes: 120 }),
      card({ id: "c3", columnId: "todo", rank: "c", title: "Write docs", assignee: "user:u2", assigneeName: "anna.k",
        blockedBy: ["DEMO-4"] }),
      card({ id: "c4", columnId: "doing", rank: "a", title: "Payment retries", priority: "critical",
        task: { id: "t9", state: "RUNNING" } }),
    ],
    labels: [{ id: "l-ui", name: "ui", color: "#3366ff" }],
    doneTruncated: false,
    ...over,
  };
}
