import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { CALM_MS, useSetupGuide, useSetupProgress } from "./api";
import { complete, doneCount, nextOpen } from "./steps";
import "./setup.css";

/** "Setup 3 of 6" in the menu (Owner) until the first task reached a pull request or the guide was hidden (KIN-282). */
export function SetupMenuCard({ onClick }: { onClick?: () => void }) {
  const guide = useSetupGuide();
  return guide.data && !guide.data.dismissed && !guide.data.hasPullRequest ? <Progress onClick={onClick} /> : null;
}

function Progress({ onClick }: { onClick?: () => void }) {
  const { t } = useTranslation();
  const { steps } = useSetupProgress(CALM_MS);
  if (!steps || complete(steps)) return null;
  const done = doneCount(steps);
  const next = nextOpen(steps) as Exclude<ReturnType<typeof nextOpen>, "owner" | undefined>;
  return (
    <Link to="/setup" className="setup-menu" onClick={onClick}>
      <strong>{t("setupGuide.menuTitle", { done, total: steps.length })}</strong>{" "}
      <span className="setup-menu-bar" aria-hidden="true">
        {steps.map((s) => (
          <span key={s.id} data-done={s.done || undefined} />
        ))}
      </span>
      <span className="setup-menu-next">{t("setupGuide.menuNext", { step: t(`setupGuide.next_${next}`) })}</span>
    </Link>
  );
}
