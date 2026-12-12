import { useEffect, useId, useRef } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button } from "../../../ui/Button";
import { DescriptionList } from "../../../ui/DescriptionList";
import { ErrorState } from "../../../ui/feedback";
import { errorMessage } from "../../../ui/errors";
import { formatDuration } from "../../../ui/format";
import { Skeleton } from "../../../ui/Skeleton";
import { TaskStateBadge } from "../../tasks/badges";
import { useIssue } from "./api";

/**
 * A card opened from the board: a read-only side drawer with its description and fields, and the agent task when it
 * has one. Editing, comments and history belong to the card page (KIN-246). Modal: focus starts on Close, Tab stays
 * inside, Escape closes, the page behind is inert, focus goes back to the card.
 */
export function IssuePreview({ issueKey, onClose }: { issueKey: string; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const issue = useIssue(issueKey);
  const id = useId();
  const ref = useRef<HTMLDialogElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  }, [onClose]);

  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null;
    const host = ref.current?.closest(".dialog-backdrop");
    const others = [...document.body.children].filter((el) => el !== host && !el.hasAttribute("inert"));
    others.forEach((el) => el.setAttribute("inert", ""));
    closeRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close.current();
      if (e.key !== "Tab" || !ref.current) return;
      const items = [...ref.current.querySelectorAll<HTMLElement>("a[href], button:not([disabled])")];
      const first = items[0];
      const last = items[items.length - 1];
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last?.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first?.focus();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      others.forEach((el) => el.removeAttribute("inert"));
      if (opener?.isConnected) opener.focus();
    };
  }, []);

  const d = issue.data;
  return createPortal(
    <div className="dialog-backdrop board-drawer-backdrop">
      <dialog open ref={ref} aria-modal="true" aria-labelledby={`${id}-title`} className="dialog board-drawer" aria-busy={issue.isPending || undefined}>
        <div className="board-drawer-head">
          <p className="board-card-key">{issueKey}</p>
          <Button ref={closeRef} variant="ghost" onClick={onClose}>
            {t("board.close")}
          </Button>
        </div>
        <h2 id={`${id}-title`}>{d ? d.title : t("board.preview", { key: issueKey })}</h2>
        {issue.isPending && <Skeleton variant="card" lines={4} />}
        {issue.isError && <ErrorState message={errorMessage(t, issue.error)} onRetry={() => void issue.refetch()} />}
        {d && (
          <>
            <DescriptionList
              items={[
                { key: "priority", label: t("board.priority"), value: t(`board.priority_${d.priority}`) },
                {
                  key: "assignee",
                  label: t("board.assignee"),
                  value: d.assignee === "agent" ? t("board.agent") : d.assignee ? d.assigneeName || d.assignee : t("board.unassigned"),
                },
                ...(d.estimateMinutes !== undefined
                  ? [{ key: "estimate", label: t("board.estimateLabel"), value: formatDuration(d.estimateMinutes * 60_000, i18n.language) }]
                  : []),
                ...(d.blockedBy?.length ? [{ key: "blocked", label: t("board.blockedByLabel"), value: d.blockedBy.join(", ") }] : []),
                ...(d.blockedNote ? [{ key: "note", label: t("board.blockedNoteLabel"), value: d.blockedNote }] : []),
                ...(d.task ? [{ key: "task", label: t("board.agentTask"), value: <TaskStateBadge state={d.task.state} /> }] : []),
                ...(d.source?.href
                  ? [{
                      key: "source", // KIN-252
                      label: t("trackerImport.source"),
                      value: <a href={d.source.href} target="_blank" rel="noopener noreferrer">{d.source.key}</a>,
                    }]
                  : []),
              ]}
            />
            <h3>{t("board.description")}</h3>
            {d.description ? <p className="board-drawer-text">{d.description}</p> : <p className="muted">{t("board.noDescription")}</p>}
            {d.task && (
              <p>
                <Link to={`/tasks/${encodeURIComponent(d.task.id)}`}>{t("board.openTask")}</Link>
              </p>
            )}
          </>
        )}
      </dialog>
    </div>,
    document.body,
  );
}
