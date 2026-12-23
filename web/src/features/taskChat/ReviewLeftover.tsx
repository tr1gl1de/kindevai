import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button } from "../../ui/Button";
import { FormAlert } from "../../ui/feedback";
import { useMe } from "../identity/api";
import { LeftDrafts } from "../request/LeftDrafts";
import { useLeftDrafts } from "../request/useLeftDrafts";
import { reviewFailure } from "./reviewFailure";
import { reworkPlace, useReviewKept } from "./reviewKept";
import "./reviewCard.css";

/**
 * KIN-583: stands where the review card stood once the server has no card: why the last decision was refused, and the
 * rework text that was not confirmed as sent, to copy or delete (KIN-609).
 */
export function ReviewLeftover({ taskId, level = 3 }: { taskId: string; level?: 2 | 3 }) {
  const { t } = useTranslation();
  const id = useId();
  const { kept, keep } = useReviewKept(taskId);
  const under = reworkPlace(useMe(true).data?.id, taskId);
  const left = useLeftDrafts(under);
  if (!kept.refusal && left.length === 0) return null;
  const Heading: "h2" | "h3" = `h${level}`;
  return (
    <section className="review-card" aria-labelledby={id}>
      <Heading id={id} className="review-card-title">{t("reviewCard.movedOn")}</Heading>
      {kept.refusal && (
        <>
          <FormAlert message={reviewFailure(t, kept.refusal.error)} />
          <p className="review-card-pr">
            <Link to={`/approvals/${encodeURIComponent(kept.refusal.approvalId)}`} className="tap-link">{t("reviewCard.openRequest")}</Link>
          </p>
        </>
      )}
      {/* A send whose answer was lost may have arrived: not "unsent" (the closed request keeps no comment to compare). */}
      <LeftDrafts under={under} why={t("reviewCard.unsent")} />
      {kept.refusal && (
        <div className="row review-card-actions">
          <Button variant="secondary" onClick={() => keep({ lost: undefined, refusal: undefined })}>
            {t("reviewCard.dismiss")}
          </Button>
        </div>
      )}
    </section>
  );
}
