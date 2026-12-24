import { useTranslation } from "react-i18next";
import type { ReviewCardData } from "../../api/types";
import { useMe } from "../identity/api";
import { DraftNotice } from "../request/DraftNotice";
import { LeftDrafts } from "../request/LeftDrafts";
import { useNotify } from "../../ui/notify";
import { ReviewCard } from "./ReviewCard";
import { ALREADY_SENT, useReviewActions } from "./reviewApi";
import { reworkPlace } from "./reviewKept";

/**
 * KIN-516, KIN-583: the merge that waits for the Owner, decided in place on the task page. The
 * card goes away once the server has the answer, so what happens next is also said in a notice that stays.
 */
export function MergeReview({ taskId, card, level }: { taskId: string; card: ReviewCardData; level?: 2 | 3 }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const actions = useReviewActions(taskId, card);
  const under = reworkPlace(useMe(true).data?.id, taskId);
  return (
    <>
    <ReviewCard card={card} level={level} busy={actions.busy} error={actions.error}
      draft={actions.draft.text} onDraft={actions.draft.setText}
      notice={<>
        <DraftNotice draft={actions.draft} />
        {actions.moved && <p className="muted small">{t("reviewCard.changedSince")}</p>}
      </>}
      onMerge={() => actions.merge().then((r) => {
        notify(t("reviewCard.merged"));
        return r;
      })}
      onRework={(comment) => actions.rework(comment).then((r) => {
        notify(t(r === ALREADY_SENT ? "reviewCard.alreadySent" : "reviewCard.reworked"));
        return r;
      })} />
    {/* KIN-609: what was written for an earlier request is never put into this one. */}
    <LeftDrafts under={under} except={actions.place} why={t("reviewCard.unsent")} />
    </>
  );
}
