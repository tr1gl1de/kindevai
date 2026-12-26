import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { api } from "../../api/client";
import type { OverviewNews, OverviewNewsList } from "../../api/types";
import { loadFullCatalogue } from "../../i18n";
import { Section } from "../../ui/Card";
import { NameText } from "../../ui/CliText";
import { Icon } from "../../ui/Icon";
import { errorIcon, inboxIcon, successIcon } from "../../ui/icons";
import { RelativeTime } from "../../ui/RelativeTime";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { useSettled, type useWaitingItems } from "./api";
import { looked, readVisit, useVisit, writeVisit, type Visit } from "./since";
import { useOnDemand } from "./useOnDemand";
import { newSince, type WaitingItem } from "./waiting";
import { SHOWN } from "./WaitingCard";

const ROWS = 3;
const ROWS_PHONE = 2;
const taskPath = (id: string) => `/tasks/${encodeURIComponent(id)}`;

/** What finished and failed since the visit's start, refreshed with the rest of the page. */
function useNews(userId: string, visit: Visit) {
  return useQuery({
    queryKey: ["overview-news", userId, visit.since ?? null] as const,
    queryFn: ({ signal }) =>
      api<OverviewNews>("GET", `/api/overview/news${visit.since ? `?since=${encodeURIComponent(visit.since)}` : ""}`, undefined, signal),
    refetchInterval: 60_000,
  });
}

/**
 * KIN-584: what failed and what finished since the person's last visit, first of the folded blocks (open while something
 * failed or waits further down), with one line
 * when new things wait further down that list than the card above shows. Nothing of that: nothing at all. A failed read
 * shows nothing either, and moves nothing: the next visit starts from the server's time of what was on screen.
 */
export function SinceVisit({ userId, waiting, shown, onSince, onSettled }: {
  userId: string;
  waiting: ReturnType<typeof useWaitingItems>;
  /** The page's content is on screen, not its skeleton. */
  shown: boolean;
  /** The start of this visit's summary, for the marks in the card above. Stable. */
  onSince: (since: string | undefined) => void;
  /** Must be stable (useSettled). */
  onSettled: () => void;
}) {
  const visit = useVisit(userId);
  const q = useNews(userId, visit);
  // The card above marks from the same moment this block counts from: the server's, which may be later than the visit's.
  const since = q.data?.since ?? undefined;
  useEffect(() => onSince(since), [since, onSince]);
  // Its words are not in the first load. null: they did not arrive, and the page goes on without the summary.
  const { i18n } = useTranslation();
  const load = useCallback(() => loadFullCatalogue(i18n).then(() => true), [i18n]);
  const words = useOnDemand(load).got;
  useSettled((q.isPending && q.errorUpdateCount === 0) || words === undefined, onSettled);
  const serverNow = shown && words && !q.isError ? q.data?.now : undefined;
  useEffect(() => {
    if (!serverNow || document.visibilityState === "hidden") return;
    const v = readVisit(userId);
    if (v) writeVisit(userId, looked(v, serverNow));
  }, [userId, serverNow]);
  return words && q.data?.since ? <Summary news={q.data} waiting={waiting.items} /> : null;
}

function Summary({ news, waiting }: { news: OverviewNews; waiting: readonly WaitingItem[] }) {
  const { t } = useTranslation();
  const above = waiting.slice(0, SHOWN);
  const fresh = waiting.filter((i) => newSince(i, news.since ?? undefined));
  const further = fresh.some((i) => !above.includes(i));
  // A failed task whose row the card above shows is told there, where the person acts on it.
  const asked = new Set(above.map((i) => i.href));
  const failed = { tasks: news.failed.tasks.filter((x) => !asked.has(taskPath(x.taskId))), more: news.failed.more };
  const done = news.finished;
  if (!news.since || (!further && failed.tasks.length === 0 && done.tasks.length === 0)) return null;
  // A list cut by the server has no true total: "50+" says so.
  const count = (l: OverviewNewsList) => (l.more ? `${l.tasks.length}+` : l.tasks.length);
  return (
    <Section
      title={t(news.clamped ? "sinceVisit.long" : "sinceVisit.title")}
      className="since-card"
      // KIN-680: a folded row; it opens by itself for what needs a look. No name to remember: each visit is news of its own.
      fold={{
        defaultOpen: further || failed.tasks.length > 0,
        // Shut by hand it still says what failed and what waits further down.
        summary: (
          <>
            {failed.tasks.length > 0 && <span>{t("sinceVisit.failed", { n: count(failed) })}</span>}
            {further && <span>{t("sinceVisit.waiting", { n: fresh.length })}</span>}
            {done.tasks.length > 0 && <span>{t("sinceVisit.done", { n: count(done) })}</span>}
          </>
        ),
      }}
      actions={!news.clamped && <RelativeTime iso={news.since} className="muted" />}
    >
      {further && (
        <p>
          <Link to="/inbox" className="touch-link tap-link since-waiting">
            <Icon of={inboxIcon} size={16} />
            {t("sinceVisit.waiting", { n: fresh.length })}
          </Link>
        </p>
      )}
      {(failed.tasks.length > 0 || done.tasks.length > 0) && (
        <div className="since-ended">
          <Ended list={failed} kind="failed" />
          <Ended list={done} kind="done" />
        </div>
      )}
    </Section>
  );
}

function Ended({ list, kind }: { list: OverviewNewsList; kind: "failed" | "done" }) {
  const { t } = useTranslation();
  const { tasks, more } = list;
  const rows = useMediaQuery("(max-width: 767.98px)") ? ROWS_PHONE : ROWS;
  if (tasks.length === 0) return null;
  const n = more ? `${tasks.length}+` : tasks.length;
  return (
    <div className={`since-${kind}`}>
      <h3>
        <Icon of={kind === "failed" ? errorIcon : successIcon} size={16} />
        {t(kind === "failed" ? "sinceVisit.failed" : "sinceVisit.done", { n })}
      </h3>
      <ul className="plain-list since-list">
        {tasks.slice(0, rows).map((x) => (
          <li key={x.taskId}>
            <Link to={taskPath(x.taskId)}>
              <span><NameText>{x.taskTitle}</NameText></span>
            </Link>
            <RelativeTime iso={x.at} className="muted" />
          </li>
        ))}
      </ul>
      {(more || tasks.length > rows) && (
        <p>
          <Link to={`/tasks?state=${kind === "failed" ? "FAILED" : "COMPLETED"}`} className="touch-link tap-link">
            {t(kind === "failed" ? "sinceVisit.allFailed" : "sinceVisit.allDone")}
          </Link>
        </p>
      )}
    </div>
  );
}
