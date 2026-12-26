import { lazy, Suspense, useEffect, useId, useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { QueueItem, RunnerQueue } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Name } from "../../ui/CliText";
import { formatDuration } from "../../ui/format";
import { agentLabel } from "../../ui/labels";
import { pauseIcon, pinIcon } from "../../ui/icons";
import { Disclosure } from "../../ui/Disclosure";
import { RelativeTime } from "../../ui/RelativeTime";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { useCappedWait } from "../../ui/useCappedWait";
import { coarse, isHeld, shownPriority, waitDetail } from "./model";
import { PriorityBadge } from "./PriorityBadge";
import { waitLabel } from "./waitLabel";
import "./queues.css";

// The row actions load with the first row that has any (they bring the order, pause and interrupt code with them).
type Actions = ComponentType<{ it: QueueItem }>;
let loadedActions: Actions | undefined;
const loadActions = () => import("./QueueActions").then((m) => ({ default: (loadedActions = m.QueueActions) }));
const LazyActions: Actions = lazy(loadActions);

/**
 * KIN-686: the actions' code as a first read for useFirstLoad. A page with rows waits for it with the data: a row that got
 * its buttons a moment later pushed the ones under it down. Not for long: code that hangs must not hide the work.
 */
export function useQueueActionsCode(): { isLoading: boolean; failureCount: number } {
  const [code, setCode] = useState({ isLoading: !loadedActions, failureCount: 0 });
  useEffect(() => {
    if (loadedActions) return;
    let current = true;
    const settle = (failureCount: number) => current && setCode({ isLoading: false, failureCount });
    loadActions().then(() => settle(0), () => settle(1)); // a row says it when its code cannot be had
    return () => {
      current = false;
    };
  }, []);
  const isLoading = useCappedWait(code.isLoading);
  return { ...code, isLoading };
}

/** What the rows need beyond the item: names of projects and runners (a member gets no host names). */
export interface QueueNames {
  project: (id: string) => string | undefined;
  runner: (id: string) => string;
}

/** Work in the API's order: the start order is the scheduler's, so a list is never sorted here. */
export function QueueItems({ items, names, showRunner = true, side = false }: {
  items: QueueItem[];
  names: QueueNames;
  showRunner?: boolean;
  /** Work that runs at the same time sits side by side where there is room (KIN-544). */
  side?: boolean;
}) {
  return (
    <ul className={side && items.length > 1 ? "plain-list queue-items queue-side" : "plain-list queue-items"}>
      {items.map((it) => (
        <QueueRow key={it.id} it={it} names={names} showRunner={showRunner} />
      ))}
    </ul>
  );
}

function QueueRow({ it, names, showRunner }: { it: QueueItem; names: QueueNames; showRunner: boolean }) {
  const { t, i18n } = useTranslation();
  const title = useId();
  // Code that is here already is drawn at once: a lazy component would leave the row without buttons for a frame.
  const [QueueActions] = useState<Actions>(() => loadedActions ?? LazyActions);
  const duration = (ms: number) => formatDuration(coarse(ms), i18n.language);
  const runner = it.runnerId ?? it.pinnedRunner;
  const detail = waitDetail(it);
  const project = names.project(it.projectId);
  const flagged = it.pinned || shownPriority(it.priority) !== undefined;
  const folded = !!(it.issue || it.phase || it.agent || (showRunner && runner) || detail);
  return (
    <li className="queue-item">
      <article aria-labelledby={title}>
        {it.position > 0 && (
          <span className="queue-position">
            <span aria-hidden="true">{it.position}</span>
            <span className="visually-hidden">{t("queues.position", { n: it.position })}</span>
          </span>
        )}
        <div className="item">
          <p className="row item-about">
            <Link id={title} className="queue-item-title touch-link" to={`/tasks/${encodeURIComponent(it.taskId)}`}>{it.taskTitle}</Link>
          </p>
          {/* KIN-680: one meta line: where it stands, whose it is and when. The rest is folded. */}
          <div className="meta-line queue-meta muted">
            <State it={it} duration={duration} />
            {project && <span>{project}</span>}
            {(it.status === "running" || !isHeld(it)) && !it.paused && <Eta it={it} duration={duration} />}
          </div>
          {(flagged || folded) && (
            <div className="row queue-extra small">
              <PriorityBadge priority={it.priority} />
              {it.pinned && <Badge icon={pinIcon}>{t("queues.pinned")}</Badge>}
              {folded && (
                <Disclosure title={t("ui.details")}>
                  <p className="row item-about muted">
                    {it.issue && <span className="mono">{it.issue.key}</span>}
                    {it.phase && <span>{t(`queues.phase_${it.phase}`)}{it.stepTitle ? `: ${it.stepTitle}` : ""}</span>}
                    {it.agent && <span>{agentLabel(t, it.agent)}</span>}
                    {showRunner && runner && <Name>{names.runner(runner)}</Name>}
                  </p>
                  {detail && <TechnicalDetails>{detail}</TechnicalDetails>}
                </Disclosure>
              )}
            </div>
          )}
          <Suspense fallback={null}><QueueActions it={it} /></Suspense>
        </div>
      </article>
    </li>
  );
}

function State({ it, duration }: { it: QueueItem; duration: (ms: number) => string }) {
  const { t } = useTranslation();
  if (it.paused) {
    // A person's pause comes first: whatever the scheduler would say, it hands this task nothing (KIN-533).
    return (
      <>
        <Badge tone="neutral" icon={pauseIcon}>{t("queues.paused_task")}</Badge>
        <span>{t(it.status === "running" ? "queues.pausedRunning" : "queues.pausedHint")}</span>
      </>
    );
  }
  if (it.status === "running") {
    return (
      <>
        <Badge tone={it.waitReason ? "warning" : "neutral"}>
          {it.waitReason ? waitLabel(t, it.waitReason) : it.startedAt ? t("queues.elapsed", { duration: duration(it.elapsedMs) }) : t("queues.starting")}
        </Badge>
        {it.waitReason && it.startedAt && <span>{t("queues.elapsed", { duration: duration(it.elapsedMs) })}</span>}
      </>
    );
  }
  return (
    <>
      <Badge tone={isHeld(it) ? "warning" : "neutral"}>
        {it.status === "next" || !it.waitReason ? t("queues.startsNext") : waitLabel(t, it.waitReason)}
      </Badge>
      <span>
        {t(isHeld(it) ? "queues.heldSince" : "queues.queuedSince")} <RelativeTime iso={it.since} />
      </span>
    </>
  );
}

/** An estimate always says that it is one; without data it says so instead of a guess (KB KIN-A-34 §5). */
function Eta({ it, duration }: { it: QueueItem; duration: (ms: number) => string }) {
  const { t } = useTranslation();
  if (!it.eta) {
    return (
      <span className="queue-eta" title={t("queues.etaNoneHint")}>
        {t("queues.etaNone")}
      </span>
    );
  }
  const { startInMs, finishInMs, medianMs, samples } = it.eta;
  const text =
    it.status === "running"
      ? finishInMs > 0 ? t("queues.etaFinish", { finish: duration(finishInMs) }) : t("queues.etaOverdue")
      : startInMs > 0
        ? t("queues.etaStart", { start: duration(startInMs), finish: duration(finishInMs) })
        : t("queues.etaFinish", { finish: duration(finishInMs) });
  return (
    <span className="queue-eta" title={t("queues.etaBasis", { count: samples, median: duration(medianMs) })}>
      {t("queues.etaLabel")} {text}
    </span>
  );
}

/** A runner's load in words: how many of its parallel slots are busy. */
export function RunnerLoad({ r }: { r: RunnerQueue }) {
  const { t } = useTranslation();
  return <>{r.maxParallel > 0 ? t("queues.load", { busy: r.busy, max: r.maxParallel }) : t("queues.loadNoLimit", { count: r.busy })}</>;
}

/** One runner's or CLI's work: what runs on it, then what waits for it in start order. */
export function GroupWork({ running, queued, names, showRunner }: {
  running: QueueItem[];
  queued: QueueItem[];
  names: QueueNames;
  showRunner: boolean;
}) {
  const { t } = useTranslation();
  return (
    <>
      <h3 className="heading-text queue-sub">{t("queues.running")}</h3>
      {running.length > 0 ? <QueueItems items={running} names={names} showRunner={showRunner} side /> : <p className="muted">{t("queues.idle")}</p>}
      <h3 className="heading-text queue-sub">{t("queues.waiting")}</h3>
      {queued.length > 0 ? <QueueItems items={queued} names={names} showRunner={showRunner} /> : <p className="muted">{t("queues.noQueue")}</p>}
    </>
  );
}
