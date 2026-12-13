import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router";
import { isApiError } from "../../api/client";
import type { NodeBudget, NodeMetrics, NodePolicy, Runner } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { DataTable, type Column } from "../../ui/DataTable";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage } from "../../ui/errors";
import { formatBytes, formatDuration } from "../../ui/format";
import { Meter, meterTone } from "../../ui/Meter";
import { RelativeTime } from "../../ui/RelativeTime";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { Skeleton } from "../../ui/Skeleton";
import { Tabs } from "../../ui/Tabs";
import type { GovernorDecision, ManagedRunner, NodeMetricsSample } from "../../api/types";
import type { TFunction } from "i18next";
import { useRunner } from "../runners/api";
import { useGovernorDecisions, useManagedRunners, useNodeBudget, useNodeMetrics, useNodePolicy } from "./api";
import { AgentUpdateCard } from "./AgentUpdate";
import { AgentVersion } from "./AgentVersion";
import { ConnectionBadge } from "./ConnectionBadge";
import { cores, cpuPercent, dockerVersion, filesystemPercent, memoryPercent, shareOf } from "./model";
import { percentText, UsageMeter } from "./NodeMeters";
import "./servers.css";

const TABS = ["resources", "inventory", "workloads", "policies"] as const;
type Tab = (typeof TABS)[number];

/** Owner-only server page (KIN-218): live usage against the CI allocation, inventory, workloads and policy. */
export function ServerPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const runner = useRunner(id);
  const back = { to: "/servers", label: t("servers.back") };
  if (runner.isPending) return <PageSkeleton back={back} title={t("servers.detailTitle")} />;
  if (isApiError(runner.error, "not_found")) {
    return (
      <>
        <PageHeading>{t("servers.notFound")}</PageHeading>
        <p>{t("servers.notFoundText")}</p>
        <Link to="/servers">{t("servers.back")}</Link>
      </>
    );
  }
  if (runner.isError) {
    return <PageError title={t("servers.detailTitle")} back={back} message={errorMessage(t, runner.error)} onRetry={() => void runner.refetch()} />;
  }
  return <ServerView runner={runner.data} />;
}

function ServerView({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const raw = params.get("tab");
  const tab: Tab = TABS.includes(raw as Tab) ? (raw as Tab) : "resources";
  const metrics = useNodeMetrics(r.id);
  return (
    <>
      <PageHeader
        back={{ to: "/servers", label: t("servers.back") }}
        title={r.hostname}
        status={
          <>
            <ConnectionBadge runner={r} />
            {metrics.data?.stale && metrics.data.receivedAt && <Badge tone="warning">{t("servers.staleBadge")}</Badge>}
          </>
        }
      />
      <p className="muted server-links">
        {t("servers.runnerCardHint")} <Link to={`/runners/${encodeURIComponent(r.id)}`}>{t("servers.runnerCard")}</Link>
      </p>
      <AgentUpdateCard runner={r} />
      <Tabs
        label={t("servers.tabsLabel")}
        selected={tab}
        onSelect={(next) => setParams(next === "resources" ? {} : { tab: next }, { replace: true })}
        tabs={[
          { id: "resources", label: t("servers.tab_resources"), content: <ResourcesTab runner={r} metrics={metrics} /> },
          { id: "inventory", label: t("servers.tab_inventory"), content: <InventoryTab runner={r} metrics={metrics} /> },
          { id: "workloads", label: t("servers.tab_workloads"), content: <WorkloadsTab runner={r} /> },
          { id: "policies", label: t("servers.tab_policies"), content: <PoliciesTab runner={r} /> },
        ]}
      />
    </>
  );
}

type MetricsQuery = ReturnType<typeof useNodeMetrics>;

/** Shared loading/error frame of the metrics-backed cards. */
function MetricsGate({ q, children }: { q: MetricsQuery; children: (m: NodeMetrics) => ReactNode }) {
  const { t } = useTranslation();
  if (q.isPending) return <Skeleton variant="card" lines={4} />;
  if (q.isError) return <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  return <>{children(q.data)}</>;
}

function ResourcesTab({ runner, metrics }: { runner: Runner; metrics: MetricsQuery }) {
  const loading = useFirstLoad(metrics);
  return (
    <div className="server-resources">
      <UsageCard q={metrics} />
      {!loading && <AllocationCard id={runner.id} metrics={metrics.data} />}
    </div>
  );
}

/** What the machine uses now, as measured on it (KIN-209); the deploy wizard shows it too (KIN-220). */
export function UsageCard({ q, headingLevel }: { q: MetricsQuery; headingLevel?: 2 | 3 }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  return (
    <Card title={t("servers.usageTitle")} headingLevel={headingLevel} className="server-usage">
      <MetricsGate q={q}>
        {(d) => {
          const m = d.metrics;
          const mem = m?.memory;
          const rate = (v: number) => t("servers.perSecond", { size: formatBytes(v, lng) });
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
                detail={mem ? t("servers.usedOf", { used: formatBytes(mem.totalBytes - mem.availableBytes, lng), total: formatBytes(mem.totalBytes, lng) }) : undefined}
                stale={d.stale}
              />
              {mem && mem.swapTotalBytes > 0 && (
                <UsageMeter
                  label={t("servers.swap")}
                  percent={shareOf(mem.swapUsedBytes, mem.swapTotalBytes)}
                  detail={t("servers.usedOf", { used: formatBytes(mem.swapUsedBytes, lng), total: formatBytes(mem.swapTotalBytes, lng) })}
                  stale={d.stale}
                />
              )}
              {(m?.filesystems ?? []).map((f) => (
                <UsageMeter
                  key={f.mount}
                  label={t("servers.diskMount", { mount: f.mount })}
                  percent={filesystemPercent(f)}
                  detail={t("servers.freeOf", { free: formatBytes(f.availableBytes, lng), total: formatBytes(f.totalBytes, lng) })}
                  stale={d.stale}
                />
              ))}
              {m && (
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
  return v ? t("servers.sliceValue", { cpu: percentText(v.cpuPercent, lng), memory: formatBytes(v.memoryBytes, lng) }) : "—";
}

/**
 * The CI allocation (KIN-214 budget): what the node's managed runners are given against its CI capacity — a promise,
 * drawn hatched — and, beside it, what those workloads actually use now (their cgroup slice), as a share of it.
 */
export function AllocationCard({ id, metrics, headingLevel }: { id: string; metrics: NodeMetrics | undefined; headingLevel?: 2 | 3 }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const q = useNodeBudget(id);
  return (
    <Card title={t("servers.allocationTitle")} headingLevel={headingLevel} className="server-allocation">
      <p className="muted">{t("servers.allocationHint")}</p>
      {q.isPending ? (
        <Skeleton variant="card" lines={3} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <AllocationBody b={q.data} metrics={metrics} lng={lng} />
      )}
    </Card>
  );
}

function AllocationBody({ b, metrics, lng }: { b: NodeBudget; metrics: NodeMetrics | undefined; lng: string }) {
  const { t } = useTranslation();
  const num = (v: number) => new Intl.NumberFormat(lng, { maximumFractionDigits: 1 }).format(v);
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
        className="server-allocated"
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
        className="server-allocated"
        label={t("servers.memoryAllocated")}
        value={memShare}
        tone={memShare === null ? "muted" : meterTone(memShare)}
        valueText={
          b.capacity.memoryBytes > 0
            ? t("servers.usedOf", { used: formatBytes(b.allocated.memoryBytes, lng), total: formatBytes(b.capacity.memoryBytes, lng) }) + pct(memShare)
            : t("servers.noLimit", { used: formatBytes(b.allocated.memoryBytes, lng) })
        }
      />
      {(b.available.cpuMillis < 0 || b.available.memoryBytes < 0) && <p className="warning">{t("servers.oversubscribed")}</p>}
      {b.runners === 0 ? (
        <p className="muted">{t("servers.nothingAllocated")}</p>
      ) : (
        <>
          <h3 className="server-subhead">{t("servers.actualInAllocation")}</h3>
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
        detail={w ? formatBytes(w.memoryBytes, lng) : undefined}
        stale={metrics?.stale}
      />
        </>
      )}
    </>
  );
}

function InventoryTab({ runner: r, metrics }: { runner: Runner; metrics: MetricsQuery }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const docker = dockerVersion(r);
  return (
    <Card title={t("servers.inventoryTitle")} className="server-inventory">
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
                  { key: "ram", label: t("servers.ram"), value: hw ? formatBytes(hw.memoryBytes, lng) : "—" },
                  { key: "os", label: t("servers.platform"), value: `${r.os}/${r.arch}` },
                  { key: "kernel", label: t("servers.kernel"), value: hw?.kernel || "—", mono: true },
                  { key: "cgroup", label: t("servers.cgroup"), value: hw ? (hw.cgroupV2 ? t("servers.yes") : t("servers.no")) : "—" },
                  { key: "agent", label: t("servers.agent"), value: <AgentVersion runner={r} /> },
                  { key: "docker", label: t("servers.docker"), value: docker === null ? t("servers.notReported") : docker || t("servers.dockerPresent") },
                ]}
              />
              <h3 className="server-subhead">{t("servers.disks")}</h3>
              {m?.filesystems?.length ? (
                <ul className="server-plain-list">
                  {m.filesystems.map((f) => (
                    <li key={f.mount}>
                      <code>{f.mount}</code> — {t("servers.freeOf", { free: formatBytes(f.availableBytes, lng), total: formatBytes(f.totalBytes, lng) })}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="muted">—</p>
              )}
              <h3 className="server-subhead">{t("servers.network")}</h3>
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
    </Card>
  );
}

/** Reason and state labels shared by the workloads and the governor decisions. */
function useLabels() {
  const { t } = useTranslation();
  return {
    reason: (v: string | undefined) => (v ? t(`servers.reason_${v}`, { defaultValue: v }) : "—"),
    state: (v: string) => t(`servers.actual_${v}`, { defaultValue: v }),
    action: (v: string) => t(`servers.action_${v}`, { defaultValue: v }),
  };
}

function WorkloadsTab({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const q = useManagedRunners(runner.id);
  const l = useLabels();
  const num = (v: number) => new Intl.NumberFormat(lng, { maximumFractionDigits: 2 }).format(v);
  const columns: Column<ManagedRunner>[] = [
    { key: "name", header: t("servers.wlName"), render: (w) => <Name>{w.name}</Name>, sortValue: (w) => w.name }, // linked: rowHref (KIN-219)
    { key: "repo", inList: "facts", header: t("servers.wlRepository"), render: (w) => w.repository, hideBelow: 880 },
    { key: "state", inList: "status", header: t("servers.wlState"), render: (w) => <Badge tone={w.actual === "failed" ? "danger" : w.actual === "suspended" ? "warning" : "neutral"}>{l.state(w.actual)}</Badge> },
    { key: "reason", inList: "facts", header: t("servers.wlReason"), render: (w) => l.reason(w.reason) },
    {
      key: "limits",
      header: t("servers.wlLimits"),
      render: (w) =>
        t("servers.wlLimitsValue", {
          cpu: w.resources.cpuMillis ? num(cores(w.resources.cpuMillis)) : "—",
          memory: w.resources.memoryBytes ? formatBytes(w.resources.memoryBytes, lng) : "—",
        }),
      className: "cell-nowrap",
    },
  ];
  return (
    <Card
      title={t("servers.workloadsTitle")}
      className="server-workloads"
      actions={<Link to={`/github-runners?server=${encodeURIComponent(runner.id)}`}>{t("servers.workloadsManage")}</Link>}
    >
      <p className="muted">{t("servers.workloadsHint")}</p>
      <DataTable
        caption={t("servers.workloadsTitle")}
        columns={columns}
        rows={q.data}
        rowKey={(w) => w.id}
        rowHref={(w) => `/github-runners/${encodeURIComponent(w.id)}`}
        error={q.isError && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
        empty={
          <EmptyState title={t("servers.workloadsEmpty")} mood="none" level={3}>
            <p className="muted">{t("servers.workloadsEmptyHint")}</p>
          </EmptyState>
        }
      />
    </Card>
  );
}

function PoliciesTab({ runner }: { runner: Runner }) {
  return (
    <div className="server-resources">
      <PolicyCard id={runner.id} />
      <DecisionsCard id={runner.id} />
    </div>
  );
}

function PolicyCard({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useNodePolicy(id);
  return (
    <Card title={t("servers.policyTitle")} className="server-policy">
      {q.isPending ? (
        <Skeleton variant="card" lines={4} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <PolicyBody id={id} v={q.data} />
      )}
    </Card>
  );
}

function PolicyBody({ id, v }: { id: string; v: NodePolicy }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const p = v.policy;
  const pct = (n: number) => percentText(n, lng);
  const dur = (s: number) => formatDuration(s * 1000, lng);
  const onOff = (b: boolean) => (b ? t("servers.on") : t("servers.off"));
  const suspend = [
    p.suspend.cpuAbovePercent > 0 && t("servers.cpuAbove", { value: pct(p.suspend.cpuAbovePercent) }),
    p.suspend.memoryAvailableBelowPercent > 0 && t("servers.memBelow", { value: pct(p.suspend.memoryAvailableBelowPercent) }),
    p.suspend.minAvailableMemoryBytes > 0 && t("servers.memBelow", { value: formatBytes(p.suspend.minAvailableMemoryBytes, lng) }),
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
        <Badge tone={p.enabled ? "success" : "neutral"}>{p.enabled ? t("servers.policyOn") : t("servers.policyOff")}</Badge>
        <Badge>{v.default ? t("servers.policyDefault") : t("servers.policyCustom")}</Badge>
      </p>
      <DescriptionList
        items={[
          {
            key: "suspend",
            label: t("servers.suspendWhen"),
            value: suspend.length ? <Conditions lead={t("servers.anyFor", { time: dur(p.suspend.sustainedSec) })} items={suspend} /> : "—",
          },
          {
            key: "critical",
            label: t("servers.criticalWhen"),
            value:
              p.critical.memoryAvailableBelowPercent > 0
                ? t("servers.memBelow", { value: pct(p.critical.memoryAvailableBelowPercent) }) +
                  (p.critical.forceStop ? ` · ${t("servers.forceStop")}` : "")
                : "—",
          },
          {
            key: "resume",
            label: t("servers.resumeWhen"),
            value: resume.length ? <Conditions lead={t("servers.allFor", { time: dur(p.recovery.sustainedSec) })} items={resume} /> : "—",
          },
          { key: "disk", label: t("servers.diskMin"), value: p.disk.minFreeBytes > 0 ? formatBytes(p.disk.minFreeBytes, lng) : "—" },
          { key: "auto", label: t("servers.automatic"), value: t("servers.autoValue", { suspend: onOff(p.autoSuspend), resume: onOff(p.autoResume) }) },
        ]}
      />
      <p>
        <Link className="server-policy-edit" to={`/servers/${encodeURIComponent(id)}/policy`}>
          {t("servers.policyEdit")}
        </Link>
      </p>
    </>
  );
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
function DecisionsCard({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useGovernorDecisions(id);
  const l = useLabels();
  const columns: Column<GovernorDecision>[] = [
    { key: "at", inList: "facts", header: t("servers.decisionAt"), render: (d) => <RelativeTime iso={d.at} />, className: "cell-nowrap" },
    { key: "action", inList: "title", header: t("servers.decisionAction"), render: (d) => l.action(d.action) },
    { key: "reason", inList: "facts", header: t("servers.decisionReason"), render: (d) => l.reason(d.reason) },
    { key: "detail", header: t("servers.decisionDetail"), render: (d) => d.detail || "—", hideBelow: 880 },
  ];
  return (
    <Card title={t("servers.decisionsTitle")} className="server-decisions">
      <DataTable
        caption={t("servers.decisionsTitle")}
        columns={columns}
        rows={q.data}
        rowKey={(d) => d.id}
        error={q.isError && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
        empty={<p className="muted">{t("servers.decisionsEmpty")}</p>}
      />
    </Card>
  );
}
