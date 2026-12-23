import { useTranslation } from "react-i18next";
import { ConfirmDialog } from "../../ui/ConfirmDialog";

/** KIN-422: asks before a message stops the agent, and names what it stops. `stops`: titles of steps, untrusted text. */
export function InterruptConfirm({ stops, onConfirm, onCancel }: { stops: string[]; onConfirm: () => void; onCancel: () => void }) {
  const { t } = useTranslation();
  return (
    <ConfirmDialog title={t("tasks.interruptTitle")} text={t("tasks.interruptText")} confirmLabel={t("taskFeed.interruptConfirm")}
      cancelLabel={t("tasks.interruptKeep")} tone="primary" onConfirm={onConfirm} onCancel={onCancel}>
      <p>{t("taskFeed.interruptStops", { count: stops.length })}</p>
      <ul className="task-feed-stops">{stops.map((s, i) => <li key={i}>{s}</li>)}</ul>
    </ConfirmDialog>
  );
}
