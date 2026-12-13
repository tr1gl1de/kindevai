import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Badge } from "../../ui/Badge";
import { buttonClass } from "../../ui/Button";
import { FormAlert } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { Meter } from "../../ui/Meter";
import { useNotify } from "../../ui/notify";
import { CALM_MS, useDismissSetupGuide, useSetupProgress } from "./api";
import { complete, doneCount } from "./steps";
import "./setup.css";

/** The checklist of SetupBanner: each step from the real state, leading to its place in the guide. */
export function SetupChecklist({ onSettled, primary, fallback }: { onSettled?: () => void; primary: boolean; fallback: ReactNode }) {
  const { t } = useTranslation();
  const progress = useSetupProgress(CALM_MS);
  useEffect(() => {
    if (!progress.pending) onSettled?.();
  }, [progress.pending, onSettled]);
  const dismiss = useDismissSetupGuide();
  const notify = useNotify();
  const [error, setError] = useState<string>();
  const steps = progress.steps;
  // Loading or a failed read: the other Overview cards report errors; the banner just waits.
  if (!steps) return progress.pending ? null : fallback;
  const done = doneCount(steps);
  if (complete(steps)) return null;
  const title = t("setupGuide.bannerTitle", { done, total: steps.length });
  return (
    <section className="card setup-banner" aria-labelledby="setup-banner-title">
      <h2 id="setup-banner-title">{title}</h2>
      <p>{t("setupGuide.bannerText")}</p>
      {/* KIN-185: the shared Meter, so the track and fill are the brand meter tokens in every theme. */}
      <Meter
        size="mini"
        className="setup-meter"
        label={title}
        value={(100 * done) / steps.length}
        valueText={t("setupGuide.bannerProgress", { done, total: steps.length })}
        tone="ok"
      />
      <ol className="setup-checklist" aria-label={t("setupGuide.checklistLabel")}>
        {steps.map((s) => (
          <li key={s.id}>
            {s.id === "owner" ? <span>{t("setupGuide.step_owner")}</span> : <Link to={`/setup?step=${s.id}`}>{t(`setupGuide.step_${s.id}`)}</Link>}
            <Badge tone={s.done ? "success" : "neutral"}>{t(s.done ? "setupGuide.status_done" : "setupGuide.status_todo")}</Badge>
          </li>
        ))}
      </ol>
      <FormAlert message={error} />
      <div className="form-actions">
        <Link className={buttonClass(primary ? "primary" : "secondary")} to="/setup">
          {t("setupGuide.bannerOpen")}
        </Link>
        <button
          type="button"
          className="button subtle"
          disabled={dismiss.isPending}
          onClick={() => {
            setError(undefined);
            dismiss.mutate(undefined, {
              onSuccess: () => notify(t("setupGuide.dismissed")),
              onError: (err) => setError(coreErrorMessage(t, err)),
            });
          }}
        >
          {t("setupGuide.dismiss")}
        </button>
      </div>
    </section>
  );
}
