import { useTranslation } from "react-i18next";
import type { YouTrackIssue } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { DataTable, DENSE_LIST_BELOW, type Column } from "../../../ui/DataTable";
import { RelationCount } from "../../../ui/RelationCount";
import { RelativeTime } from "../../../ui/RelativeTime";
import { cardBlockerLine } from "../../blockers/who";
import { TaskStateBadge } from "../../tasks/badges";

/** The issues as a list: the facts of a card, a line each. */
export function IssueTable({ issues, href }: { issues: YouTrackIssue[]; href: (id: string) => string }) {
  const { t } = useTranslation();
  const columns: Column<YouTrackIssue>[] = [
    {
      key: "issue",
      header: t("youtrackIssues.colIssue"),
      className: "cell-main",
      linkText: (i) => i.summary || i.id,
      render: (i) => (
        <div className="muted">
          {i.id}
          {i.restricted && <> <Badge>{t("youtrackIssues.restricted")}</Badge></>}
          {i.relations && <> <RelationCount {...i.relations} /></>}
        </div>
      ),
    },
    { key: "state", header: t("youtrackIssues.state"), inList: "facts", render: (i) => i.state || "—" },
    {
      key: "agent",
      header: t("board.agentTask"),
      inList: "status",
      render: (i) =>
        i.task ? (
          <>
            <TaskStateBadge state={i.task.state} reason={i.task.blockReason} holds={i.blockers} />
            {i.blockers && <div className="muted small">{cardBlockerLine(t, i.blockers)}</div>}
          </>
        ) : null,
    },
    { key: "priority", header: t("board.priority"), inList: "facts", hideBelow: 900, render: (i) => i.priority || "—" },
    {
      key: "tags",
      header: t("youtrackIssues.tags"),
      hideBelow: 1040,
      className: "cell-clip",
      render: (i) => i.tags.join(", ") || "—",
    },
    { key: "assignee", header: t("board.assignee"), hideBelow: 760, className: "cell-clip", render: (i) => i.assigneeName || i.assigneeLogin || "—" },
    { key: "updated", header: t("youtrackIssues.colUpdated"), inList: "facts", className: "cell-nowrap", render: (i) => <RelativeTime iso={i.updatedAt} /> },
  ];
  return <DataTable caption={t("youtrackIssues.list")} columns={columns} rows={issues} rowKey={(i) => i.id} rowHref={(i) => href(i.id)} listBelow={DENSE_LIST_BELOW} />;
}
