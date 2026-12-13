import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button, buttonClass } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { byUrgency } from "./order";
import { useWaiting } from "./useWaiting";
import { WaitingList } from "./WaitingList";

/** On this page the list is worth asking for more often than the menu's counter. */
const POLL_MS = 15_000;

/** Everything the user can act on, one entry per task (KIN-274). */
export function InboxPage() {
  const { t } = useTranslation();
  const { items, owner, approvals, blockers, alerts } = useWaiting(POLL_MS);
  const loading = useFirstLoad(approvals, blockers, alerts);
  const parts = [
    { name: "decisions", query: approvals },
    { name: "blockers", query: blockers },
    { name: "failures", query: alerts },
  ] as const;
  const failed = parts.filter((p) => p.query.isError);
  const retry = () => failed.forEach((p) => void p.query.refetch());

  if (loading) return <Skeleton variant="card" lines={4} />;
  if (failed.length === parts.length && items.length === 0) {
    return <ErrorState message={errorMessage(t, approvals.error)} onRetry={retry} />;
  }
  return (
    <>
      {failed.length > 0 && (
        <div className="warning">
          {/* An incomplete list must not read as "nothing waits for you". */}
          <p role="alert">
            {t("inbox.incomplete", { parts: failed.map((p) => t(`inbox.${p.name}`)).join(", "), error: errorMessage(t, failed[0]!.query.error) })}
          </p>
          <Button size="sm" onClick={retry}>
            {t("app.retry")}
          </Button>
        </div>
      )}
      {items.length > 0 ? (
        <WaitingList items={byUrgency(items)} owner={owner} />
      ) : (
        failed.length === 0 && (
          <EmptyState
            mood="success"
            title={t("inbox.emptyTitle")}
            action={
              <Link className={buttonClass()} to="/queues">
                {t("inbox.emptyAction")}
              </Link>
            }
          >
            <p>{t("inbox.emptyText")}</p>
          </EmptyState>
        )
      )}
    </>
  );
}
