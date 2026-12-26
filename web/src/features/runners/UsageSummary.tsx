import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { CLIUsageSnapshot } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Meter } from "../../ui/Meter";
import { cliName, formatAgo, formatPercent, formatReset, highestWindow, snapshotLevel, windowLabel, windowTone, type UsageLevel } from "./usage";
import "./runners.css";

// KIN-143: the short forms of the CLI limits — the context panel's compact list and the runners list's indicator.
// KIN-268: apart from the runner page's card (CliUsage.tsx), so the first visit, which shows the context panel, does not
// carry that card's code and strings.

const LEVEL_ORDER: UsageLevel[] = ["ok", "warning", "danger", "full"];
const LEVEL_TONE: Record<UsageLevel, Tone> = { ok: "success", warning: "warning", danger: "danger", full: "danger" };

/** The current time, ticking every `everyMs` so "resets in …" and cooldowns stay true while a page is open. */
export function useClock(everyMs = 30_000): [Date, () => void] {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), everyMs);
    return () => clearInterval(id);
  }, [everyMs]);
  return [now, () => setNow(new Date())];
}

/** The state badge of a snapshot; stale data says how old it is instead of alarming. */
export function SnapshotBadge({ snapshot: s }: { snapshot: CLIUsageSnapshot }) {
  const { t, i18n } = useTranslation();
  if (s.stale) return <Badge>{t("cliUsage.stale", { ago: formatAgo(t, s.ageSeconds, i18n.language) })}</Badge>;
  const level = snapshotLevel(s);
  return <Badge tone={LEVEL_TONE[level]}>{t(`cliUsage.level_${level}`)}</Badge>;
}

/** The context panel's compact limits of one runner (Owner): the current task's CLI first. */
export function CliUsageCompact({ snapshots, cli }: { snapshots: CLIUsageSnapshot[]; cli?: string }) {
  const { t, i18n } = useTranslation();
  const [now] = useClock();
  const lng = i18n.language;
  if (!snapshots.length) return <span className="muted">{t("cliUsage.none")}</span>;
  const ordered = [...snapshots].sort((a, b) => Number(b.cli === cli) - Number(a.cli === cli));
  return (
    <div className="usage-compact">
      {ordered.map((s) => (
        <div key={s.cli} className={`usage-cli${s.stale ? " stale" : ""}`}>
          <div className="usage-cli-head">
            <span className="usage-cli-name">{cliName(s.cli)}</span>
            <SnapshotBadge snapshot={s} />
          </div>
          {s.windows.map((w) => (
            <Meter key={w.kind} size="compact" label={windowLabel(t, w.kind)} value={w.usedPercent}
              valueText={formatPercent(t, w.usedPercent, lng)} tone={windowTone(w, s.stale)}>
              {formatReset(t, w, now, lng)}
            </Meter>
          ))}
        </div>
      ))}
    </div>
  );
}

/** The runners list's small indicator: the highest window of the runner's fresh snapshots, as a bar and a figure. */
export function UsageIndicator({ snapshots, spellNone }: { snapshots: CLIUsageSnapshot[] | undefined; spellNone?: boolean }) {
  const { t, i18n } = useTranslation();
  const fresh = (snapshots ?? []).filter((s) => !s.stale);
  // The worst state wins (a rejected CLI is never hidden behind another CLI's higher figure), then the higher figure.
  let top: { s: CLIUsageSnapshot; level: UsageLevel; p: number; kind: string } | null = null;
  for (const s of fresh) {
    const w = highestWindow(s);
    const level = snapshotLevel(s);
    const p = level === "full" ? 100 : w?.usedPercent;
    if (p == null) continue;
    const rank = LEVEL_ORDER.indexOf(level);
    if (top === null || rank > LEVEL_ORDER.indexOf(top.level) || (rank === LEVEL_ORDER.indexOf(top.level) && p > top.p)) {
      top = { s, level, p, kind: (level === "full" ? s.windows.find((x) => x.state === "full") : w)?.kind ?? w?.kind ?? "" };
    }
  }
  if (!top) {
    // KIN-179: outside a table (the context panel) a bare dash reads as a glitch: say it.
    if (spellNone) return <span className="muted small">{t("cliUsage.none")}</span>;
    return (
      <span className="muted">
        <span aria-hidden="true">—</span>
        <span className="visually-hidden">{t("cliUsage.none")}</span>
      </span>
    );
  }
  const level = top.level;
  const tone = level === "ok" ? "ok" : level === "warning" ? "warning" : "danger";
  const text = formatPercent(t, top.p, i18n.language);
  const label = t("cliUsage.highest", { window: windowLabel(t, top.kind), cli: cliName(top.s.cli) });
  return (
    <span className="usage-indicator">
      <Meter size="mini" label={label} value={top.p} valueText={text} tone={tone} />
      <span className={level === "ok" ? "small" : `small usage-level-${tone}`}>{text}</span>
      {/* The level in words: colour alone does not say that a limit is near or reached. */}
      {level !== "ok" && <span className={`small usage-level-${tone}`}>{t(`cliUsage.level_${level}`)}</span>}
    </span>
  );
}

/** The highest fresh percent of a runner, for sorting the runners list (-1 without data). */
export function usageSortValue(snapshots: CLIUsageSnapshot[] | undefined): number {
  return Math.max(
    -1,
    ...(snapshots ?? []).filter((s) => !s.stale).map((s) => (s.windows.some((w) => w.state === "full") ? 100 : highestWindow(s)?.usedPercent ?? -1)),
  );
}
