import type { UseQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { coreErrorMessage } from "../../ui/coreErrors";
import { ErrorState } from "../../ui/feedback";

/**
 * What a card of several reads says when some failed (KIN-273): the error card when there is nothing to show, else one
 * line over what did load, so a part is never taken for the whole.
 */
export function LoadProblem({ queries }: { queries: UseQueryResult[] }) {
  const { t } = useTranslation();
  const failed = queries.filter((q) => q.isError);
  if (failed.length === 0) return null;
  const error = coreErrorMessage(t, failed[0]!.error);
  const retry = () => failed.forEach((q) => void q.refetch());
  if (queries.every((q) => q.isError && !q.data)) return <ErrorState message={error} onRetry={retry} />;
  return (
    <div className="warning overview-stale">
      <p role="alert">{t("overview.waitingPartial", { error })}</p>
      <Button size="sm" onClick={retry}>{t("app.retry")}</Button>
    </div>
  );
}
