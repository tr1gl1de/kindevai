import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { errorMessage } from "./errors";

/** KIN-600: a new filter or search failed, so what is shown still answers the one before (ui/lastShown). */
export function NotApplied({ q, id }: {
  q: { notApplied?: boolean; error: unknown; refetch: () => unknown };
  /** For what is switched off meanwhile to name as its reason. */
  id?: string;
}) {
  const { t } = useTranslation();
  if (!q.notApplied) return null;
  return (
    <div className="warning">
      <p id={id} role="alert">{t("app.notApplied", { error: errorMessage(t, q.error) })}</p>
      <Button size="sm" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
    </div>
  );
}
