import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import { shellChoice, otherShell } from "./flag";
import { useWaiting } from "../inbox/useWaiting";

/** The last line (RFC KIN-A-35 §36): what waits for the person, where the agents' queue is, and the way back to the old view
 * while the new one is a preview (KIN-401). Links, no actions. */
export function StatusBar() {
  const { t } = useTranslation();
  const waiting = useWaiting().count;
  const location = useLocation();
  return (
    <footer className="wb-status" aria-label={t("workbench.status")}>
      <Link to="/inbox">{waiting > 0 ? t("workbench.waiting", { count: waiting }) : t("workbench.nothingWaits")}</Link>
      <Link to="/queues">{t("workbench.queue")}</Link>
      <Link to={otherShell(location, true)} replace state={shellChoice} className="wb-status-back">{t("userMenu.oldView")}</Link>
    </footer>
  );
}
