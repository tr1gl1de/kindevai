import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { Project, TaskListItem, TrackerProvider, TrackerSettings } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { errorMessage, useShownData } from "../../../ui/errors";
import { FormAlert } from "../../../ui/feedback";
import { useNotify } from "../../../ui/notify";
import { useProjectYouTrack } from "../../integrations/intakeApi";
import { TaskStateBadge } from "../../tasks/badges";
import { isTerminal, useTasks } from "../../tasks/api";
import { useHolds } from "../../tasks/useHolds";
import { useSaveTrackerSettings, useStoreTrackerSettings, useTrackerSettings } from "./api";
import { useCategoryName } from "./useCategoryName";
import { toDraft, toRequest } from "./model";

const PROVIDERS: TrackerProvider[] = ["local", "youtrack"];
const LISTED = 10;

/**
 * Where the project's tasks come from. The switch needs a project without active agent tasks (owner decision
 * KIN-A-34 §12-3): they are checked before the question is asked and by the server on the confirmation.
 */
export function ProviderSection({ project, settings, canManage, unsaved }: {
  project: Project;
  settings: TrackerSettings;
  canManage: boolean;
  /** The board form holds unsaved changes. */
  unsaved: boolean;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const categoryName = useCategoryName();
  const youtrack = useShownData(useProjectYouTrack(project.id)); // after a refusal nothing of the link stays (KIN-574)
  const current = useTrackerSettings(project.id);
  const tasks = useTasks({ projectId: project.id, state: "" });
  const save = useSaveTrackerSettings(project.id);
  const store = useStoreTrackerSettings(project.id);
  const [asking, setAsking] = useState(false);
  const [blocked, setBlocked] = useState(0); // counts attempts, so a repeated one moves focus to the list again
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string>();
  const waits = useId();

  const other: TrackerProvider = settings.provider === "local" ? "youtrack" : "local";
  const linked = youtrack?.binding?.shortName;
  const unlinked = !!youtrack && !linked;
  const active = tasks.data?.tasks.filter((x) => !isTerminal(x.state)) ?? [];
  const cards = settings.columns.reduce((n, c) => n + c.count, 0);

  async function ask() {
    setError(undefined);
    setChecking(true);
    const fresh = await tasks.refetch();
    setChecking(false);
    if (fresh.isError) {
      setError(errorMessage(t, fresh.error));
      return;
    }
    if (fresh.data?.tasks.some((x) => !isTerminal(x.state))) {
      setBlocked((n) => n + 1);
      return;
    }
    setBlocked(0);
    setAsking(true);
  }

  async function confirm() {
    try {
      const next = await save.mutateAsync({ ...toRequest(settings, toDraft(settings), categoryName), provider: other });
      store(next);
      setBlocked(0);
      notify(t(`trackerSettings.switched_${other}`));
    } catch (err) {
      if (isApiError(err, "active_tasks")) {
        await tasks.refetch();
        setBlocked((n) => n + 1);
      } else if (isApiError(err, "conflict")) {
        // Nothing is being edited here: show the current settings and let the user decide again.
        await current.refetch();
        setError(t("trackerSettings.switchConflict"));
      } else if (isApiError(err, "workflow_unavailable")) {
        setError(t("trackerSettings.workflowUnavailable"));
      } else {
        setError(errorMessage(t, err));
      }
    } finally {
      setAsking(false);
    }
  }

  const switchButton = (
    <Button onClick={() => void ask()} disabled={unsaved} loading={checking} aria-describedby={unsaved ? waits : undefined}>
      {t(`trackerSettings.switchTo_${other}`)}
    </Button>
  );
  // Linked to YouTrack but on the built-in board: nothing is read from or written to YouTrack, which is easy to miss.
  const linkedUnused = settings.provider === "local" && !!linked;

  return (
    <>
      <FormAlert message={error} />
      {linkedUnused && (
        <Card tone="warn" title={t("trackerSettings.linkedUnusedTitle")} headingLevel={3} footer={canManage ? switchButton : undefined}>
          <p>{t("trackerSettings.linkedUnusedText", { shortName: linked })}</p>
        </Card>
      )}
      <div className="tracker-sources">
        {PROVIDERS.map((p) => (
          <Card
            key={p}
            title={t(`trackerSettings.${p}`)}
            headingLevel={3}
            className={p === settings.provider ? "tracker-source tracker-source-current" : "tracker-source"}
            actions={p === settings.provider ? <Badge tone="success">{t("trackerSettings.inUse")}</Badge> : undefined}
            // The notice above carries the switch when there is one.
            footer={canManage && p === other && !linkedUnused ? switchButton : undefined}
          >
            <p>{t(`trackerSettings.${p}Text`)}</p>
            {p === "youtrack" && linked && <p className="muted">{t("trackerSettings.youtrackLinked", { shortName: linked })}</p>}
          </Card>
        ))}
      </div>
      {settings.provider === "youtrack" && unlinked && (
        <div className="card warn">
          <p>{t("trackerSettings.youtrackUnlinked")}</p>
        </div>
      )}
      {canManage && <p className="muted">{t("trackerSettings.switchRule")}</p>}
      {canManage && unsaved && <p id={waits}>{t("trackerSettings.saveFirst")}</p>}
      {blocked > 0 && <BlockedBy key={blocked} projectId={project.id} tasks={active} refused={!tasks.data || active.length === 0} />}
      {asking && (
        <ConfirmDialog
          title={t(`trackerSettings.confirmTitle_${other}`)}
          text={t("trackerSettings.confirmText")}
          confirmLabel={t(`trackerSettings.switchTo_${other}`)}
          cancelLabel={t("trackerSettings.cancel")}
          tone="primary"
          busy={save.isPending}
          onConfirm={() => void confirm()}
          onCancel={() => setAsking(false)}
        >
          <ul className="tracker-consequences">
            {other === "local" ? (
              <>
                <li>{t("trackerSettings.confirmLocal_issues")}</li>
                <li>{t("trackerSettings.confirmLocal_intake")}</li>
                <li>{t("trackerSettings.confirmLocal_next")}</li>
              </>
            ) : (
              <>
                {cards > 0 && <li>{t("trackerSettings.confirmYoutrack_cards", { count: cards })}</li>}
                <li>{t("trackerSettings.confirmYoutrack_run")}</li>
                <li>{unlinked ? t("trackerSettings.confirmYoutrack_unlinked") : t("trackerSettings.confirmYoutrack_next")}</li>
              </>
            )}
          </ul>
        </ConfirmDialog>
      )}
    </>
  );
}

/** The active tasks that prevent the switch; the list follows the tasks, so it empties as they finish. */
function BlockedBy({ projectId, tasks, refused }: { projectId: string; tasks: TaskListItem[]; refused: boolean }) {
  const { t } = useTranslation();
  const { byTask: holds } = useHolds();
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  // Refused by the server with nothing in our list (it holds the newest tasks only): say so instead of "none left".
  const [unknown] = useState(refused);
  useEffect(() => heading.current?.focus(), []);
  const all = `/tasks?projectId=${encodeURIComponent(projectId)}`;
  const title =
    tasks.length > 0
      ? t("trackerSettings.blockedTitle", { count: tasks.length })
      : t(unknown ? "trackerSettings.blockedUnknownTitle" : "trackerSettings.unblockedTitle");
  return (
    <section className={tasks.length > 0 || unknown ? "card warn tracker-blocked" : "card tracker-blocked"} aria-labelledby={id}>
      <h3 id={id} ref={heading} tabIndex={-1}>
        {title}
      </h3>
      <p>{t(tasks.length > 0 || unknown ? "trackerSettings.blockedText" : "trackerSettings.unblockedText")}</p>
      {tasks.length > 0 && (
        <ul className="plain-list tracker-blocked-list">
          {tasks.slice(0, LISTED).map((x) => (
            <li key={x.id}>
              <Link to={`/tasks/${encodeURIComponent(x.id)}`} className="tap-link">
                {x.title}
              </Link>
              <TaskStateBadge state={x.state} reason={x.blockReason} holds={holds.get(x.id)} />
            </li>
          ))}
        </ul>
      )}
      {(tasks.length > LISTED || unknown) && (
        <Link to={all} className="tap-link">
          {t("trackerSettings.blockedMore")}
        </Link>
      )}
    </section>
  );
}
