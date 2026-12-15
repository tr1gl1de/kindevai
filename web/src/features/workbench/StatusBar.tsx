import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useWaiting } from "../inbox/useWaiting";

/** The last line (RFC KIN-A-35 §36): what waits for the person and where the agents' queue is. Links, no actions. */
export function StatusBar() {
  const { t } = useTranslation();
  const waiting = useWaiting().items.length;
  return (
    <footer className="wb-status" aria-label={t("workbench.status")}>
      <Link to="/inbox">{waiting > 0 ? t("workbench.waiting", { count: waiting }) : t("workbench.nothingWaits")}</Link>
      <Link to="/queues">{t("workbench.queue")}</Link>
    </footer>
  );
}
