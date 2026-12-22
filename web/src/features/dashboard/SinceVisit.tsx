import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useCallback, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { api } from "../../api/client";
import type { Alert, OverviewNews, OverviewNewsList } from "../../api/types";
import { loadFullCatalogue } from "../../i18n";
import { Card } from "../../ui/Card";
import { NameText } from "../../ui/CliText";
import { Icon } from "../../ui/Icon";
import { errorIcon, inboxIcon, successIcon } from "../../ui/icons";
import { RelativeTime } from "../../ui/RelativeTime";
import { useSettled, type useWaitingItems } from "./api";
import { looked, readVisit, useVisit, writeVisit, type Visit } from "./since";
import { useOnDemand } from "./useOnDemand";
import { newSince } from "./visitStore";
import type { WaitingItem } from "./waiting";
import { useShownWaiting, waitingTitle } from "./WaitingCard";

const ROWS = 3;
const taskPath = (id: string) => `/tasks/${encodeURIComponent(id)}`;

/** What finished and failed since the visit's start, refreshed with the rest of the page. */
function useNews(userId: string, visit: Visit | undefined) {
  return useQuery({
    queryKey: ["overview-news", userId, visit?.since ?? null] as const,
    queryFn: ({ signal }) =>
      api<OverviewNews>("GET", `/api/overview/news${visit?.since ? `?since=${encodeURIComponent(visit.since)}` : ""}`, undefined, signal),
    enabled: !!visit,
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
}

/**
 * KIN-584: what happened since the person's last visit, right under what waits for them: what is new there first, then
 * what failed, then what finished. Nothing new: nothing at all. A failed read shows nothing either, and moves nothing:
 * the next visit starts from the server's time of what was on screen, and only once all of it was.
 */
export function SinceVisit({ userId, waiting, alertText, shown, onSince, onSettled }: {
  userId: string;
  waiting: ReturnType<typeof useWaitingItems>;
  alertText: ((a: Alert) => string) | null | undefined;
  /** The page's content is on screen, not its skeleton. */
  shown: boolean;
  /** The start of this visit's summary, for the marks in the card above. Stable. */
  onSince: (since: string | undefined) => void;
  /** Must be stable (useSettled). */
  onSettled: () => void;
}) {
  const visit = useVisit(userId);
  useEffect(() => onSince(visit?.since), [visit?.since, onSince]);
  const q = useNews(userId, visit);
  // Its words are not in the first load. null: they did not arrive, and the page goes on without the summary.
  const { i18n } = useTranslation();
  const load = useCallback(() => loadFullCatalogue(i18n).then(() => true), [i18n]);
  const words = useOnDemand(load).got;
  useSettled((q.isPending && q.errorUpdateCount === 0) || words === undefined, onSettled);
  const waitingLoaded = !!waiting.approvals.data && !!waiting.blockers.data && !!waiting.alerts.data;
  const serverNow = shown && words && waitingLoaded && !q.isError && !q.isPlaceholderData ? q.data?.now : undefined;
  useEffect(() => {
    if (!serverNow || document.visibilityState === "hidden") return;
    const v = readVisit(userId);
    if (v) writeVisit(userId, looked(v, serverNow));
  }, [userId, serverNow]);
  return words && q.data?.since ? <Summary news={q.data} waiting={waiting.items} alertText={alertText} /> : null;
}

function Summary({ news, waiting, alertText }: {
  news: OverviewNews;
  waiting: readonly WaitingItem[];
  alertText: ((a: Alert) => string) | null | undefined;
}) {
  const { t } = useTranslation();
  const above = useShownWaiting();
  const fresh = waiting.filter((i) => newSince(i, news.since ?? undefined));
  // The card above marks the rows it shows; only those further down its list are named here.
  const hidden = waiting.slice(above).filter((i) => fresh.includes(i));
  // A failed task that waits for the person is told once, where they act on it.
  const asked = new Set([...waiting.slice(0, above).filter((i) => fresh.includes(i)), ...hidden.slice(0, ROWS)].map((i) => i.href));
  const failed = { tasks: news.failed.tasks.filter((x) => !asked.has(taskPath(x.taskId))), more: news.failed.more };
  const done = news.finished;
  if (!news.since || (fresh.length === 0 && failed.tasks.length === 0 && done.tasks.length === 0)) return null;
  return (
    <Card
      title={t(news.clamped ? "sinceVisit.long" : "sinceVisit.title")}
      className="since-card"
      actions={!news.clamped && <RelativeTime iso={news.since} className="muted" />}
    >
      {fresh.length > 0 && (
        <div className="since-waiting">
          <h3>
            <Icon of={inboxIcon} size={16} />
            {t("sinceVisit.waiting", { n: fresh.length })}
          </h3>
          {hidden.length === 0 ? (
            <p className="muted">{t("sinceVisit.marked")}</p>
          ) : (
            <>
              {hidden.length < fresh.length && <p className="muted">{t("sinceVisit.further", { n: fresh.length - hidden.length })}</p>}
              <ul className="plain-list since-list">
                {hidden.slice(0, ROWS).map((i) => (
                  <li key={i.key}>
                    <Link to={i.href}>
                      <span><NameText>{waitingTitle(i, alertText, t)}</NameText></span>
                    </Link>
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
      {(failed.tasks.length > 0 || done.tasks.length > 0) && (
        <div className="since-ended">
          <Ended list={failed} kind="failed" />
          <Ended list={done} kind="done" />
        </div>
      )}
    </Card>
  );
}

function Ended({ list, kind }: { list: OverviewNewsList; kind: "failed" | "done" }) {
  const { t } = useTranslation();
  const { tasks, more } = list;
  if (tasks.length === 0) return null;
  // A list cut by the server has no true total: "50+" says so.
  const n = more ? `${tasks.length}+` : tasks.length;
  return (
    <div className={`since-${kind}`}>
      <h3>
        <Icon of={kind === "failed" ? errorIcon : successIcon} size={16} />
        {t(kind === "failed" ? "sinceVisit.failed" : "sinceVisit.done", { n })}
      </h3>
      <ul className="plain-list since-list">
        {tasks.slice(0, ROWS).map((x) => (
          <li key={x.taskId}>
            <Link to={taskPath(x.taskId)}>
              <span><NameText>{x.taskTitle}</NameText></span>
            </Link>
            <RelativeTime iso={x.at} className="muted" />
          </li>
        ))}
      </ul>
      {(more || tasks.length > ROWS) && (
        <p>
          <Link to={`/tasks?state=${kind === "failed" ? "FAILED" : "COMPLETED"}`} className="touch-link tap-link">
            {t(kind === "failed" ? "sinceVisit.allFailed" : "sinceVisit.allDone")}
          </Link>
        </p>
      )}
    </div>
  );
}
