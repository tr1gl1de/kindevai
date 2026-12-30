import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import type {
  AddLinkRequest,
  BlockerList,
  Board,
  BoardColumn,
  CardAttachments,
  CommentRequest,
  CreateIssueRequest,
  IssueCard,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueRef,
  IssueRun,
  LabelRequest,
  MoveIssueRequest,
  PatchIssueRequest,
  RunIssueRequest,
  RunIssueResponse,
  StartImportRequest,
  TrackerImportStatus,
  TrackerSettings,
  TrackerSettingsRequest,
} from "./types";

// KIN-240: the tracker's wire models are pinned by Go golden files (internal/tracker/adapters/httpapi/testdata).
// Each sample below is typed with `satisfies`, so the typecheck fails when a field is missing, extra or of the wrong
// type, and the test fails when the Go output differs from the sample. Change models.go, the goldens (go test
// -update), types.ts and this file together.
const goldenDir = join(dirname(fileURLToPath(import.meta.url)), "../../../internal/tracker/adapters/httpapi/testdata");

function golden(name: string): unknown {
  return JSON.parse(readFileSync(join(goldenDir, `${name}.golden.json`), "utf8"));
}

const at = "2026-12-11T09:00:00Z";

const columns = [
  { id: "c-todo", name: "To do", position: 0, category: "todo", count: 1 },
  { id: "c-doing", name: "In progress", position: 1, category: "in_progress", wipLimit: 3, count: 1 },
  { id: "c-done", name: "Done", position: 2, category: "done", count: 0 },
] satisfies BoardColumn[];

const card = {
  id: "i-2",
  key: "DEMO-2",
  number: 2,
  columnId: "c-doing",
  rank: "i",
  title: "Add login page",
  priority: "high",
  assignee: "agent",
  assigneeName: "Kindevai agent",
  labelIds: ["l-ui"],
  estimateMinutes: 120,
  blockedNote: "waiting for the design",
  blockedBy: ["DEMO-1"],
  task: { id: "t-9", state: "BLOCKED", blockReason: "runner" },
  updatedAt: at,
  version: 4,
} satisfies IssueCard;

const samples = {
  blockers: {
    generatedAt: "2026-12-11T09:00:00Z",
    blockers: [
      {
        id: "dependency/i-2/i-1",
        kind: "dependency",
        projectId: "p1",
        projectName: "Demo",
        title: "Add login page",
        issue: {
          provider: "local",
          key: "DEMO-2",
          href: "/issues/DEMO-2",
        },
        priority: "high",
        since: "2026-12-11T09:00:00Z",
        who: {
          kind: "user",
          id: "u1",
          label: "max",
        },
        action: "finish_issue",
        where: {
          href: "/issues/DEMO-1",
        },
        blockedBy: {
          key: "DEMO-1",
          title: "Design",
          href: "/issues/DEMO-1",
        },
        chain: ["DEMO-1", "DEMO-3"],
        chainLength: 2,
        root: {
          key: "DEMO-3",
          title: "Docs",
          href: "/issues/DEMO-3",
          who: {
            kind: "owner",
          },
          kind: "approval_plan",
        },
        impact: 2,
        actionable: true,
        mine: true,
      },
      {
        id: "cli_limit/t-9",
        kind: "cli_limit",
        projectId: "p2",
        projectName: "Legacy",
        title: "Billing",
        issue: {
          provider: "youtrack",
          key: "LEG-7",
        },
        taskId: "t-9",
        taskState: "BLOCKED",
        stepKey: "api",
        stepTitle: "API",
        since: "2026-12-11T09:00:00Z",
        who: {
          kind: "system",
        },
        action: "wait",
        where: {
          href: "/agents",
        },
        detail: "usage limit",
        agent: "codex",
        runnerId: "r1",
        retryAt: "2026-12-11T10:00:00Z",
        impact: 1,
        actionable: false,
        mine: false,
      },
      {
        id: "approval_plan/t-8/a-1",
        kind: "approval_plan",
        projectId: "p2",
        projectName: "Legacy",
        title: "Manual task",
        taskId: "t-8",
        taskState: "AWAITING_APPROVAL",
        since: "2026-12-11T09:00:00Z",
        who: {
          kind: "owner",
        },
        action: "approve_plan",
        where: {
          href: "/approvals/a-1",
        },
        impact: 1,
        actionable: false,
        mine: false,
      },
    ],
    summary: {
      total: 3,
      mine: 1,
      byKind: {
        approval_plan: 1,
        cli_limit: 1,
        dependency: 1,
      },
      byWho: {
        owner: 1,
        system: 1,
        user: 1,
      },
    },
    truncated: true,
  } satisfies BlockerList,
  issue_ref: { provider: "local", key: "DEMO-2", href: "/issues/DEMO-2" } satisfies IssueRef,
  board: {
    projectId: "p1",
    provider: "local",
    version: 7,
    columns,
    issues: [
      {
        id: "i-1",
        key: "DEMO-1",
        number: 1,
        columnId: "c-todo",
        rank: "a",
        title: "Design",
        priority: "normal",
        labelIds: [],
        updatedAt: at,
        version: 4,
      },
      {
        ...card,
        blocks: ["DEMO-5"],
        relations: { blockedBy: 1, blocks: 1, subtasks: { done: 1, total: 2 }, parent: true },
        blockers: [
          {
            kind: "runner_offline",
            since: at,
            who: { kind: "owner" },
            action: "start_runner",
          },
          {
            kind: "dependency",
            since: at,
            who: { kind: "user", id: "u1", label: "max" },
            action: "finish_issue",
            blockedBy: "DEMO-1",
          },
        ],
      },
    ],
    labels: [{ id: "l-ui", name: "ui", color: "#3b82f6" }],
    doneTruncated: true,
  } satisfies Board,
  board_archive: {
    projectId: "p1",
    provider: "youtrack",
    version: 8,
    columns: [],
    issues: [],
    labels: [],
    doneTruncated: false,
    youtrackProject: { key: "SHOP", href: "https://youtrack.example/issues/SHOP" },
  } satisfies Board,
  issue: {
    ...card,
    projectId: "p1",
    description: "## Goal\nA login page.",
    createdBy: "u1",
    createdByName: "Max",
    createdAt: at,
    links: [
      { kind: "blocked_by", issue: { id: "i-1", key: "DEMO-1", title: "Design", done: false } },
      { kind: "relates", issue: { id: "i-3", key: "DEMO-3", title: "Docs", done: true } },
      { kind: "subtask", issue: { id: "i-4", key: "DEMO-4", title: "Accounts", done: false } },
      { kind: "parent", issue: { id: "i-5", key: "DEMO-5", title: "Form", done: true } },
    ],
    canRun: true,
    canManage: true,
    runVersion: "3f2a9c1e7b4d5a60",
    provider: "local",
    youtrackProject: { key: "SHOP", href: "https://youtrack.example/issues/SHOP" },
    source: { provider: "youtrack", key: "SHOP-12", href: "https://youtrack.example/issue/SHOP-12" },
  } satisfies IssueDetail,
  comments: [
    {
      id: "m1",
      authorKind: "user",
      authorId: "u1",
      authorName: "Max",
      body: "Please add SSO.",
      createdAt: at,
      editedAt: "2026-12-11T10:00:00Z",
      deleted: false,
    },
    { id: "m2", authorKind: "agent", taskId: "t-9", body: "Plan is ready.", createdAt: at, deleted: false },
    { id: "m3", authorKind: "system", body: "", createdAt: at, deleted: true },
  ] satisfies IssueComment[],
  history: [{ at, actor: "user:u1", field: "column", old: "c-todo", new: "c-doing", actorName: "Max", oldText: "To do",
    newText: "In progress" }] satisfies IssueEvent[],
  issue_runs: [
    { taskId: "t-9", state: "BLOCKED", blockReason: "runner", current: true, startedAt: "2026-12-11T10:00:00Z", startedBy: "u1",
      startedByName: "Max" },
    { taskId: "t-3", state: "COMPLETED", current: false },
  ] satisfies IssueRun[],
  settings: {
    projectId: "p1",
    provider: "local",
    key: "DEMO",
    keyLocked: true,
    version: 7,
    autoRunColumnId: "c-doing",
    stateMap: { VERIFYING: "in_progress" },
    defaultStateMap: { VERIFYING: "review" },
    columns,
  } satisfies TrackerSettings,
  create_issue: {
    title: "Add login",
    description: "## Goal",
    columnId: "c-todo",
    priority: "high",
    assignee: "agent",
    labelIds: ["l-ui"],
    estimateMinutes: 120,
  } satisfies CreateIssueRequest,
  patch_issue: {
    version: 4,
    title: "Add login",
    description: "## Goal",
    priority: "critical",
    assignee: "user:u1",
    labelIds: ["l-ui"],
    estimateMinutes: 120,
    blockedNote: "",
  } satisfies PatchIssueRequest,
  move_issue: {
    columnId: "c-done",
    afterId: "i-1",
    beforeId: "i-3",
    version: 4,
    cancelTask: true,
  } satisfies MoveIssueRequest,
  run_issue: { force: true, version: "3f2a9c1e7b4d5a60" } satisfies RunIssueRequest,
  run_response: { taskId: "t-9" } satisfies RunIssueResponse,
  add_link: { kind: "blocked_by", issueKey: "DEMO-1" } satisfies AddLinkRequest,
  comment: { body: "LGTM" } satisfies CommentRequest,
  settings_request: {
    version: 7,
    provider: "local",
    key: "DEMO",
    autoRunColumnId: "c-doing",
    stateMap: { VERIFYING: "review" },
    columns: [
      { id: "c-todo", name: "To do", category: "todo" },
      { name: "QA", category: "review", wipLimit: 2 },
    ],
  } satisfies TrackerSettingsRequest,
  import: {
    available: true,
    sourceProject: "SHOP",
    import: {
      id: "im1",
      state: "failed",
      sourceProject: "SHOP",
      canContinue: true,
      error: "source_unavailable",
      truncated: true,
      counts: {
        found: 15, pending: 5, imported: 4, existing: 3, deleted: 2, skipped: 1, attachments: 6, comments: 7, commentsSkipped: 8,
        labelsSkipped: 9, textsCut: 10, links: 11, linksSkipped: 12,
      },
      states: [{ name: "Open", count: 9, columnId: "c-todo" }],
      skipped: [{ key: "SHOP-4", reason: "restricted" }],
      createdAt: at,
      finishedAt: "2026-12-11T10:00:00Z",
    },
  } satisfies TrackerImportStatus,
  import_start: { importId: "im1", stateColumns: { Open: "c-todo" } } satisfies StartImportRequest,
  label: { name: "ui", color: "#3b82f6" } satisfies LabelRequest,
  card_attachments: {
    attachments: [
      { id: "f1", name: "shot.png", size: 2048, contentType: "image/png", kind: "image", createdAt: at, uploadedBy: "u1",
        uploaderName: "Max", canDelete: true },
      { id: "f2", name: "spec.pdf", size: 4096, contentType: "application/pdf", kind: "document", createdAt: at,
        uploadedBy: "u2", purgedAt: "2026-12-11T10:00:00Z", purgeReason: "card_done", canDelete: false },
    ],
    limits: { maxFileBytes: 20971520, maxCardBytes: 52428800, maxCardFiles: 10 },
    canUpload: true,
  } satisfies CardAttachments,
};

describe("tracker API contract", () => {
  it.each(Object.entries(samples))("%s matches the Go golden file", (name, sample) => {
    expect(golden(name)).toEqual(sample);
  });
});
