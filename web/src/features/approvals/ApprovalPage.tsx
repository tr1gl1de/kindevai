import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import { PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage } from "../../ui/errors";
import { ApprovalReview } from "./ApprovalReview";
import { StateBadge } from "./badges";
import { useApprovalReview } from "./useApprovalReview";

/** One request as a page: its address, its header, and what is decided (ApprovalReview). */
export function ApprovalPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const { query: q, review, loading } = useApprovalReview(id);

  const back = { to: "/approvals", label: t("approvals.back") };
  if (q.isPending || loading) return <PageSkeleton back={back} title={t("approvals.detailTitle")} />;
  if (isApiError(q.error, "not_found")) {
    return (
      <>
        <PageHeading>{t("approvals.notFound")}</PageHeading>
        <p>{t("approvals.notFoundText")}</p>
        <Link to="/approvals">{t("approvals.back")}</Link>
      </>
    );
  }
  // A failed refresh keeps the request on screen: after a decision that says it is recorded (KIN-277).
  if (!review) {
    return <PageError title={t("approvals.detailTitle")} back={back} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  }
  const a = review.d.approval;
  return (
    <>
      <PageHeader back={back} title={a.taskTitle} status={a.state === "pending" && <StateBadge state={a.state} />} />
      {/* A new request starts afresh: no comment, error or half-made decision of the last one (KIN-277). */}
      <ApprovalReview key={a.id} review={review} />
    </>
  );
}
