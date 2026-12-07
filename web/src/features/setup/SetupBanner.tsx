import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Badge } from "../../ui/Badge";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useDismissSetupGuide, useSetupGuide, useSetupProgress } from "./api";
import { doneCount } from "./steps";
import "./setup.css";

/**
 * Overview: the "Finish setup N/4" checklist for the Owner while setup is incomplete and the guide was not dismissed
 * (KIN-146, KIN-162): each step from the real state, linking into its wizard step.
 */
export function SetupBanner() {
  const guide = useSetupGuide();
  if (!guide.data || guide.data.dismissed) return null;
  return <Progress />;
}

function Progress() {
  const { t } = useTranslation();
  const progress = useSetupProgress();
  const dismiss = useDismissSetupGuide();
  const notify = useNotify();
  const [error, setError] = useState<string>();
  const steps = progress.steps;
  // Loading or a failed read: the other Overview cards report errors; the banner just waits.
  if (!steps) return null;
  const done = doneCount(steps);
  if (done === steps.length) return null;
  return (
    <section className="card setup-banner" aria-labelledby="setup-banner-title">
      <h2 id="setup-banner-title">{t("setupGuide.bannerTitle", { done, total: steps.length })}</h2>
      <p>{t("setupGuide.bannerText")}</p>
      <progress max={steps.length} value={done} aria-labelledby="setup-banner-title" />
      <ol className="setup-checklist" aria-label={t("setupGuide.checklistLabel")}>
        {steps.map((s) => (
          <li key={s.id}>
            <Link to={`/setup?step=${s.id}`}>{t(`setupGuide.step_${s.id}`)}</Link>
            <Badge tone={s.done ? "success" : "neutral"}>{t(s.done ? "setupGuide.status_done" : "setupGuide.status_todo")}</Badge>
          </li>
        ))}
      </ol>
      <FormAlert message={error} />
      <div className="form-actions">
        <Link className="button primary" to="/setup">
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
              onError: (err) => setError(errorMessage(t, err)),
            });
          }}
        >
          {t("setupGuide.dismiss")}
        </button>
      </div>
    </section>
  );
}
