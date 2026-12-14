import type { Board, BoardColumn, IssueCard, IssuePriority, YouTrackBoard, YouTrackIssue } from "../../../api/types";

// KIN-380: the pure logic of a YouTrack project's board and list. YouTrack's names are shown as they are written there.

export type IssuesView = "board" | "list";

export interface IssueFilters {
  /** A YouTrack login, "none" or "". */
  assignee: string;
  priority: string;
  tag: string;
  state: string;
  /** Only issues an agent has worked on. */
  agent: boolean;
  q: string;
}

export const NO_ISSUE_FILTERS: IssueFilters = { assignee: "", priority: "", tag: "", state: "", agent: false, q: "" };
const KEYS = ["assignee", "priority", "tag", "state", "agent", "q"] as const;

export function readIssueFilters(sp: URLSearchParams): IssueFilters {
  const at = (k: string) => sp.get(k) ?? "";
  return { assignee: at("assignee"), priority: at("priority"), tag: at("tag"), state: at("state"), agent: at("agent") === "true", q: at("q") };
}

/** Writes the filters into sp (empty ones removed); other parameters stay. */
export function writeIssueFilters(f: IssueFilters, sp: URLSearchParams): URLSearchParams {
  for (const k of KEYS) {
    const v = k === "agent" ? (f.agent ? "true" : "") : f[k].trim();
    if (v) sp.set(k, v);
    else sp.delete(k);
  }
  return sp;
}

export const issueFilterCount = (f: IssueFilters) => KEYS.filter((k) => (k === "agent" ? f.agent : f[k].trim())).length;

export const issuesBase = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/youtrack`;

export const issueHref = (projectId: string, issueId: string) => `/projects/${encodeURIComponent(projectId)}/youtrack/${encodeURIComponent(issueId)}`;

/** Our four levels for YouTrack's words: they decide the card's icon and edge, the word itself is shown. */
const LEVELS: Record<string, IssuePriority> = {
  "show-stopper": "critical", critical: "critical", blocker: "critical", "критический": "critical", "неотложная": "critical",
  major: "high", high: "high", "высокий": "high", "важный": "high",
  minor: "low", low: "low", "низкий": "low", "незначительный": "low",
};
export const priorityLevel = (name: string): IssuePriority => LEVELS[name.toLowerCase()] ?? "normal";

const RESTRICTED = " restricted";

function toCard(i: YouTrackIssue): IssueCard {
  const level = priorityLevel(i.priority);
  const at = Date.parse(i.updatedAt);
  return {
    id: i.id,
    key: i.id,
    number: Number(i.id.slice(i.id.lastIndexOf("-") + 1)),
    columnId: i.columnId ?? "",
    rank: "",
    title: i.summary || i.id,
    priority: level,
    priorityName: i.priority || undefined,
    assignee: i.assigneeLogin ? `user:${i.assigneeLogin}` : undefined,
    assigneeName: i.assigneeName || i.assigneeLogin,
    labelIds: i.restricted ? [RESTRICTED, ...i.tags] : i.tags,
    task: i.task,
    blockers: i.blockers,
    updatedAt: i.updatedAt,
    version: at,
  };
}

/** YouTrack's answer as the board the built-in tracker's components draw. */
export function toBoard(projectId: string, b: YouTrackBoard, words: { other: string; noState: string; restricted: string }): Board {
  const open = b.columns.filter((c) => !c.resolved);
  const columns = b.columns.map((c, position): BoardColumn => ({
    id: c.id,
    name: c.id === "other" ? words.other : c.name || words.noState,
    position,
    category: c.resolved ? "done" : c === open[0] ? "todo" : "in_progress",
    wipLimit: c.wipLimit,
    count: c.count,
    shown: c.shown,
    foreign: true,
  }));
  const tags = [...new Set(b.issues.flatMap((i) => i.tags))];
  return {
    projectId,
    provider: "youtrack",
    version: 0,
    columns,
    issues: b.issues.map(toCard),
    labels: [{ id: RESTRICTED, name: words.restricted, color: "" }, ...tags.map((name) => ({ id: name, name, color: "" }))],
    doneTruncated: false,
  };
}
