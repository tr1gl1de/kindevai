import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { QueueItem, RunnerQueue } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { CliText, Name } from "../../ui/CliText";
import { formatDuration } from "../../ui/format";
import { agentLabel } from "../../ui/labels";
import { RelativeTime } from "../../ui/RelativeTime";
import { coarse, isHeld, waitDetail } from "./model";
import { PriorityBadge } from "./PriorityBadge";
import "./queues.css";

/** What the rows need beyond the item: names of projects and runners (a member gets no host names). */
export interface QueueNames {
  project: (id: string) => string | undefined;
  runner: (id: string) => string;
}

/** Work in the API's order: the start order is the scheduler's, so a list is never sorted here. */
export function QueueItems({ items, names, showRunner = true }: { items: QueueItem[]; names: QueueNames; showRunner?: boolean }) {
  return (
    <ul className="plain-list queue-items">
      {items.map((it) => (
        <QueueRow key={it.id} it={it} names={names} showRunner={showRunner} />
      ))}
    </ul>
  );
}

function QueueRow({ it, names, showRunner }: { it: QueueItem; names: QueueNames; showRunner: boolean }) {
  const { t, i18n } = useTranslation();
  const title = useId();
  const duration = (ms: number) => formatDuration(coarse(ms), i18n.language);
  const runner = it.runnerId ?? it.pinnedRunner;
  const detail = waitDetail(it);
  const project = names.project(it.projectId);
  return (
    <li className="queue-item">
      <article aria-labelledby={title}>
        {it.position > 0 && (
          <span className="queue-position">
            <span aria-hidden="true">{it.position}</span>
            <span className="visually-hidden">{t("queues.position", { n: it.position })}</span>
          </span>
        )}
        <div className="queue-item-body">
          <p className="queue-item-head">
            <Link id={title} className="queue-item-title touch-link" to={`/tasks/${encodeURIComponent(it.taskId)}`}>{it.taskTitle}</Link>
            <PriorityBadge priority={it.priority} />
          </p>
          <p className="muted small queue-item-meta">
            {it.issue && <span className="queue-item-key">{it.issue.key}</span>}
            {project && <span>{project}</span>}
            {it.phase && <span>{t(`queues.phase_${it.phase}`)}{it.stepTitle ? `: ${it.stepTitle}` : ""}</span>}
            {it.agent && <span>{agentLabel(t, it.agent)}</span>}
            {showRunner && runner && <Name>{names.runner(runner)}</Name>}
          </p>
          <p className="queue-item-state">
            <State it={it} duration={duration} />
          </p>
          {detail && <p className="muted small queue-item-detail" lang={i18n.language === "en" ? undefined : "en"}><CliText>{detail}</CliText></p>}
          {(it.status === "running" || !isHeld(it)) && <Eta it={it} duration={duration} />}
        </div>
      </article>
    </li>
  );
}

function State({ it, duration }: { it: QueueItem; duration: (ms: number) => string }) {
  const { t } = useTranslation();
  if (it.status === "running") {
    return (
      <>
        <Badge tone={it.waitReason ? "warning" : "info"}>
          {it.waitReason ? t(`queues.wait_${it.waitReason}`) : it.startedAt ? t("queues.elapsed", { duration: duration(it.elapsedMs) }) : t("queues.starting")}
        </Badge>
        {it.waitReason && it.startedAt && <span className="muted small">{t("queues.elapsed", { duration: duration(it.elapsedMs) })}</span>}
      </>
    );
  }
  return (
    <>
      <Badge tone={it.status === "next" ? "success" : isHeld(it) ? "warning" : "neutral"}>
        {it.status === "next" || !it.waitReason ? t("queues.startsNext") : t(`queues.wait_${it.waitReason}`)}
      </Badge>
      <span className="muted small">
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
      <p className="muted small queue-eta" title={t("queues.etaNoneHint")}>
        {t("queues.etaNone")}
      </p>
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
    <p className="small queue-eta" title={t("queues.etaBasis", { count: samples, median: duration(medianMs) })}>
      <span className="muted">{t("queues.etaLabel")}</span> {text}
    </p>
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
      <h3 className="queue-sub">{t("queues.running")}</h3>
      {running.length > 0 ? <QueueItems items={running} names={names} showRunner={showRunner} /> : <p className="muted">{t("queues.idle")}</p>}
      <h3 className="queue-sub">{t("queues.waiting")}</h3>
      {queued.length > 0 ? <QueueItems items={queued} names={names} showRunner={showRunner} /> : <p className="muted">{t("queues.noQueue")}</p>}
    </>
  );
}
