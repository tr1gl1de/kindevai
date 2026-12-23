import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerOp } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import type { MenuItem } from "../../ui/Menu";
import { useNotify } from "../../ui/notify";
import { useGHRunnerOp } from "./api";
import { opErrorMessage, waitText } from "./parts";
import { runnerActions, wantsRun } from "./runnerActions";

const key = (op: GHRunnerOp) => (op === "force-stop" ? "force_stop" : op);
const DANGER: readonly GHRunnerOp[] = ["force-stop", "remove"];

/**
 * The lifecycle actions, for the page's head: what makes sense now (runnerActions). All but a start ask first, and the
 * question says what will happen. While an operation runs none is offered (409 operation_in_progress).
 */
export function useRunnerActions(r: GHRunner): {
  action?: ReactNode;
  secondary?: ReactNode;
  menu: MenuItem[];
  error?: string;
  dialogs: ReactNode;
} {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const op = useGHRunnerOp(r.id);
  const [confirm, setConfirm] = useState<GHRunnerOp | null>(null);
  // KIN-223: the start of a dind runner of a public repository was refused until the Owner accepts the risk.
  const [askPublicDind, setAskPublicDind] = useState(false);
  const [error, setError] = useState<string>();
  const label = (o: GHRunnerOp) => t(`ghRunners.action_${key(o)}`);

  async function run(o: GHRunnerOp, publicDind = false) {
    setError(undefined);
    try {
      await op.mutateAsync(publicDind && o === "start" ? { op: "start", confirmPublicDind: true } : o);
      notify(t("ghRunners.queued", { action: label(o), name: r.name }));
      // The pressed button goes away with the start: the focus goes to the page's heading, not to nowhere.
      if (o === "start") document.querySelector<HTMLElement>("h1")?.focus({ preventScroll: true });
    } catch (e) {
      if (o === "start" && !publicDind && isApiError(e, "public_repository_dind")) setAskPublicDind(true);
      else setError(opErrorMessage(t, e));
    } finally {
      setConfirm(null);
    }
  }

  const ask = (o: GHRunnerOp) => (o === "start" ? void run(o) : setConfirm(o));
  const { primary, secondary, menu } = runnerActions(r);
  const button = (o: GHRunnerOp, variant?: "primary") => (
    <Button variant={variant} disabled={op.isPending} onClick={() => ask(o)}>
      {label(o)}
    </Button>
  );
  const text = (o: GHRunnerOp) => {
    if (o === "remove") return t(r.installationSuspended ? "ghRunners.confirmRemoveSuspendedText" : r.installationRefusal ? "ghRunners.confirmRemoveRefusedText" : "ghRunners.confirmRemoveText");
    if (o === "force-stop") return t("ghRunners.confirmForceStopText");
    if (o === "update" && !wantsRun(r)) return t("ghRunners.hint_update_stopped");
    return t(`ghRunners.hint_${o as "stop" | "drain" | "restart" | "update" | "reregister"}`, { wait: waitText(t, i18n.language, r.drainTimeoutSec) });
  };
  return {
    action: primary && button(primary, "primary"),
    secondary: secondary && button(secondary),
    menu: menu.map((o) => ({ id: o, label: label(o), danger: DANGER.includes(o), disabled: op.isPending, onSelect: () => ask(o) })),
    error,
    dialogs: (
      <>
        {confirm && (
          <ConfirmDialog
            title={t(`ghRunners.confirmTitle_${key(confirm) as "stop"}`, { name: r.name })}
            text={text(confirm)}
            confirmLabel={label(confirm)}
            cancelLabel={t("ghRunners.cancel")}
            tone={DANGER.includes(confirm) ? "danger" : "primary"}
            busy={op.isPending}
            onConfirm={() => void run(confirm)}
            onCancel={() => setConfirm(null)}
          />
        )}
        {askPublicDind && (
          <ConfirmDialog
            title={t("ghRunners.publicDindTitle", { name: r.name })}
            text={t("ghRunners.publicDindText", { repository: r.repository })}
            confirmLabel={t("ghRunners.publicDindConfirm")}
            cancelLabel={t("ghRunners.cancel")}
            busy={op.isPending}
            onConfirm={() => {
              setAskPublicDind(false);
              void run("start", true);
            }}
            onCancel={() => setAskPublicDind(false)}
          />
        )}
      </>
    ),
  };
}
