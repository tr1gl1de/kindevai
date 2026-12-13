import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Badge } from "../../ui/Badge";
import { buttonClass } from "../../ui/Button";
import { FormAlert } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { Meter } from "../../ui/Meter";
import { useNotify } from "../../ui/notify";
import { useDismissSetupGuide, useSetupGuide, useSetupProgress } from "./api";
import { doneCount } from "./steps";
import "./setup.css";

/**
 * Overview: the "Finish setup N/4" checklist for the Owner while setup is incomplete and the guide was not dismissed
 * (KIN-146, KIN-162): each step from the real state, linking into its wizard step.
 */
export function SetupBanner({ onSettled, primary = true, fallback = null }: {
  onSettled?: () => void;
  /** Its button is the page's main one (KIN-273): not while something else waits for the user. */
  primary?: boolean;
  /** Shown in its place while the checklist is dismissed or cannot be read. */
  fallback?: ReactNode;
}) {
  const guide = useSetupGuide();
  // KIN-187 (onSettled must be a stable callback): the Overview reveals its content once it knows whether the banner shows, so nothing moves under it.
  const hidden = guide.isError || guide.data?.dismissed === true;
  useEffect(() => {
    if (hidden) onSettled?.();
  }, [hidden, onSettled]);
  if (hidden) return fallback;
  return guide.data ? <Progress onSettled={onSettled} primary={primary} fallback={fallback} /> : null;
}

function Progress({ onSettled, primary, fallback }: { onSettled?: () => void; primary: boolean; fallback: ReactNode }) {
  const { t } = useTranslation();
  const progress = useSetupProgress();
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
  if (done === steps.length) return null;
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
            <Link to={`/setup?step=${s.id}`}>{t(`setupGuide.step_${s.name}`)}</Link>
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
