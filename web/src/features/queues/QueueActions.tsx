import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { QueueItem } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { Icon } from "../../ui/Icon";
import { moveUpIcon, pauseIcon, pinIcon, runIcon, interruptIcon, unpinIcon } from "../../ui/icons";
import { useNotify } from "../../ui/notify";
import { useProjects } from "../projects/api";
import { usePauseTask, useResumeTask } from "../tasks/api";
import { QUEUES_KEY } from "./api";
import { useQueueOrder, type OrderAction } from "./orderApi";
import { hasActions, rowActions } from "./rowActions";
import { FieldError } from "../../ui/FieldError";

const InterruptDialog = lazy(() => import("../tasks/InterruptDialog").then((m) => ({ default: m.InterruptDialog })));

/**
 * KIN-544: what a person can do with a row of the queue without leaving the page: put the task ahead of its priority
 * class (raise), pin it to the head, pause and resume it, interrupt the running attempt with a message. Which of them are
 * on offer follows the project role (rowActions); the server decides again and its refusal is shown under the row.
 * The queue is read again after every answer, so the row moves at once.
 */
export function QueueActions({ it }: { it: QueueItem }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const qc = useQueryClient();
  const project = useProjects().data?.find((p) => p.id === it.projectId);
  const order = useQueueOrder(it.taskId);
  const pause = usePauseTask(it.taskId);
  const resume = useResumeTask(it.taskId);
  const [interrupting, setInterrupting] = useState(false);
  const [error, setError] = useState<string>();
  const inFlight = useRef(false); // a second tap before the first answer must not send twice
  const can = rowActions(it, project);
  const dialog = interrupting && (
    // Outside the hasActions check: a poll that changes the row must not unmount the dialog while the person types.
    <Suspense fallback={null}>
      <InterruptDialog
        taskId={it.taskId}
        onClose={() => {
          setInterrupting(false);
          void qc.invalidateQueries({ queryKey: QUEUES_KEY });
        }}
      />
    </Suspense>
  );
  const bar = hasActions(can);
  if (!bar && !interrupting) return null;

  const busy = order.isPending || pause.isPending || resume.isPending || interrupting;
  const settle = (done: string) => ({
    onSuccess: () => notify(done),
    onError: (e: unknown) => setError(errorMessage(t, e)),
    onSettled: () => {
      inFlight.current = false;
      void qc.invalidateQueries({ queryKey: QUEUES_KEY });
    },
  });
  const reorder = (a: OrderAction) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setError(undefined);
    order.mutate(a, settle(a === "raise" ? t("queues.done_raise", { title: it.taskTitle }) : a === "pin" ? t("queues.done_pin", { title: it.taskTitle }) : t("queues.done_unpin", { title: it.taskTitle })));
  };
  const toggle = (on: boolean) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setError(undefined);
    (on ? pause : resume).mutate(undefined, settle(on ? t("queues.done_pause", { title: it.taskTitle }) : t("queues.done_resume", { title: it.taskTitle })));
  };

  return (
    <div className="queue-actions">
      {bar && (
      <>
      {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- buttons, not form fields: a named group (APG) */}
      <div role="group" aria-label={t("queues.actionsFor", { title: it.taskTitle })} className="queue-actions-bar">
        {can.raise && <Button size="sm" variant="ghost" icon={<Icon of={moveUpIcon} />} disabled={busy} onClick={() => reorder("raise")}>{t("queues.raise")}</Button>}
        {can.pin && <Button size="sm" variant="ghost" icon={<Icon of={pinIcon} />} disabled={busy} onClick={() => reorder("pin")}>{t("queues.pin")}</Button>}
        {can.unpin && <Button size="sm" variant="ghost" icon={<Icon of={unpinIcon} />} disabled={busy} onClick={() => reorder("unpin")}>{t("queues.unpin")}</Button>}
        {can.pause && <Button size="sm" variant="ghost" icon={<Icon of={pauseIcon} />} disabled={busy} onClick={() => toggle(true)}>{t("queues.pause")}</Button>}
        {can.resume && <Button size="sm" variant="ghost" icon={<Icon of={runIcon} />} disabled={busy} onClick={() => toggle(false)}>{t("queues.resume")}</Button>}
        {can.interrupt && <Button size="sm" variant="ghost" icon={<Icon of={interruptIcon} />} disabled={busy} onClick={() => setInterrupting(true)}>{t("queues.interrupt")}</Button>}
      </div>
      {error && <FieldError role="alert" className="small">{error}</FieldError>}
      </>
      )}
      {dialog}
    </div>
  );
}
