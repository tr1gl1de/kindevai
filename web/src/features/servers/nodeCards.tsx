import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { NodeBudget, NodeMetrics, NodePolicy, Runner } from "../../api/types";
import { pauses } from "../ghRunners/policy";
import { Badge } from "../../ui/Badge";
import { buttonClass } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { useMe } from "../identity/api";
import { Name } from "../../ui/CliText";
import { DataTable, type Column } from "../../ui/DataTable";
import { DescriptionList } from "../../ui/DescriptionList";
import { Disclosure } from "../../ui/Disclosure";
import { EmptyState, ErrorState } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { formatBytes, formatDuration } from "../../ui/format";
import { formatGib } from "../ghRunners/limits";
import { Meter, meterTone } from "../../ui/Meter";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import type { GovernorDecision, ManagedRunner, NodeMetricsSample } from "../../api/types";
import type { TFunction } from "i18next";
import { useNodeSchedule } from "../ghRunners/api";
import { cores as cpus } from "../ghRunners/model";
import { ReasonLabel, StateBadge } from "../ghRunners/parts";
import { useGovernorDecisions, useManagedRunners, useNodeBudget, useNodeMetrics, useNodePolicy } from "./api";
import { AgentVersion } from "./AgentVersion";
import { cores, cpuPercent, dockerVersion, filesystemPercent, memoryPercent, shareOf } from "./model";
import { percentText, UsageMeter } from "./NodeMeters";
import { numberFormat } from "../../ui/intl";
import "./servers.css";

// The cards of one machine's page about its hardware and load (KIN-218); the deploy wizard shows two of them (KIN-220).

export type MetricsQuery = ReturnType<typeof useNodeMetrics>;

/** Shared loading/error frame of the metrics-backed cards. */
function MetricsGate({ q, children }: { q: MetricsQuery; children: (m: NodeMetrics) => ReactNode }) {
  const { t } = useTranslation();
  const data = useShownData(q);
  if (q.isPending) return <Skeleton variant="card" lines={4} />;
  if (!data) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  return <>{children(data)}</>;
}

/** What the machine uses now, as measured on it (KIN-209); the deploy wizard shows it too (KIN-220). */
export function UsageCard({ q, headingLevel }: { q: MetricsQuery; headingLevel?: 2 | 3 }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  return (
    <Card flat title={t("servers.usageTitle")} headingLevel={headingLevel} className="server-usage">
      <MetricsGate q={q}>
        {(d) => {
          const m = d.metrics;
          const mem = m?.memory;
          const rate = (v: number) => t("servers.perSecond", { size: formatBytes(v, lng) });
          const gib = t("ghPolicy.unitShort_gib");
          return (
            <>
              {!d.receivedAt ? (
                <p className="muted">{t("servers.noMetrics")}</p>
              ) : (
                <p className="muted small">
                  {t("servers.sampled")} <RelativeTime iso={d.sampledAt ?? d.receivedAt} />
                  {d.stale && ` · ${t("servers.staleHint")}`}
                </p>
              )}
              <UsageMeter
                label={t("servers.cpu")}
                percent={cpuPercent(m)}
                detail={m?.cpu ? t("servers.coresCount", { count: m.cpu.cores }) : undefined}
                stale={d.stale}
              />
              <UsageMeter
                label={t("servers.memory")}
                percent={memoryPercent(m)}
                detail={mem ? t("servers.usedOf", { used: formatGib(mem.totalBytes - mem.availableBytes, lng, gib), total: formatGib(mem.totalBytes, lng, gib) }) : undefined}
                stale={d.stale}
              />
              {mem && mem.swapTotalBytes > 0 && (
                <UsageMeter
                  label={t("servers.swap")}
                  percent={shareOf(mem.swapUsedBytes, mem.swapTotalBytes)}
                  detail={t("servers.usedOf", { used: formatGib(mem.swapUsedBytes, lng, gib), total: formatGib(mem.swapTotalBytes, lng, gib) })}
                  stale={d.stale}
                />
              )}
              {(m?.filesystems ?? []).map((f) => (
                <UsageMeter
                  key={f.mount}
                  label={t("servers.diskMount", { mount: f.mount })}
                  percent={filesystemPercent(f)}
                  detail={t("servers.freeOf", { free: formatGib(f.availableBytes, lng, gib), total: formatGib(f.totalBytes, lng, gib) })}
                  stale={d.stale}
                />
              ))}
              {m && (
                <Disclosure variant="technical" title={t("servers.moreReadings")}>
                <DescriptionList
                  className="server-live"
                  items={[
                    { key: "pressure", label: t("servers.pressure"), value: pressureText(m.pressure, t, lng) },
                    { key: "ai", label: t("servers.aiSessions"), value: sliceText(m.ai, t, lng) },
                    { key: "ci", label: t("servers.ciWorkloads"), value: sliceText(m.workloads, t, lng) },
                    {
                      key: "net",
                      label: t("servers.network"),
                      value: m.network?.length
                        ? m.network.map((n) => t("servers.netRate", { name: n.interface, rx: rate(n.rxBytesPerSec), tx: rate(n.txBytesPerSec) })).join("; ")
                        : "—",
                    },
                    {
                      key: "io",
                      label: t("servers.diskIo"),
                      value: m.disks?.length
                        ? m.disks.map((x) => t("servers.ioRate", { name: x.device, read: rate(x.readBytesPerSec), write: rate(x.writeBytesPerSec) })).join("; ")
                        : "—",
                    },
                  ]}
                />
                </Disclosure>
              )}
            </>
          );
        }}
      </MetricsGate>
    </Card>
  );
}

function pressureText(p: NodeMetricsSample["pressure"], t: TFunction, lng: string) {
  if (!p) return "—";
  const one = (k: "cpu" | "memory" | "io") => (p[k] ? `${t(`servers.psi_${k}`)} ${percentText(p[k]!.someAvg60, lng)}` : null);
  const parts = [one("cpu"), one("memory"), one("io")].filter(Boolean);
  return parts.length ? parts.join(" · ") : "—";
}

/** A process group's share of the node (its cgroup): CPU percent and memory, "—" when not measured. */
function sliceText(v: NodeMetricsSample["ai"], t: TFunction, lng: string) {
  return v ? t("servers.sliceValue", { cpu: percentText(v.cpuPercent, lng), memory: formatGib(v.memoryBytes, lng, t("ghPolicy.unitShort_gib")) }) : "—";
}

/**
 * The CI allocation (KIN-214 budget): what the node's managed runners are given against its CI capacity — a promise,
 * drawn hatched — and, beside it, what those workloads actually use now (their cgroup slice), as a share of it.
 */
export function AllocationCard({ id, metrics, headingLevel }: { id: string; metrics: NodeMetrics | undefined; headingLevel?: 2 | 3 }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const q = useNodeBudget(id);
  const data = useShownData(q);
  return (
    <Card flat title={t("servers.allocationTitle")} headingLevel={headingLevel} className="server-allocation">
      <p className="muted">{t("servers.allocationHint")}</p>
      {q.isPending ? (
        <Skeleton variant="card" lines={3} />
      ) : !data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <AllocationBody b={data} metrics={metrics} lng={lng} />
      )}
    </Card>
  );
}

function AllocationBody({ b, metrics, lng }: { b: NodeBudget; metrics: NodeMetrics | undefined; lng: string }) {
  const { t } = useTranslation();
  const gib = t("ghPolicy.unitShort_gib");
  const num = (v: number) => numberFormat(lng, { maximumFractionDigits: 1 }).format(v);
  const cpuShare = shareOf(b.allocated.cpuMillis, b.capacity.cpuMillis);
  const memShare = shareOf(b.allocated.memoryBytes, b.capacity.memoryBytes);
  const pct = (v: number | null) => (v === null ? "" : ` (${percentText(v, lng)})`);
  const w = metrics?.metrics?.workloads;
  const threads = metrics?.hardware?.threads ?? metrics?.metrics?.cpu?.cores ?? 0;
  // The slice's CPU is a share of the whole node: in cores, against the cores the runners were given.
  const usedCores = w && threads > 0 ? (w.cpuPercent / 100) * threads : null;
  const cpuUse = shareOf(usedCores, cores(b.allocated.cpuMillis));
  const memUse = shareOf(w?.memoryBytes ?? null, b.allocated.memoryBytes);
  return (
    <>
      <p className="server-allocation-source">
        {t(`servers.source_${b.source}`)} · {t("servers.runnersCount", { count: b.runners })}
      </p>
      <Meter
        planned
        label={t("servers.cpuAllocated")}
        value={cpuShare}
        tone={cpuShare === null ? "muted" : meterTone(cpuShare)}
        valueText={
          b.capacity.cpuMillis > 0
            ? t("servers.coresOf", { used: num(cores(b.allocated.cpuMillis)), total: num(cores(b.capacity.cpuMillis)) }) + pct(cpuShare)
            : t("servers.coresNoLimit", { used: num(cores(b.allocated.cpuMillis)) })
        }
      />
      <Meter
        planned
        label={t("servers.memoryAllocated")}
        value={memShare}
        tone={memShare === null ? "muted" : meterTone(memShare)}
        valueText={
          b.capacity.memoryBytes > 0
            ? t("servers.usedOf", { used: formatGib(b.allocated.memoryBytes, lng, gib), total: formatGib(b.capacity.memoryBytes, lng, gib) }) + pct(memShare)
            : t("servers.noLimit", { used: formatGib(b.allocated.memoryBytes, lng, gib) })
        }
      />
      {(b.available.cpuMillis < 0 || b.available.memoryBytes < 0) && <p className="warning">{t("servers.oversubscribed")}</p>}
      {b.runners === 0 ? (
        <p className="muted">{t("servers.nothingAllocated")}</p>
      ) : (
        <>
          <h3 className="heading-text server-subhead">{t("servers.actualInAllocation")}</h3>
      <UsageMeter
        size="compact"
        label={t("servers.workloadsCpu")}
        percent={cpuUse}
        detail={usedCores === null ? undefined : t("servers.coresUsed", { used: num(usedCores) })}
        stale={metrics?.stale}
      />
      <UsageMeter
        size="compact"
        label={t("servers.workloadsMemory")}
        percent={memUse}
        detail={w ? formatGib(w.memoryBytes, lng, t("ghPolicy.unitShort_gib")) : undefined}
        stale={metrics?.stale}
      />
        </>
      )}
    </>
  );
}

/** The hardware, the system and what runs the workloads. */
export function InventoryCard({ runner: r, metrics }: { runner: Runner; metrics: MetricsQuery }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const docker = dockerVersion(r);
  const me = useMe(false).data;
  const failed = metrics.isError && !metrics.data;
  const summary = failed ? <Badge tone="danger">{t("overview.integration_unknown")}</Badge> : `${r.os}/${r.arch}`;
  return (
    <Section block title={t("servers.inventoryTitle")} className="server-inventory"
      fold={{ rememberAs: me ? `machine.inventory.${me.id}` : undefined, summary, defaultOpen: failed, problem: failed }}>
      <MetricsGate q={metrics}>
        {(d) => {
          const hw = d.hardware;
          const m = d.metrics;
          return (
            <>
              <DescriptionList
                items={[
                  { key: "cpu", label: t("servers.cpuModel"), value: hw?.cpuModel || "—" },
                  { key: "count", label: t("servers.cpuCount"), value: hw ? t("servers.coresThreads", { cores: hw.cores, threads: hw.threads }) : "—" },
                  { key: "ram", label: t("servers.ram"), value: hw ? formatGib(hw.memoryBytes, lng, t("ghPolicy.unitShort_gib")) : "—" },
                  { key: "os", label: t("servers.platform"), value: `${r.os}/${r.arch}` },
                  { key: "kernel", label: t("servers.kernel"), value: hw?.kernel || "—", mono: true },
                  { key: "cgroup", label: t("servers.cgroup"), value: hw ? (hw.cgroupV2 ? t("servers.yes") : t("servers.no")) : "—" },
                  { key: "agent", label: t("servers.agent"), value: <AgentVersion runner={r} /> },
                  { key: "docker", label: t("servers.docker"), value: docker === null ? t("servers.notReported") : docker || t("servers.dockerPresent") },
                ]}
              />
              <h3 className="heading-text server-subhead">{t("servers.disks")}</h3>
              {m?.filesystems?.length ? (
                <ul className="server-plain-list">
                  {m.filesystems.map((f) => (
                    <li key={f.mount}>
                      <code>{f.mount}</code> — {t("servers.freeOf", { free: formatGib(f.availableBytes, lng, t("ghPolicy.unitShort_gib")), total: formatGib(f.totalBytes, lng, t("ghPolicy.unitShort_gib")) })}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="muted">—</p>
              )}
              <h3 className="heading-text server-subhead">{t("servers.network")}</h3>
              {m?.network?.length ? (
                <ul className="server-plain-list">
                  {m.network.map((n) => (
                    <li key={n.interface}>
                      <code>{n.interface}</code>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="muted">—</p>
              )}
            </>
          );
        }}
      </MetricsGate>
    </Section>
  );
}

/** The managed GitHub Actions runners on the machine. */
export function WorkloadsCard({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const q = useManagedRunners(runner.id);
  const data = useShownData(q);
  const failed = !data && q.isError;
  const num = (v: number) => numberFormat(lng, { maximumFractionDigits: 2 }).format(v);
  const columns: Column<ManagedRunner>[] = [
    { key: "name", header: t("servers.wlName"), render: (w) => <Name>{w.name}</Name>, sortValue: (w) => w.name }, // linked: rowHref (KIN-219)
    { key: "repo", inList: "facts", header: t("servers.wlRepository"), render: (w) => w.repository, hideBelow: 880 },
    { key: "state", inList: "status", header: t("servers.wlState"), render: (w) => <StateBadge state={w.actual} /> },
    { key: "reason", inList: "facts", header: t("servers.wlReason"), render: (w) => (w.reason ? <ReasonLabel reason={w.reason} /> : "—") },
    {
      key: "limits",
      header: t("servers.wlLimits"),
      render: (w) =>
        t("servers.wlLimitsValue", {
          cpu: w.resources.cpuMillis ? num(cores(w.resources.cpuMillis)) : "—",
          memory: w.resources.memoryBytes ? formatGib(w.resources.memoryBytes, lng, t("ghPolicy.unitShort_gib")) : "—",
        }),
      className: "cell-nowrap",
    },
  ];
  return (
    <Card
      flat
      title={t("servers.workloadsTitle")}
      className="server-workloads"
      actions={
        <>
          <Link to={`/github-runners?server=${encodeURIComponent(runner.id)}`}>{t("servers.workloadsManage")}</Link>
          {runner.status === "approved" && (
            <Link className={buttonClass()} to={`/github-runners/new?server=${encodeURIComponent(runner.id)}`}>
              {t("ghRunners.deploy")}
            </Link>
          )}
        </>
      }
    >
      <p className="muted">{t("servers.workloadsHint")}</p>
      <DataTable
        caption={t("servers.workloadsTitle")}
        columns={columns}
        rows={data}
        rowKey={(w) => w.id}
        rowHref={(w) => `/github-runners/${encodeURIComponent(w.id)}`}
        error={failed && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
        empty={
          <EmptyState title={t("servers.workloadsEmpty")} mood="none" level={3}>
            <p className="muted">{t("servers.workloadsEmptyHint")}</p>
          </EmptyState>
        }
      />
    </Card>
  );
}

export function PolicyCard({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useNodePolicy(id);
  const data = useShownData(q);
  return (
    <Card flat title={t("servers.policyTitle")} className="server-policy">
      {q.isPending ? (
        <Skeleton variant="card" lines={4} />
      ) : !data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <PolicyBody id={id} v={data} />
      )}
    </Card>
  );
}

function PolicyBody({ id, v }: { id: string; v: NodePolicy }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const p = v.policy;
  const plan = usePlanFacts(id, v);
  const pct = (n: number) => percentText(n, lng);
  const dur = (s: number) => formatDuration(s * 1000, lng);
  const onOff = (b: boolean) => (b ? t("servers.on") : t("servers.off"));
  // Thresholds do nothing while the automatic suspension is off (governor/domain): none is shown as in force.
  const paused = pauses(p);
  const suspend = [
    p.suspend.cpuAbovePercent > 0 && t("servers.cpuAbove", { value: pct(p.suspend.cpuAbovePercent) }),
    p.suspend.memoryAvailableBelowPercent > 0 && t("servers.memBelow", { value: pct(p.suspend.memoryAvailableBelowPercent) }),
    p.suspend.minAvailableMemoryBytes > 0 && t("servers.memBelow", { value: formatGib(p.suspend.minAvailableMemoryBytes, lng, t("ghPolicy.unitShort_gib")) }),
    p.suspend.psiMemorySomeAvg60 > 0 && t("servers.psiAbove", { name: t("servers.psi_memory"), value: pct(p.suspend.psiMemorySomeAvg60) }),
    p.suspend.psiIoFullAvg60 > 0 && t("servers.psiAbove", { name: t("servers.psi_io"), value: pct(p.suspend.psiIoFullAvg60) }),
  ].filter((x) => x !== false) as string[];
  const resume = [
    p.recovery.cpuBelowPercent > 0 && t("servers.cpuBelow", { value: pct(p.recovery.cpuBelowPercent) }),
    p.recovery.memoryAvailableAbovePercent > 0 && t("servers.memAbove", { value: pct(p.recovery.memoryAvailableAbovePercent) }),
  ].filter((x) => x !== false) as string[];
  return (
    <>
      <p className="server-badges">
        <Badge tone={paused ? "success" : "neutral"}>{paused ? t("servers.policyOn") : t("servers.policyOff")}</Badge>
        <span className="muted">{v.default ? t("servers.policyDefault") : t("servers.policyCustom")}</span>
      </p>
      <DescriptionList
        items={[
          ...plan,
          {
            key: "suspend",
            label: t("servers.suspendWhen"),
            value: !paused ? t("servers.pauseNever") : suspend.length ? <Conditions lead={t("servers.anyFor", { time: dur(p.suspend.sustainedSec) })} items={suspend} /> : "—",
          },
          {
            key: "critical",
            label: t("servers.criticalWhen"),
            value:
              paused && p.critical.memoryAvailableBelowPercent > 0
                ? t("servers.memBelow", { value: pct(p.critical.memoryAvailableBelowPercent) }) +
                  (paused && p.critical.forceStop ? ` · ${t("servers.forceStop")}` : "")
                : "—",
          },
          {
            key: "resume",
            label: t("servers.resumeWhen"),
            value: resume.length ? <Conditions lead={t("servers.allFor", { time: dur(p.recovery.sustainedSec) })} items={resume} /> : "—",
          },
          { key: "disk", label: t("servers.diskMin"), value: p.disk.minFreeBytes > 0 ? formatGib(p.disk.minFreeBytes, lng, t("ghPolicy.unitShort_gib")) : "—" },
          { key: "auto", label: t("servers.automatic"), value: t("servers.autoValue", { suspend: onOff(p.autoSuspend), resume: onOff(p.autoResume) }) },
        ]}
      />
      <p>
        <Link className="tap-link" to={`/machines/${encodeURIComponent(id)}/policy`}>
          {t("servers.policyEdit")}
        </Link>
      </p>
    </>
  );
}

/** The CI budget and the schedule (KIN-276): what an Owner sets, before the thresholds that have good defaults. */
function usePlanFacts(id: string, v: NodePolicy) {
  const { t, i18n } = useTranslation();
  const q = useNodeSchedule(id);
  const { cpuMillis, memoryBytes } = v.budget;
  const data = useShownData(q);
  const plan = data?.schedule;
  return [
    {
      key: "budget",
      label: t("ghPolicy.budgetTitle"),
      value:
        cpuMillis > 0 || memoryBytes > 0
          ? t("ghPolicy.cpuMemory", { cpu: cpuMillis > 0 ? cpus(cpuMillis, i18n.language) : "—", memory: memoryBytes > 0 ? formatGib(memoryBytes, i18n.language, t("ghPolicy.unitShort_gib")) : "—" })
          : t("ghDeploy.ciBudgetNone"),
    },
    {
      key: "schedule",
      label: t("ghPolicy.scheduleTitle"),
      value: !data ? "—" : plan ? t("ghPolicy.scheduleSummary", { count: plan.windows.length, tz: plan.timezone }) : t("ghPolicy.alwaysOn"),
    },
  ];
}

/** A policy rule: when it applies, then its conditions one per line. */
function Conditions({ lead, items }: { lead: string; items: string[] }) {
  return (
    <>
      {lead}
      <ul className="server-conditions">
        {items.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
    </>
  );
}

/** Why the Resource Governor limited the node's workloads, newest first. */
export function DecisionsCard({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useGovernorDecisions(id);
  const data = useShownData(q);
  const failed = !data && q.isError;
  const columns: Column<GovernorDecision>[] = [
    { key: "at", inList: "facts", header: t("servers.decisionAt"), render: (d) => <RelativeTime iso={d.at} />, className: "cell-nowrap" },
    { key: "action", inList: "title", header: t("servers.decisionAction"), render: (d) => t(`servers.action_${d.action}`, { defaultValue: d.action }) },
    { key: "reason", inList: "facts", header: t("servers.decisionReason"), render: (d) => (d.reason === "recovered" ? t("ghRunners.reason_recovered") : <ReasonLabel reason={d.reason} />) },
    { key: "detail", header: t("servers.decisionDetail"), render: (d) => d.detail || "—", hideBelow: 880 },
  ];
  const me = useMe(false).data;
  const summary = failed ? <Badge tone="danger">{t("overview.integration_unknown")}</Badge> : data && t("overview.summaryEvents", { count: data.length });
  return (
    <Section block title={t("servers.decisionsTitle")} className="server-decisions"
      fold={{ rememberAs: me ? `machine.decisions.${me.id}` : undefined, summary, defaultOpen: failed, problem: failed }}>
      <DataTable
        caption={t("servers.decisionsTitle")}
        columns={columns}
        rows={data}
        rowKey={(d) => d.id}
        error={failed && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
        empty={<p className="muted">{t("servers.decisionsEmpty")}</p>}
      />
    </Section>
  );
}
