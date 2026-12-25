import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { QueueItem } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Section } from "../../ui/Card";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { formatDuration } from "../../ui/format";
import { agentLabel } from "../../ui/labels";
import { Skeleton } from "../../ui/Skeleton";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { useAgentQueues } from "../queues/api";
import { coarse, isHeld } from "../queues/model";
import { Counted } from "./Counted";
import { Facts } from "./Facts";

const SHOWN = 4;
const SHOWN_PHONE = 3;
/** The queue page asks every 5 s; here a running time moves by the minute. */
export const WORKING_POLL_MS = 15_000;

/** KIN-273: what the agents do now — the task, who works on it, where and for how long — and how much waits behind it. */
export function WorkingCard() {
  const { t } = useTranslation();
  const q = useAgentQueues(WORKING_POLL_MS);
  const limit = useMediaQuery("(max-width: 767.98px)") ? SHOWN_PHONE : SHOWN;
  const running = q.data?.running ?? [];
  const list = useRef<HTMLUListElement>(null);
  useHighlightNew(list, q.data && running.map((i) => i.id));
  const next = q.data?.queue.filter((i) => !isHeld(i)).length ?? 0;
  const held = (q.data?.queue.length ?? 0) - next;
  const host = new Map(q.data?.runners.map((r) => [r.id, r.name]));
  return (
    <Section
      title={<Counted n={running.length}>{t("overview.workingTitle")}</Counted>}
      className="working-card"
      block
      actions={<Link to="/queues">{t("overview.workingQueue")}</Link>}
    >
      {q.isError && !q.data ? (
        <ErrorState message={coreErrorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : !q.data ? (
        <Skeleton lines={2} />
      ) : (
        <>
          {q.data.paused && <p className="warning">{t("overview.workingPaused")}</p>}
          {running.length === 0 ? (
            <EmptyState title={t("overview.workingNone")} mood="none" level={3} />
          ) : (
            <ul className="plain-list overview-list arrivals" aria-label={t("overview.workingTitle")} ref={list}>
              {running.slice(0, limit).map((i) => <Row key={i.id} i={i} now={q.data.generatedAt} host={i.runnerId && host.get(i.runnerId)} />)}
            </ul>
          )}
          {next + held > 0 && (
            <Facts>
              {next > 0 && t("overview.workingNext", { count: next })}
              {held > 0 && t("overview.workingHeld", { count: held })}
            </Facts>
          )}
        </>
      )}
    </Section>
  );
}

/** now: the server's clock, so the time does not depend on this device's. */
function Row({ i, now, host }: { i: QueueItem; now: string; host?: string }) {
  const { t, i18n } = useTranslation();
  return (
    <li className="working-row">
      <p className="overview-list-title touch-links"><Link to={`/tasks/${encodeURIComponent(i.taskId)}`}>{i.taskTitle}</Link></p>
      <Facts>
        {i.agent && agentLabel(t, i.agent)}
        {/* The API names machines to the Owner only. */}
        {host || null}
        {i.startedAt && formatDuration(coarse(Math.max(0, Date.parse(now) - Date.parse(i.startedAt))), i18n.language)}
      </Facts>
      {i.phase && <Badge tone="info">{t(`queues.phase_${i.phase}`)}</Badge>}
    </li>
  );
}
