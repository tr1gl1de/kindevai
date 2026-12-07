import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { CLIUsageSnapshot, Runner } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Meter } from "../../ui/Meter";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { Skeleton } from "../../ui/Skeleton";
import { useRefreshUsage, useRunnerUsage } from "./api";
import {
  cliName,
  formatAgo,
  formatClock,
  formatPercent,
  formatReset,
  formatWait,
  highestWindow,
  snapshotLevel,
  windowLabel,
  windowTone,
  type UsageLevel,
} from "./usage";
import "./runners.css";

// KIN-143: CLI subscription limits (KIN-142 snapshots) — the runner page card, the compact list of the context
// panel's "Runner status" card and the small indicator of the runners list. Owner only, like the runner API.

const LEVEL_ORDER: UsageLevel[] = ["ok", "warning", "danger", "full"];
const LEVEL_TONE: Record<UsageLevel, Tone> = { ok: "success", warning: "warning", danger: "danger", full: "danger" };

/** The current time, ticking every `everyMs` so "resets in …" and cooldowns stay true while a page is open. */
function useClock(everyMs = 30_000): [Date, () => void] {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), everyMs);
    return () => clearInterval(id);
  }, [everyMs]);
  return [now, () => setNow(new Date())];
}

/** The runner page's "CLI limits" card: one block per CLI with a meter per window, and the Owner's Refresh. */
export function CliUsageSection({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const usage = useRunnerUsage(runner.id);
  const refresh = useRefreshUsage(runner.id);
  const notify = useNotify();
  const [now, tick] = useClock(15_000);
  const [cooldownUntil, setCooldownUntil] = useState<number | null>(null);
  const [error, setError] = useState<string>();
  const remainingMs = cooldownUntil === null ? 0 : cooldownUntil - now.getTime();
  const coolingDown = remainingMs > 0;

  // The cooldown counts from the click, so the clock is read again with it.
  function startCooldown(secs: number) {
    setCooldownUntil(Date.now() + secs * 1000);
    tick();
  }

  async function onRefresh() {
    setError(undefined);
    try {
      await refresh.mutateAsync(undefined);
      startCooldown(usage.data?.refreshMinSeconds ?? 300);
      notify(t("cliUsage.refreshRequested"));
    } catch (err) {
      if (isApiError(err, "refresh_too_soon")) {
        const secs = Number(err.body?.retryAfterSec) || (usage.data?.refreshMinSeconds ?? 300);
        startCooldown(secs);
      } else setError(errorMessage(t, err));
    }
  }

  const actions = runner.status === "approved" && (
    <Button size="sm" onClick={() => void onRefresh()} loading={refresh.isPending} loadingText={t("form.submitting")}
      disabled={coolingDown} aria-describedby="cli-usage-refresh-note">
      {t("cliUsage.refresh")}
    </Button>
  );

  return (
    <Card title={t("cliUsage.title")} actions={actions} className="page-section cli-usage">
      {runner.status === "approved" && (
        <p id="cli-usage-refresh-note" className="muted small">
          {coolingDown
            ? t("cliUsage.refreshCooldown", { in: formatWait(remainingMs, i18n.language) })
            : t("cliUsage.refreshHint", { in: formatWait((usage.data?.refreshMinSeconds ?? 300) * 1000, i18n.language) })}
        </p>
      )}
      <FormAlert message={error} />
      {usage.isPending ? (
        <Skeleton variant="text" lines={3} />
      ) : usage.isError ? (
        <ErrorState message={errorMessage(t, usage.error)} onRetry={() => void usage.refetch()} />
      ) : usage.data.snapshots.length === 0 ? (
        <EmptyState title={t("cliUsage.empty")} level={3}>
          <p className="muted">{t("cliUsage.emptyHint")}</p>
        </EmptyState>
      ) : (
        <div className="usage-clis">
          {usage.data.snapshots.map((s) => (
            <CliBlock key={s.cli} snapshot={s} now={now} />
          ))}
        </div>
      )}
    </Card>
  );
}

/** The state badge of a snapshot; stale data says how old it is instead of alarming. */
function SnapshotBadge({ snapshot: s }: { snapshot: CLIUsageSnapshot }) {
  const { t, i18n } = useTranslation();
  if (s.stale) return <Badge>{t("cliUsage.stale", { ago: formatAgo(t, s.ageSeconds, i18n.language) })}</Badge>;
  const level = snapshotLevel(s);
  return <Badge tone={LEVEL_TONE[level]}>{t(`cliUsage.level_${level}`)}</Badge>;
}

function CliBlock({ snapshot: s, now }: { snapshot: CLIUsageSnapshot; now: Date }) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const lng = i18n.language;
  const facts = [
    t(`cliUsage.source_${s.source}`),
    s.account && t("cliUsage.account", { account: s.account }),
    !s.stale && t("cliUsage.updated", { ago: formatAgo(t, s.ageSeconds, lng) }),
  ].filter(Boolean);
  return (
    <section className={`usage-cli${s.stale ? " stale" : ""}`} aria-labelledby={id}>
      <div className="usage-cli-head">
        <h3 id={id}>{cliName(s.cli)}</h3>
        <SnapshotBadge snapshot={s} />
      </div>
      <p className="muted small">{facts.join(" · ")}</p>
      {s.windows.map((w) => (
        <Meter key={w.kind} label={windowLabel(t, w.kind)} value={w.usedPercent} valueText={formatPercent(t, w.usedPercent, lng)}
          tone={windowTone(w, s.stale)}>
          {formatReset(t, w, now, lng)}
        </Meter>
      ))}
      {s.heldUntil && !s.stale && (
        <p className="warning small">{t("cliUsage.heldUntil", { at: formatClock(new Date(s.heldUntil), now, lng) })}</p>
      )}
    </section>
  );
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
      {level === "ok" ? <span className="small">{text}</span> : <Badge tone={LEVEL_TONE[level]}>{text}</Badge>}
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
