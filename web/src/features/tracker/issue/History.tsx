import type { TFunction } from "i18next";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { BoardColumn, IssueDetail, IssueEvent, IssueLinkKind, IssuePriority } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { errorMessage } from "../../../ui/errors";
import { ErrorState } from "../../../ui/feedback";
import { RelativeTime } from "../../../ui/RelativeTime";
import { Skeleton } from "../../../ui/Skeleton";
import { columnTitle } from "../board/BoardCard";
import { HISTORY_LIMIT, useHistory } from "./api";
import { estimateText } from "./model";

const SHOWN = 8;
const PRIORITIES: readonly string[] = ["critical", "high", "normal", "low"] satisfies IssuePriority[];
const LINKS: readonly string[] = ["blocks", "blocked_by", "parent", "subtask", "relates"] satisfies IssueLinkKind[];

/** One history event as a sentence; unknown fields and values (a newer server) still read. */
export function eventText(t: TFunction, lng: string, ev: IssueEvent, columns: readonly BoardColumn[]): string {
  const none = t("issue.ev_none");
  const changed = (field: string, from: string, to: string) => t("issue.ev_changed", { field, from: from || none, to: to || none });
  switch (ev.field) {
    case "created":
    case "description":
      return t(`issue.ev_${ev.field}`);
    case "title":
      return t("issue.ev_title", { from: ev.old, to: ev.new });
    case "priority": {
      const name = (v: string) => (PRIORITIES.includes(v) ? t(`board.priority_${v as IssuePriority}`) : v);
      return changed(t("board.priority"), name(ev.old), name(ev.new));
    }
    case "assignee": {
      const name = (v: string, text?: string) => (v === "agent" ? t("board.agent") : v ? text || t("issue.someone") : t("board.unassigned"));
      return changed(t("board.assignee"), name(ev.old, ev.oldText), name(ev.new, ev.newText));
    }
    case "labels":
      return changed(t("board.labels"), ev.oldText ?? "", ev.newText ?? "");
    case "estimate": {
      const time = (v: string) => (v ? estimateText(Number(v), lng) : "");
      return changed(t("board.estimateLabel"), time(ev.old), time(ev.new));
    }
    case "repository":
      return changed(t("tasks.startRepository"), ev.old, ev.new);
    case "blockedNote":
      return ev.new ? t("issue.ev_noteSet", { note: ev.new }) : t("issue.ev_noteCleared");
    case "column": {
      const name = (text: string | undefined, raw: string) => {
        const c = columns.find((x) => x.name === text);
        // The agent's events hold column ids; a deleted column has no name left.
        return c ? columnTitle(t, c) : text || (ev.actor === "agent" ? t("issue.ev_deletedColumn") : raw);
      };
      return t("issue.ev_column", { from: name(ev.oldText, ev.old), to: name(ev.newText, ev.new) });
    }
    case "link": {
      const [kind = "", key = ""] = (ev.new || ev.old).split(" ");
      const link = LINKS.includes(kind) ? `${t(`issue.link_${kind as IssueLinkKind}`)} ${key}` : `${kind} ${key}`;
      return t(ev.new ? "issue.ev_linkAdded" : "issue.ev_linkRemoved", { link });
    }
    case "comment":
      return t(ev.new === "edited" ? "issue.ev_comment_edited" : ev.new === "deleted" ? "issue.ev_comment_deleted" : "issue.ev_comment_added");
    case "run":
      return t(ev.old === "forced" ? "issue.ev_run_forced" : ev.old === "auto_run_column" ? "issue.ev_run_auto" : "issue.ev_run");
    default:
      return t("issue.ev_other", { field: ev.field });
  }
}

/** The card's history, newest first. */
export function History({ issue, columns }: { issue: IssueDetail; columns: readonly BoardColumn[] }) {
  const { t, i18n } = useTranslation();
  const history = useHistory(issue.key);
  const [all, setAll] = useState(false);
  const events = [...(history.data ?? [])].reverse();
  const actor = (ev: IssueEvent) =>
    ev.actor === "agent" ? t("issue.agent") : ev.actor === "system" ? t("issue.system") : ev.actorName || t("issue.someone");
  return (
    <Card title={t("issue.history")} className="issue-history" flat>
      {history.isPending && <Skeleton variant="text" />}
      {history.isError && <ErrorState message={errorMessage(t, history.error)} onRetry={() => void history.refetch()} />}
      <ol className="plain-list touch-links">
        {(all ? events : events.slice(0, SHOWN)).map((ev, i) => (
          <li key={events.length - i} data-author={ev.actor === "agent" ? "agent" : undefined}>
            <p>{eventText(t, i18n.language, ev, columns)}</p>
            <p className="muted small">
              {actor(ev)} · <RelativeTime iso={ev.at} />
              {ev.field === "run" && ev.new && (
                <>
                  {" · "}
                  <Link to={`/tasks/${encodeURIComponent(ev.new)}`}>{t("issue.openTask")}</Link>
                </>
              )}
            </p>
          </li>
        ))}
      </ol>
      {all && events.length >= HISTORY_LIMIT && <p className="muted">{t("issue.historyTruncated", { count: HISTORY_LIMIT })}</p>}
      {events.length > SHOWN && (
        <Button variant="ghost" size="sm" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? t("issue.historyFewer") : t("issue.historyAll", { count: events.length })}
        </Button>
      )}
    </Card>
  );
}
