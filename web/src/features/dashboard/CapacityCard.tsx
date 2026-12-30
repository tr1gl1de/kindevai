import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { CLIUsageWindowState, Runner, StorageLevel, StorageMachine, StorageOverview, StorageVolume } from "../../api/types";
import { Badge, LevelBadge } from "../../ui/Badge";
import { Section, type SectionFold } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { Disclosure } from "../../ui/Disclosure";
import { Meter, meterTone, type MeterTone } from "../../ui/Meter";
import { formatBytes, formatDateTime } from "../../ui/format";
import { cliName } from "../../ui/labels";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { useGHRunners } from "../ghRunners/queries";
import { summarize, type Summary } from "../ghRunners/model";
import { Drops } from "../runners/OutputStorageSummary";
import { useRunners, useStorageOverview } from "../runners/queries";
import { formatPercent } from "../runners/usage";
import { useSettled } from "./api";
import { LoadProblem } from "./LoadProblem";

const MINUTE_MS = 60_000;

interface Row {
  cli: string;
  percent: number;
  runner: string;
  runnerId: string;
  resetsAt: string | null;
  state: CLIUsageWindowState;
}

const RANK: Record<CLIUsageWindowState, number> = { full: 2, high: 1, ok: 0, reset: 0 };

/** How soon a problem wants a look (KIN-486): 0 stops work now, then a machine that is away, then what runs short, then the rest. */
type Urgency = 0 | 1 | 2 | 3;
/** A problem in one short line, for the phone, and with its details. */
interface Problem {
  key: string;
  name: string;
  href: string;
  notes: ReactNode;
  short: string;
  urgency: Urgency;
}
const DISK_URGENCY: Record<StorageLevel, Urgency> = { critical: 0, high: 2, warning: 3, ok: 3 };
/** As many short lines as a phone shows before "n more". */
const SHORT = 3;

/**
 * Per CLI, its worst current window across the approved runners' fresh snapshots (KIN-142): a held ("full") or near
 * ("high") window first, then the fullest. Stale snapshots and windows of unknown use (reset) never count.
 */
export function fullestByCli(runners: Runner[]): Row[] {
  const best = new Map<string, Row>();
  for (const r of runners) {
    if (r.status !== "approved") continue;
    for (const s of r.usage ?? []) {
      if (s.stale) continue;
      for (const w of s.windows) {
        if (w.usedPercent === null) continue;
        const cur = best.get(s.cli);
        if (!cur || RANK[w.state] > RANK[cur.state] || (RANK[w.state] === RANK[cur.state] && w.usedPercent > cur.percent)) {
          best.set(s.cli, { cli: s.cli, percent: w.usedPercent, runner: r.hostname, runnerId: r.id, resetsAt: w.resetsAt, state: w.state });
        }
      }
    }
  }
  return [...best.values()].sort((a, b) => a.cli.localeCompare(b.cli));
}

const DISK_TONE: Record<StorageLevel, MeterTone> = { ok: "ok", warning: "warning", high: "warning", critical: "danger" };

const fullest = (m: StorageMachine) =>
  m.volumes.reduce<StorageVolume | undefined>((a, v) => (!a || v.usedPercent > a.usedPercent ? v : a), undefined);

/** The fullest disk of all machines with a current report: the one that decides how much room is left. */
const tightest = (s: StorageOverview | undefined) =>
  s?.machines.flatMap((m) => m.volumes).reduce<StorageVolume | undefined>((a, v) => (v.stale || (a && a.usedPercent >= v.usedPercent) ? a : v), undefined);

/**
 * KIN-273: whether the agents have where to work, in one card instead of four (runners online, CLI limits KIN-172,
 * storage KIN-20, GitHub runners KIN-219): figures for what limits the work, then a line per machine that needs
 * attention. What is fine is not listed; the pages behind the links have everything. Folded (KIN-643), it opens by
 * itself while something is wrong (a failed read, no machine, a line that needs a look); shut, its heading says so.
 */
export function CapacityCard({ onSettled, optional, fold }: { onSettled?: () => void; optional?: boolean; fold?: SectionFold }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const runners = useRunners(MINUTE_MS);
  const storage = useStorageOverview(true);
  const gh = useGHRunners(MINUTE_MS);
  useSettled(useFirstLoad(runners, storage, gh), onSettled);
  const approved = (runners.data ?? []).filter((r) => r.status === "approved");
  const online = approved.filter((r) => r.availability === "online").length;
  const limits = fullestByCli(approved);
  // Snapshots exist but none is fresh: say so (stale numbers are never shown as current).
  const stale = limits.length === 0 && approved.some((r) => (r.usage ?? []).length > 0);
  const disk = tightest(storage.data);
  const summary = gh.data?.length ? summarize(gh.data) : null;
  const queries = [runners, storage, gh];
  const problems = useProblems(approved, limits, storage.data);
  const phone = useMediaQuery("(max-width: 767.98px)");
  const down = summary?.unavailable.reduce((n, u) => n + u.count, 0) ?? 0;
  const lines: Pick<Problem, "key" | "href" | "short" | "urgency">[] = [...problems];
  if (summary && down > 0) {
    lines.push({
      key: "github-runners", href: "/github-runners", urgency: down === summary.total ? 0 : 2,
      short: down === summary.total ? t("overview.ghAllDown") : t("overview.ghSomeDown", { count: down }),
    });
  }
  lines.sort((a, b) => a.urgency - b.urgency);
  const details = (
    <>
      {summary && <GHLine s={summary} />}
      {problems.length > 0 && (
        <ul className="plain-list capacity-problems touch-links" aria-label={t(phone ? "overview.capacityDetails" : "overview.attention")}>
          {problems.map((p) => (
            <li key={p.key}>
              <Link to={p.href}><Name>{p.name}</Name></Link>
              {p.notes}
            </li>
          ))}
        </ul>
      )}
    </>
  );
  // An installation without projects: nothing to say until a machine is there or something is wrong.
  if (optional && approved.length === 0 && !summary && problems.length === 0 && !queries.some((q) => q.isError)) return null;
  const failed = queries.some((q) => q.isError);
  const none = !!runners.data && approved.length === 0;
  const state = failed ? (
    <Badge tone="danger">{t("overview.integration_unknown")}</Badge>
  ) : queries.some((q) => q.isPending) ? undefined : (
    <>
      {/* No machine at all is a problem of its own: the same words, as a warning. */}
      {none && lines.length === 0 && <Badge tone="warning">{t("overview.machinesOnline", { online: 0, total: 0 })}</Badge>}
      {approved.length > 0 && <span>{t("overview.machinesOnline", { online, total: approved.length })}</span>}{" "}
      {lines.length > 0 && <Badge tone={lines[0]!.urgency === 0 ? "danger" : "warning"}>{t("overview.attention")}: {lines.length}</Badge>}
    </>
  );
  return (
    <Section title={t("overview.capacityTitle")} className="capacity-card" block={!fold}
      fold={fold && { ...fold, summary: state, defaultOpen: failed || none || lines.length > 0 }} actions={
      <>
        {approved.length > 0 && <Link to="/machines">{t("overview.machinesOnline", { online, total: approved.length })}</Link>}
        <Link to="/infrastructure/storage">{t("overview.disks")}</Link>
      </>
    }>
      <div className="capacity-body">
      <LoadProblem queries={queries} />
      {queries.some((q) => q.isPending) && <Skeleton lines={2} />}
      {runners.data && approved.length === 0 && (
        <p className="capacity-line touch-links">
          {t("overview.machinesNone")} <Link to="/machines">{t("overview.addMachine")}</Link>
        </p>
      )}
      {stale && <p className="capacity-line muted">{t("overview.limitsStale")}</p>}
      {(limits.length > 0 || disk) && (
        <ul className="plain-list capacity-meters">
          {limits.map((r) => (
            <li key={r.cli}>
              <Meter label={cliName(r.cli)} value={Math.round(r.percent)} valueText={formatPercent(t, Math.round(r.percent), lng)}
                tone={r.state === "full" ? "danger" : meterTone(r.percent)} />
            </li>
          ))}
          {disk && (
            <li>
              <Meter label={t("overview.disk")} value={Math.round(disk.usedPercent)}
                valueText={formatPercent(t, Math.round(disk.usedPercent), lng)} tone={DISK_TONE[disk.level]} />
            </li>
          )}
        </ul>
      )}
      {/* KIN-594: on a phone what is wrong is named in short lines, the details open on demand. */}
      {phone && lines.length > 0 && (
        <ul className="plain-list capacity-short touch-links" aria-label={t("overview.attention")}>
          {lines.slice(0, SHORT).map((l) => (
            <li key={l.key}>
              <Link to={l.href}>{l.short}</Link>
            </li>
          ))}
          {lines.length > SHORT && <li className="muted">{t("overview.attentionMore", { count: lines.length - SHORT })}</li>}
        </ul>
      )}
      {phone && (summary || problems.length > 0) ? <Disclosure title={t("overview.capacityDetails")}>{details}</Disclosure> : details}
      </div>
    </Section>
  );
}

/** A line per AI CLI at or near its limit, per machine that is away, short of disk or reports no more, and one for the stored runner output. */
function useProblems(approved: Runner[], limits: Row[], s: StorageOverview | undefined): Problem[] {
  const { t, i18n } = useTranslation();
  const out: Problem[] = [];
  const lower = (label: string) => label.toLocaleLowerCase(i18n.language);
  const machine = (id: string) => s?.machines.find((m) => m.kind === "runner" && m.id === id);
  /** The worst thing about a machine's disk, in one line. */
  const diskShort = (name: string, m: StorageMachine): { short: string; urgency: Urgency } => {
    const v = fullest(m)!;
    if (v.level !== "ok") return { short: t("overview.shortDisk", { name, percent: Math.round(v.usedPercent) }), urgency: DISK_URGENCY[v.level] };
    return { short: t(m.kind === "runner" && !m.diskHeavyAllowed ? "overview.shortPaused" : "overview.shortStale", { name }), urgency: 3 };
  };
  /** `away`: the row already has its badge, so the disk's level is plain words (one badge per object). */
  const diskNotes = (m: StorageMachine | undefined, away: boolean) => {
    const v = m && fullest(m);
    if (!m || !v) return null;
    const percent = Math.round(v.usedPercent);
    const notes = (
      <>
        {v.level !== "ok" && (
          <>
            {away ? <span>{t(`storage.level_${v.level}`)}</span> : <LevelBadge level={v.level}>{t(`storage.level_${v.level}`)}</LevelBadge>}
            <span>{t("storage.fullest", { role: t(`storage.role_${v.role}`), percent })}</span>
          </>
        )}
        {v.stale && !away && <span>{t("storage.stale", { date: formatDateTime(v.lastReportedAt, i18n.language) })}</span>}
        {m.kind === "runner" && !m.diskHeavyAllowed && <span>{t("storage.diskHeavyPaused")}</span>}
      </>
    );
    return v.level !== "ok" || (v.stale && !away) || (m.kind === "runner" && !m.diskHeavyAllowed) ? notes : null;
  };
  for (const r of limits) {
    if (r.state !== "full" && r.state !== "high") continue;
    out.push({
      key: r.cli, name: cliName(r.cli), href: `/machines/${encodeURIComponent(r.runnerId)}`,
      short: `${cliName(r.cli)}: ${lower(t(`overview.limit_${r.state}`))}`, urgency: r.state === "full" ? 0 : 2,
      notes: (
        <>
          <Badge tone={r.state === "full" ? "danger" : "warning"}>{t(`overview.limit_${r.state}`)}</Badge>
          <span>
            <Name>{r.runner}</Name>
            {r.resetsAt && <> · {t("overview.limitResets", { date: formatDateTime(r.resetsAt, i18n.language) })}</>}
          </span>
        </>
      ),
    });
  }
  for (const r of approved) {
    const away = r.availability !== "online";
    const disk = diskNotes(machine(r.id), away);
    if (!away && !disk) continue;
    out.push({
      key: r.id, name: r.hostname, href: `/machines/${encodeURIComponent(r.id)}`,
      ...(away ? { short: `${r.hostname}: ${lower(t(`runners.availability_${r.availability}`))}`, urgency: 1 as const } : diskShort(r.hostname, machine(r.id)!)),
      notes: <>{away && <Badge tone="warning">{t(`runners.availability_${r.availability}`)}</Badge>}{disk}</>,
    });
  }
  for (const m of s?.machines ?? []) {
    const disk = m.kind === "control_plane" && diskNotes(m, false);
    if (disk) out.push({ key: m.id, name: t("storage.controlPlane"), href: "/infrastructure/storage", notes: disk, ...diskShort(t("storage.controlPlane"), m) });
  }
  const o = s?.runnerOutput;
  if (o && (o.state !== "ok" || o.droppedEvents > 0)) {
    out.push({
      key: "runner-output", name: t("storageOutput.title"), href: "/infrastructure/storage",
      short: o.state !== "ok" ? `${t("storageOutput.title")}: ${lower(t(`storageOutput.state_${o.state}`))}` : t("overview.shortDropped", { name: t("storageOutput.title") }),
      urgency: o.state === "full" ? 0 : o.state !== "ok" ? 2 : 3,
      notes: (
        <>
          {o.state !== "ok" && (
            <>
              <LevelBadge level={o.state === "full" ? "critical" : "high"}>{t(`storageOutput.state_${o.state}`)}</LevelBadge>
              <span>
                {t("storageOutput.used", { used: formatBytes(o.usedBytes, i18n.language), limit: formatBytes(o.limitBytes, i18n.language),
                  percent: Math.min(100, Math.round(o.usedPercent)) })}
              </span>
            </>
          )}
          <Drops o={o} />
        </>
      ),
    });
  }
  return out;
}

/** GitHub runners that take jobs, and why the others do not (KIN-219): every runner that is away is in a reason. */
function GHLine({ s }: { s: Summary }) {
  const { t } = useTranslation();
  return (
    <div className="capacity-gh touch-links">
      <p>
        <Link to="/github-runners">{t("ghRunners.tile")}</Link>: {t("overview.ghOnline", { online: s.online, total: s.total, busy: s.busy })}
      </p>
      {s.unavailable.length > 0 && (
        <>
          <span id="capacity-gh-why">{t("ghRunners.tileUnavailable")}:</span>
          <ul className="plain-list" aria-labelledby="capacity-gh-why">
            {s.unavailable.map((u) => (
              <li key={u.key}>
                {t(`ghRunners.reason_${u.key}`)} <span aria-hidden="true">({u.count})</span>
                <span className="visually-hidden">{t("ghRunners.tileReasonCount", { count: u.count })}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}
