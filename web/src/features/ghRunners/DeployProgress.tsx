import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { GHRunner } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { buttonClass } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { ErrorState } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { ciQueuedIcon, errorIcon, ghRunnersIcon, successIcon } from "../../ui/icons";
import { StepPanel } from "../../ui/Wizard";
import { useGHRunners } from "./api";
import { ONLINE_STATES } from "./model";
import { ReasonLabel, shownReason, StateBadge, appBlock, blockTexts } from "./parts";
import { RunsOn } from "./RunsOn";

/** How long readiness may take before the page suggests what to check (image pull, registration). */
export const SLOW_MS = 5 * 60_000;

type Check = "done" | "pending" | "failed";

/** The readiness of a new runner: running on its server and registered on GitHub (KIN-A-30 §14.4 step 11). */
export function readiness(r: GHRunner | undefined): { started: Check; registered: Check; ready: boolean } {
  if (!r) return { started: "pending", registered: "pending", ready: false };
  const started: Check = ONLINE_STATES.includes(r.actual) ? "done" : r.actual === "failed" || r.actual === "offline" ? "failed" : "pending";
  const registered: Check = r.registration === "registered" ? "done" : r.registration === "lost" ? "failed" : "pending";
  return { started, registered, ready: started === "done" && registered === "done" };
}

export interface Deployed {
  ids: string[];
  at: number;
  labels: string[];
  scheduleFailed: number;
  /** The server's answer was lost; the runners were found by reading them again (KIN-588). */
  lostAnswer: boolean;
}

/** What follows the start, on the same page: each new runner until it takes jobs. */
export function DeployProgress({ ids, at, labels, scheduleFailed, lostAnswer }: Deployed) {
  const { t } = useTranslation();
  const q = useGHRunners(3_000);
  const mine = ids.map((id) => q.data?.find((r) => r.id === id));
  const states = mine.map(readiness);
  const ready = states.filter((s) => s.ready).length;
  const failed = states.filter((s) => s.started === "failed" || s.registered === "failed").length;
  // Past SLOW_MS without every runner settled, the page says what to check.
  const [late, setLate] = useState(false);
  useEffect(() => {
    const h = setTimeout(() => setLate(true), Math.max(0, at + SLOW_MS - Date.now()));
    return () => clearTimeout(h);
  }, [at]);
  const slow = late && ready + failed < ids.length;
  const all = ready === ids.length;
  return (
    <StepPanel title={t("ghDeploy.progressTitle")} focus>
      {lostAnswer && <p className="muted">{t("ghDeploy.lostCreated")}</p>}
      <output className={all ? "gh-progress-done" : "gh-progress"} aria-live="polite">
        {all ? t("ghDeploy.allReady", { count: ids.length }) : t("ghDeploy.progress", { ready, count: ids.length })}
      </output>
      {failed > 0 && <p className="warning" role="alert">{t("ghDeploy.someFailed", { count: failed })}</p>}
      {slow && <p className="warning">{t("ghDeploy.slow")}</p>}
      {scheduleFailed > 0 && <p className="warning">{t("ghDeploy.scheduleFailed", { count: scheduleFailed })}</p>}
      {q.isError && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
      <ul className="plain-list gh-progress-list">
        {ids.map((id, i) => {
          const r = mine[i];
          const s = states[i]!;
          return (
            <li key={id} className="gh-progress-item">
              <div className="gh-progress-head">
                {r ? <Link className="tap-link" to={`/github-runners/${encodeURIComponent(id)}`}>{r.name}</Link> : <span>{id}</span>}
                {r && <StateBadge state={r.actual} />}
                {r && appBlock(r) && <Badge tone="warning">{blockTexts(t, r)!.badge}</Badge>}
              </div>
              <ol className="plain-list gh-checks">
                <CheckItem state="done" label={t("ghDeploy.check_created")} />
                <CheckItem state={s.started} label={t("ghDeploy.check_started")} />
                <CheckItem state={s.registered} label={t("ghDeploy.check_registered")} />
                <CheckItem state={s.ready ? "done" : s.started === "failed" || s.registered === "failed" ? "failed" : "pending"} label={t("ghDeploy.check_ready")} />
              </ol>
              {r && shownReason(r) && (
                <p className="muted small">
                  <ReasonLabel reason={shownReason(r)!} />
                  {r.reasonDetail ? ` · ${r.reasonDetail}` : ""}
                </p>
              )}
            </li>
          );
        })}
      </ul>
      {all && <RunsOn labels={labels} />}
      <div className="form-actions">
        <Link className={buttonClass("primary")} to="/github-runners">
          <Icon of={ghRunnersIcon} />
          {t("ghDeploy.toList")}
        </Link>
      </div>
    </StepPanel>
  );
}

function CheckItem({ state, label }: { state: Check; label: string }) {
  const { t } = useTranslation();
  return (
    <li className="gh-check-item" data-state={state}>
      <span className="gh-check-icon">
        <Icon of={state === "done" ? successIcon : state === "failed" ? errorIcon : ciQueuedIcon} size={16} />
      </span>
      <span>{label}</span>
      <span className="visually-hidden">{t(`ghDeploy.checkState_${state}`)}</span>
    </li>
  );
}
