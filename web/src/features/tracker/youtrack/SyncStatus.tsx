import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { YouTrackBoardStatus } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { ToneIcon } from "../../../ui/Badge";
import { ExternalLink } from "../../../ui/ExternalLink";
import { formatDateTime } from "../../../ui/format";
import { errorMessage } from "../../../ui/errors";
import { FormAlert } from "../../../ui/feedback";
import { RelativeTime } from "../../../ui/RelativeTime";
import { useRefreshIssues, useSetBoardAccess } from "./api";

/** How old the issues are and what stands in the way of newer ones: always in view, so nobody takes a copy for YouTrack. */
export function SyncStatus({ projectId, status, isOwner }: { projectId: string; status: YouTrackBoardStatus; isOwner: boolean }) {
  const { t, i18n } = useTranslation();
  const refresh = useRefreshIssues(projectId);
  const { problem } = status;
  const ownerActs = problem === "unauthorized" || problem === "project_missing";
  return (
    <div className="youtrack-status">
      <div className="row youtrack-status-line">
        <output className="muted small">
          {status.syncedAt ? (
            <>
              {t("youtrackIssues.updated")} <RelativeTime iso={status.syncedAt} />
            </>
          ) : status.reading && !problem ? (
            t("youtrackIssues.reading", { count: status.read })
          ) : (
            t("youtrackIssues.neverRead")
          )}
        </output>
        <Button size="sm" variant="ghost" loading={refresh.isPending} loadingText={t("youtrackIssues.refreshing")} disabled={problem === "rate_limited"} onClick={() => refresh.mutate()}>
          {t("youtrackIssues.refresh")}
        </Button>
        <ExternalLink href={status.href} className="tap-link small">
          {t("youtrackIssues.openProject", { key: status.shortName })}
        </ExternalLink>
      </div>
      <FormAlert message={refresh.isError ? errorMessage(t, refresh.error) : undefined} />
      {problem && (
        <div className="youtrack-note warn-surface">
          <ToneIcon tone="warning" className="youtrack-note-icon" />
          <div>
            <p>
              <strong>{t(`youtrackIssues.problem_${problem}`, { key: status.shortName })}</strong>{" "}
              {problem === "rate_limited" && status.retryAt
                ? t("youtrackIssues.retryAt", { time: formatDateTime(status.retryAt, i18n.language) })
                : t(ownerActs && !isOwner ? "youtrackIssues.askOwner" : `youtrackIssues.problemDo_${problem}`)}
            </p>
            {ownerActs && isOwner && (
              <p>
                <Link className="tap-link" to={problem === "unauthorized" ? "/integrations" : `/projects/${encodeURIComponent(projectId)}/tracker`}>
                  {t(problem === "unauthorized" ? "youtrackIssues.toConnection" : "youtrackIssues.toLink")}
                </Link>
              </p>
            )}
          </div>
        </div>
      )}
      {status.columns === "issues" && !problem && <p className="muted small">{t("youtrackIssues.columnsFromIssues")}</p>}
      {status.truncated && <p className="muted small">{t("youtrackIssues.truncated")}</p>}
      {isOwner && <WhoSees projectId={projectId} status={status} />}
    </div>
  );
}

/** For the Owner: who sees these issues, and the switch. Closed to the members, it says what opening means first. */
function WhoSees({ projectId, status }: { projectId: string; status: YouTrackBoardStatus }) {
  const { t } = useTranslation();
  const save = useSetBoardAccess(projectId);
  const closed = status.access === "owner";
  // The switch is disabled while it saves, which lets the focus fall to the page: it comes back (KIN-635).
  const toggle = useRef<HTMLButtonElement>(null);
  const pressed = useRef(false);
  useEffect(() => {
    if (save.isPending || !pressed.current) return;
    pressed.current = false;
    if (document.activeElement === document.body) toggle.current?.focus();
  }, [save.isPending]);
  const press = () => {
    pressed.current = true;
    save.mutate(closed ? "members" : "owner");
  };
  const button = (
    <Button ref={toggle} size="sm" variant={closed ? "secondary" : "ghost"} loading={save.isPending} loadingText={t("youtrackIssues.saving")} onClick={press}>
      {t(closed ? "youtrackIssues.showMembers" : "youtrackIssues.hideMembers")}
    </Button>
  );
  // KIN-635: one tree for both states, so the switch stays the same element (and keeps the focus); the words that say who
  // sees the issues stand in a status, so the new state is announced.
  return (
    <div className={closed ? "youtrack-note" : undefined}>
      <div>
        <div className={closed ? undefined : "row youtrack-status-line"}>
          <p className={closed ? undefined : "muted small"}>
            <output>
              {closed ? (
                <>
                  <strong>{t("youtrackIssues.onlyYou")}</strong> {t("youtrackIssues.accessWarning")}
                </>
              ) : (
                t("youtrackIssues.membersSee")
              )}
            </output>
          </p>
          {button}
        </div>
        <FormAlert message={save.isError ? errorMessage(t, save.error) : undefined} />
      </div>
    </div>
  );
}
