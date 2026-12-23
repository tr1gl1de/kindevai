import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button } from "../../ui/Button";
import { FormAlert } from "../../ui/feedback";
import { useMe } from "../identity/api";
import { useLeftDrafts } from "../request/useLeftDrafts";
import { reviewFailure } from "./reviewFailure";
import { reworkPlace, useReviewKept } from "./reviewKept";
import "./reviewCard.css";

/**
 * KIN-583: stands where the review card stood once the server has no card: why the last decision was refused, and the
 * rework text that was not confirmed as sent. The text is the reader's own, shown as plain text.
 */
export function ReviewLeftover({ taskId, level = 3 }: { taskId: string; level?: 2 | 3 }) {
  const { t } = useTranslation();
  const id = useId();
  const { kept, keep } = useReviewKept(taskId);
  const left = useLeftDrafts(reworkPlace(useMe(true).data?.id, taskId));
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
      {left.length > 0 && <p className="muted small review-card-why">{t("reviewCard.unsent")}</p>}
      {left.map((d) => <p key={d.place} className="review-card-kept">{d.text}</p>)}
      <div className="row review-card-actions">
        <Button variant="secondary" onClick={() => {
          left.forEach((d) => d.forget());
          keep({ lost: undefined, refusal: undefined });
        }}>
          {t(left.length > 0 ? "reviewCard.discard" : "reviewCard.dismiss")}
        </Button>
      </div>
    </section>
  );
}
