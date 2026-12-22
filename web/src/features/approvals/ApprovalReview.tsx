import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { ApprovalDetail, DiscussionThread } from "../../api/types";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { ApprovalDecision } from "./ApprovalDecision";
import { Changes, Others, PlanDetails, Request, Technical } from "./ApprovalEvidence";
import type { Review } from "./useApprovalReview";
import { Disclosure } from "../../ui/Disclosure";
import "./approvals.css";

/**
 * A request for the Owner's decision (KIN-370): what is decided, in a column as wide as a side panel, and what it rests on
 * beside it, or under it where there is no room (its own width decides, not the window's). It knows nothing of the page
 * around it: the decision can stand in a panel next to the changes as it is.
 */
export function ApprovalReview({ review }: { review: Review }) {
  const { d } = review;
  const changes = useRef<HTMLHeadingElement>(null);
  return (
    <div className="approval-review">
      <div className="approval-columns">
        <ApprovalDecision
          review={review}
          onShowChanges={() => {
            changes.current?.scrollIntoView?.({ block: "start" });
            changes.current?.focus({ preventScroll: true });
          }}
        />
        <div className="approval-evidence">
          {d.previous && <Changes ref={changes} previous={d.previous} changes={d.changes} />}
          <Request text={review.task.data?.description} />
          <PlanDetails revision={d.revision} />
          {d.approval.scope === "execute" && review.thread && <Discussion d={d} thread={review.thread} />}
          <Others d={d} />
          <Technical d={d} />
        </div>
      </div>
    </div>
  );
}

/**
 * The plan's discussion. Until someone has written it is folded: changes are asked for with the decision, and a second
 * empty field beside that one only raises the question which of them to use.
 */
function Discussion({ d, thread }: { d: ApprovalDetail; thread: DiscussionThread }) {
  const { t } = useTranslation();
  // Decided once, when the thread is first read: a message that comes in does not move what is being written.
  const [folded] = useState(thread.messages.length === 0);
  const panel = <DiscussionPanel taskId={d.task.id} currentRevision={d.task.planRevision} approvals={d.related} level={2} />;
  if (!folded) return panel;
  return (
    <Disclosure variant="section" className="card approval-talk" title={t("approvals.talk")} headingLevel={2} reveal={thread.messages.length > 0}>
      {panel}
    </Disclosure>
  );
}
