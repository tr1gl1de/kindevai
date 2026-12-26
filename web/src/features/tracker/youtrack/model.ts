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

/** The label of an issue not everyone may see in YouTrack: the one label a board card still shows (KIN-685). */
export const RESTRICTED = " restricted";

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
    relations: i.relations,
    updatedAt: i.updatedAt,
    version: at,
  };
}

/** YouTrack's answer as the board the built-in tracker's components draw. */
export interface BoardWords {
  other: string;
  noState: string;
  restricted: string;
  moving: string;
  refused: (code: string, column: string) => string;
}

export function toBoard(projectId: string, b: YouTrackBoard, words: BoardWords): Board {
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
    issues: b.issues.map((i) => ({
      ...toCard(i),
      moving: i.move && !i.move.refused ? words.moving : undefined,
      moveRefused: i.move?.refused ? words.refused(i.move.refused, columnOfState(columns, b, i.move.to)) : undefined,
      moveDetail: i.move?.refused ? i.move.detail : undefined,
    })),
    labels: [{ id: RESTRICTED, name: words.restricted, color: "" }, ...tags.map((name) => ({ id: name, name, color: "" }))],
    doneTruncated: false,
  };
}

/** The name, as the board shows it, of the column that holds the state; the state itself when none does. */
const columnOfState = (columns: BoardColumn[], b: YouTrackBoard, state: string) =>
  columns.find((c) => b.columns.some((x) => x.id === c.id && x.states.includes(state)))?.name ?? state;

/** The board's answer with an issue in another column, until the server's own has it. */
export function moveIssue(b: YouTrackBoard, issueId: string, columnId: string): YouTrackBoard {
  const moving = b.issues.find((i) => i.id === issueId);
  const state = b.columns.find((c) => c.id === columnId)?.states[0];
  if (!moving || state === undefined || moving.columnId === columnId) return b;
  const by = (id: string) => (id === moving.columnId ? -1 : id === columnId ? 1 : 0);
  return {
    ...b,
    columns: b.columns.map((c) => ({ ...c, count: c.count + by(c.id), shown: c.shown + by(c.id) })),
    issues: [{ ...moving, columnId, state, move: { to: state } }, ...b.issues.filter((i) => i !== moving)],
  };
}

/** Why YouTrack did not take a move, as one of the sentences we have. */
export const refusalKind = (code: string): "rule" | "rights" | "gone" | "away" | "unsent" =>
  code === "unsent" ? "unsent" : code === "unauthorized" || code === "not_configured" ? "rights" : code === "not_found" || code === "http_404" ? "gone" : /^http_4\d\d$/.test(code) ? "rule" : "away";
