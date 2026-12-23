import { useTranslation } from "react-i18next";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import type { TalkStop } from "./api";

/**
 * KIN-422: asks before a message stops the agent, and names what it stops. `again`: what was confirmed before is over, and
 * this is asked about something else.
 */
export function InterruptConfirm({ stops, again, onConfirm, onCancel }: { stops: TalkStop[]; again?: boolean; onConfirm: () => void; onCancel: () => void }) {
  const { t } = useTranslation();
  return (
    <ConfirmDialog title={t("tasks.interruptTitle")} text={t(again ? "taskFeed.interruptAgain" : "tasks.interruptText")} confirmLabel={t("taskFeed.interruptConfirm")}
      cancelLabel={t("tasks.interruptKeep")} tone="primary" onConfirm={onConfirm} onCancel={onCancel}>
      <p>{t("taskFeed.interruptStops", { count: stops.length })}</p>
      <ul className="task-feed-stops">{stops.map((s) => <li key={`${s.stepId}/${s.fence}`}>{s.title}</li>)}</ul>
    </ConfirmDialog>
  );
}
