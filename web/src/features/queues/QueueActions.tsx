import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { QueueItem } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { Menu } from "../../ui/Menu";
import { Icon } from "../../ui/Icon";
import { moveUpIcon, pauseIcon, pinIcon, runIcon, interruptIcon, unpinIcon } from "../../ui/icons";
import { useNotify } from "../../ui/notify";
import { useProjects } from "../projects/api";
import { usePauseTask, useResumeTask } from "../tasks/api";
import { QUEUES_KEY } from "./api";
import { useQueueOrder, type OrderAction } from "./orderApi";
import { hasActions, rowActions, type RowActions } from "./rowActions";
import { FieldError } from "../../ui/FieldError";

/** The order of offer: the first a row may take is its button. */
const ORDER = ["resume", "pause", "interrupt", "raise", "pin", "unpin"] as const satisfies readonly (keyof RowActions)[];
const ICONS = { resume: runIcon, pause: pauseIcon, interrupt: interruptIcon, raise: moveUpIcon, pin: pinIcon, unpin: unpinIcon };

/** The button that stands in the place of the pressed one. */
const SUCCESSOR: Record<OrderAction | "pause" | "resume", string> = { raise: "raise", pin: "unpin", unpin: "pin", pause: "resume", resume: "pause" };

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
  // KIN-635: the pressed button goes with the action it did, and the focus would fall to the page. It moves to the button
  // that took its place (the first one otherwise), unless the person has put it elsewhere meanwhile.
  const group = useRef<HTMLDivElement>(null);
  const pressed = useRef<{ next: string; offered: string }>(undefined);
  const offered = Object.entries(can).filter(([, on]) => on).map(([name]) => name).join(" ");
  const press = (a: keyof typeof SUCCESSOR) => {
    pressed.current = { next: SUCCESSOR[a], offered };
  };
  const waiting = order.isPending || pause.isPending || resume.isPending;
  const busy = waiting || interrupting;
  useEffect(() => {
    const was = pressed.current;
    if (!was || waiting || was.offered === offered) return; // the answer, or the queue read after it, is not here yet
    pressed.current = undefined;
    const at = document.activeElement;
    if (at && at !== document.body && !group.current?.contains(at)) return;
    if (document.querySelector("dialog[open]")) return; // the dialog keeps its own focus
    // Where the successor is in the menu, the menu's button is its place.
    const next = group.current?.querySelector<HTMLElement>(`[data-action="${was.next}"]`)
      ?? group.current?.querySelector<HTMLElement>('[aria-haspopup="menu"]')
      ?? group.current?.querySelector<HTMLElement>("button");
    next?.focus();
  }, [offered, waiting]);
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

  const settle = (done: string) => ({
    onSuccess: () => notify(done),
    onError: (e: unknown) => {
      pressed.current = undefined;
      setError(errorMessage(t, e));
    },
    onSettled: () => {
      inFlight.current = false;
      void qc.invalidateQueries({ queryKey: QUEUES_KEY });
    },
  });
  const reorder = (a: OrderAction) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setError(undefined);
    if (a !== "raise" || it.position === 2) press(a); // further down "Move up" stays where it is
    order.mutate(a, settle(a === "raise" ? t("queues.done_raise", { title: it.taskTitle }) : a === "pin" ? t("queues.done_pin", { title: it.taskTitle }) : t("queues.done_unpin", { title: it.taskTitle })));
  };
  const toggle = (on: boolean) => {
    if (inFlight.current) return;
    inFlight.current = true;
    setError(undefined);
    press(on ? "pause" : "resume");
    (on ? pause : resume).mutate(undefined, settle(on ? t("queues.done_pause", { title: it.taskTitle }) : t("queues.done_resume", { title: it.taskTitle })));
  };

  // KIN-680: in sight what stops or resumes the work first (ux.md: stopping is always in view); the rest in "…".
  // A running task keeps Interrupt in sight too, paused or not.
  const offers = ORDER.filter((id) => can[id]);
  const [main, ...others] = offers;
  const stop = others.find((id) => id === "interrupt");
  const rest = others.filter((id) => id !== stop);
  const act = (id: keyof RowActions) => {
    if (id === "pause" || id === "resume") toggle(id === "pause");
    else if (id === "interrupt") setInterrupting(true);
    else reorder(id);
  };

  return (
    <div className="queue-actions">
      {bar && (
      <>
      {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- buttons, not form fields: a named group (APG) */}
      <div ref={group} role="group" aria-label={t("queues.actionsFor", { title: it.taskTitle })} className="queue-actions-bar">
        {main && (
          <Button data-action={main} size="sm" variant="ghost" icon={<Icon of={ICONS[main]} />} disabled={busy} onClick={() => act(main)}>
            {t(`queues.${main}`)}
          </Button>
        )}
        {stop && (
          <Button data-action={stop} size="sm" variant="ghost" icon={<Icon of={ICONS[stop]} />} disabled={busy} onClick={() => act(stop)}>
            {t(`queues.${stop}`)}
          </Button>
        )}
        {rest.length > 0 && (
          <Menu label={t("queues.moreActions_label", { title: it.taskTitle })}
            items={rest.map((id) => ({ id, label: t(`queues.${id}`), disabled: busy, onSelect: () => act(id) }))} />
        )}
      </div>
      {error && <FieldError role="alert" className="small">{error}</FieldError>}
      </>
      )}
      {dialog}
    </div>
  );
}
