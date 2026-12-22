import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button } from "../../ui/Button";
import { FormAlert } from "../../ui/feedback";
import { reviewFailure } from "./reviewFailure";
import { useReviewKept } from "./reviewKept";
import "./reviewCard.css";

/**
 * KIN-583: stands where the review card stood once the server has no card: why the last decision was refused, and the
 * rework text that was not confirmed as sent. The text is the reader's own, shown as plain text.
 */
export function ReviewLeftover({ taskId, level = 3 }: { taskId: string; level?: 2 | 3 }) {
  const { t } = useTranslation();
  const id = useId();
  const { kept, keep } = useReviewKept(taskId);
  const text = kept.text.trim();
  if (!kept.refusal && !text) return null;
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
      {text && (
        <>
          <p className="muted small review-card-why">{t("reviewCard.unsent")}</p>
          <p className="review-card-kept">{text}</p>
        </>
      )}
      <div className="row review-card-actions">
        <Button variant="secondary" onClick={() => keep({ text: "", lost: undefined, refusal: undefined })}>
          {t(text ? "reviewCard.discard" : "reviewCard.dismiss")}
        </Button>
      </div>
    </section>
  );
}
