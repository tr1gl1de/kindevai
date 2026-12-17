import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { NodeMetrics, Runner } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { errorMessage } from "../../ui/errors";
import { ErrorState } from "../../ui/feedback";
import { formatBytes, formatDuration } from "../../ui/format";
import { agentLabel } from "../../ui/labels";
import { meterTone } from "../../ui/Meter";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import type { useRunnerChecks } from "../network/runnerChecks";
import { useAgentQueues } from "../queues/api";
import { coarse } from "../queues/model";
import { CliSetupCard } from "../runners/CliSetup";
import { EgressCheckSection } from "../runners/EgressCheck";
import { AgentUpdateCard } from "../servers/AgentUpdate";
import type { useManagedRunners } from "../servers/api";
import { cpuPercent, filesystemPercent, mainFilesystem, memoryPercent, shareOf } from "../servers/model";
import type { MetricsQuery } from "../servers/nodeCards";
import { UsageMeter } from "../servers/NodeMeters";
import type { MachineTab } from "./MachinePage";
import { missing } from "./readiness";
import { Approval, Setup } from "./Setup";
import { useKeepFocus } from "./show";

/**
 * Is the machine all right, and what to do if not (KIN-275): what it still needs before it gets work, with the controls
 * for it; then its load, what runs on it now and its AI CLIs.
 */
export function Overview({ runner: r, metrics, checks, managed, onOpen }: {
  runner: Runner;
  metrics: MetricsQuery;
  checks: ReturnType<typeof useRunnerChecks>;
  managed: ReturnType<typeof useManagedRunners>;
  onOpen: (tab: MachineTab) => void;
}) {
  const queues = useAgentQueues();
  const loading = useFirstLoad(checks, metrics, managed, queues);
  const check = checks.data?.find((c) => c.runnerId === r.id);
  const todo = missing(r, check);
  // Stays until the Owner decides again: an address that turns right by itself must not take away what is being typed.
  const [ipv4Since, setIpv4Since] = useState<string | null>();
  const needsIpv4 = todo.includes("ipv4");
  if (needsIpv4 && check && ipv4Since !== check.decidedAt) setIpv4Since(check.decidedAt);
  const showIpv4 = needsIpv4 || (!!check && ipv4Since === check.decidedAt) || (checks.isError && !check);
  useKeepFocus(todo.join(), ".machine-setup"); // a finished step may take its card away

  if (loading) return <Skeleton variant="card" lines={6} />;
  return (
    <div className="stack machine-stack">
      <Setup runner={r} check={check} onOpen={onOpen} />
      {r.status === "pending" ? (
        <Approval runner={r} />
      ) : (
        <>
          {showIpv4 && <EgressCheckSection runner={r} />}
          <AgentUpdateCard runner={r} onlyAttention />
          <Load q={metrics} />
          <div className="machine-columns">
            <Now runner={r} queues={queues} managed={managed} onOpen={onOpen} />
            {r.status === "approved" && <CliSetupCard runner={r} />}
          </div>
        </>
      )}
    </div>
  );
}

/** The filesystems worth a tile: the main one, and any other that is filling up. */
function shownDisks(d: NodeMetrics) {
  const main = mainFilesystem(d.metrics);
  return (d.metrics?.filesystems ?? []).filter((f) => f.mount === main?.mount || meterTone(filesystemPercent(f)) !== "ok");
}

function Load({ q }: { q: MetricsQuery }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  if (q.isPending) return <Skeleton variant="card" lines={3} />;
  if (!q.data) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  const d = q.data;
  const m = d.metrics;
  const mem = m?.memory;
  return (
    <section aria-label={t("machines.loadTitle")} className="machine-load">
      {!d.receivedAt || !m ? (
        <p className="muted">{t("machines.noMetrics")}</p>
      ) : (
        <>
          <ul className="plain-list machine-tiles card-rows">
            <li className="card">
              <UsageMeter label={t("servers.cpu")} percent={cpuPercent(m)} detail={m.cpu ? t("servers.coresCount", { count: m.cpu.cores }) : undefined} stale={d.stale} />
            </li>
            <li className="card">
              <UsageMeter label={t("servers.memory")} percent={memoryPercent(m)} detail={mem ? t("machines.of", { total: formatBytes(mem.totalBytes, lng) }) : undefined} stale={d.stale} />
            </li>
            {mem && mem.swapTotalBytes > 0 && (
              <li className="card">
                <UsageMeter label={t("servers.swap")} percent={shareOf(mem.swapUsedBytes, mem.swapTotalBytes)} detail={t("machines.of", { total: formatBytes(mem.swapTotalBytes, lng) })} stale={d.stale} />
              </li>
            )}
            {shownDisks(d).map((f) => (
              <li key={f.mount} className="card">
                <UsageMeter label={t("servers.diskMount", { mount: f.mount })} percent={filesystemPercent(f)} detail={t("machines.of", { total: formatBytes(f.totalBytes, lng) })} stale={d.stale} />
              </li>
            ))}
          </ul>
          <p className={d.stale ? "warning small" : "muted small"}>
            {t("servers.sampled")} <RelativeTime iso={d.sampledAt ?? d.receivedAt} />
            {d.stale && ` · ${t("servers.staleHint")}`}
          </p>
        </>
      )}
    </section>
  );
}

const SHOWN = 4;

/** The agents' steps and the GitHub jobs that run on the machine now; the rest is a tab away. */
function Now({ runner: r, queues, managed, onOpen }: {
  runner: Runner;
  queues: ReturnType<typeof useAgentQueues>;
  managed: ReturnType<typeof useManagedRunners>;
  onOpen: (tab: MachineTab) => void;
}) {
  const { t, i18n } = useTranslation();
  const work = queues.data?.runners.find((x) => x.id === r.id);
  const running = work?.running ?? [];
  const jobs = (managed.data ?? []).filter((x) => x.actual === "busy");
  const more = Math.max(0, running.length - SHOWN) + Math.max(0, jobs.length - SHOWN);
  const queued = work?.queued.length ?? 0;
  const failed = queues.isError && !queues.data ? queues : managed.isError && !managed.data ? managed : null;
  return (
    <Card
      title={t("machines.nowTitle")}
      actions={
        <Button variant="ghost" size="sm" onClick={() => onOpen("work")}>
          {t("machines.allWork")}
        </Button>
      }
    >
      {failed && <ErrorState message={errorMessage(t, failed.error)} onRetry={() => void failed.refetch()} />}
      {running.length + jobs.length > 0 ? (
        <ul className="plain-list machine-now">
          {running.slice(0, SHOWN).map((it) => (
            <li key={it.id}>
              <div>
                <Link to={`/tasks/${encodeURIComponent(it.taskId)}`}>{it.taskTitle}</Link>
                <p className="muted small">
                  {[it.issue?.key, it.agent && agentLabel(t, it.agent), it.phase && t(`queues.phase_${it.phase}`)].filter(Boolean).join(" · ")}
                </p>
              </div>
              <Badge tone={it.waitReason ? "warning" : "info"}>
                {it.waitReason
                  ? t(`queues.wait_${it.waitReason}`)
                  : it.startedAt
                    ? t("queues.elapsed", { duration: formatDuration(coarse(it.elapsedMs), i18n.language) })
                    : t("queues.starting")}
              </Badge>
            </li>
          ))}
          {jobs.slice(0, SHOWN).map((j) => (
            <li key={j.id}>
              <div>
                <Link to={`/github-runners/${encodeURIComponent(j.id)}`}>
                  <Name>{j.name}</Name>
                </Link>
                <p className="muted small">
                  {t("machines.githubRunner")} · <Name>{j.repository}</Name>
                </p>
              </div>
              <Badge tone="info">{t("ghRunners.state_busy")}</Badge>
            </li>
          ))}
        </ul>
      ) : (
        !failed && <p className="muted">{t("queues.idle")}</p>
      )}
      {(more > 0 || queued > 0) && (
        <p className="muted small">
          {[more > 0 && t("machines.moreRunning", { count: more }), queued > 0 && t("machines.queued", { count: queued })].filter(Boolean).join(" · ")}
        </p>
      )}
    </Card>
  );
}
