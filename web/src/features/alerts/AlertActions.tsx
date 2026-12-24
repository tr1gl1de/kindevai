import { useCallback, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Alert, AlertAction } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { Menu } from "../../ui/Menu";
import { useNotify } from "../../ui/notify";
import { AnalysisDialog, AnalysisStatus } from "./AnalysisDialog";
import { useAlertAction } from "./api";
import "./alerts.css";

const lifecycle: AlertAction[] = ["acknowledge", "resolve", "dismiss"];

/** What the alert actions of one list share; `onAct` hears of a change before it shows, with the request that makes it. */
export function useAlertActions(onAct?: (a: Alert, request: Promise<unknown>) => void) {
  const { t } = useTranslation();
  const act = useAlertAction();
  const notify = useNotify();
  const [error, setError] = useState<{ id: string; message: string }>();
  const [analysis, setAnalysis] = useState<Alert>();
  const closeAnalysis = useCallback(() => setAnalysis(undefined), []);

  async function run(a: Alert, action: AlertAction) {
    setError(undefined);
    try {
      const request = act.mutateAsync({ id: a.id, action });
      onAct?.(a, request);
      await request;
      notify(t(`alerts.done_${action}`));
    } catch (err) {
      setError({ id: a.id, message: errorMessage(t, err) });
    }
  }

  return {
    run: (a: Alert, action: AlertAction) => void run(a, action),
    analyse: setAnalysis,
    busy: act.isPending,
    error,
    dialog: analysis && <AnalysisDialog alert={analysis} onClose={closeAnalysis} />,
  };
}

/**
 * KIN-186: one visible action, the next step of the alert's lifecycle; the others in its "…" menu. Shared by the list
 * of failures and by "Waiting for you".
 */
export function AlertActions({ alert: a, text, run, analyse, busy, off, none = null, variant = "secondary" }: {
  alert: Alert;
  /** What the alert says: the buttons name it. */
  text: string;
  run: (a: Alert, action: AlertAction) => void;
  analyse: (a: Alert) => void;
  busy: boolean;
  /** The id of why no action may be taken now. */
  off?: string;
  /** Shown when there is nothing the user may do. */
  none?: ReactNode;
  /** ghost: beside a button that solves the thing itself (KIN-628). */
  variant?: "secondary" | "ghost";
}) {
  const { t } = useTranslation();
  const [main, ...more] = [
    ...(a.canManage ? lifecycle.filter((x) => x !== "acknowledge" || a.state === "OPEN") : []).map((x) => ({
      id: x as string,
      label: t(`alerts.action_${x}`),
      aria: t(`alerts.action_${x}_label`, { alert: text }),
      run: () => run(a, x),
    })),
    ...((!a.analysisTask || a.analysisTask.failure) && a.canSuggestAnalysis
      ? [{ id: "analysis", label: t("alerts.action_analysis"), aria: t("alerts.action_analysis_label", { alert: text }), run: () => analyse(a) }]
      : []),
  ];
  if (!main && !a.analysisTask) return none;
  return (
    <div className="actions">
      {a.analysisTask && <AnalysisStatus task={a.analysisTask} />}
      {main && (
        <div className="alert-actions">
          <Button variant={variant} size="sm" disabled={!!off || (busy && main.id !== "analysis")} aria-describedby={off} aria-label={main.aria} onClick={main.run}>
            {main.label}
          </Button>
          {more.length > 0 && (
            <Menu
              label={t("alerts.moreActions_label", { alert: text })}
              items={more.map((m) => ({ id: m.id, label: m.label, onSelect: m.run, disabled: !!off || (busy && m.id !== "analysis") }))}
            />
          )}
        </div>
      )}
    </div>
  );
}
