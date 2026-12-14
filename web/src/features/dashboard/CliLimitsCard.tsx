import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { CLIUsageWindowState, Runner } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { Meter, meterTone } from "../../ui/Meter";
import { formatDateTime } from "../../ui/format";
import { useRunners } from "../runners/queries";
import { formatPercent } from "../runners/usage";
import { cliName } from "../../ui/labels";

interface Row {
  cli: string;
  percent: number;
  runner: string;
  resetsAt: string | null;
  state: CLIUsageWindowState;
}

const RANK: Record<CLIUsageWindowState, number> = { full: 2, high: 1, ok: 0, reset: 0 };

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
          best.set(s.cli, { cli: s.cli, percent: w.usedPercent, runner: r.hostname, resetsAt: w.resetsAt, state: w.state });
        }
      }
    }
  }
  return [...best.values()].sort((a, b) => a.cli.localeCompare(b.cli));
}

/**
 * Overview tile (KIN-172, Owner): how much of each AI CLI's usage limit is spent — a meter list, one row per CLI with
 * the percent, the runner and the reset time in text. Hidden until a runner reports its CLI usage.
 */
export function CliLimitsCard() {
  const { t, i18n } = useTranslation();
  const q = useRunners(60_000);
  const rs = q.data ?? [];
  const rows = fullestByCli(rs);
  // Snapshots exist but none is fresh: say so rather than hide the tile (stale numbers are never shown as current).
  const reported = rs.some((r) => r.status === "approved" && (r.usage ?? []).length > 0);
  if (rows.length === 0 && !reported) return null;
  return (
    <Card title={t("overview.limitsTitle")} footer={<Link to="/runners">{t("overview.openRunners")}</Link>}>
      {rows.length === 0 && <p className="muted">{t("overview.limitsStale")}</p>}
      {rows.length > 0 && <ul className="cli-limits" aria-label={t("overview.limitsTitle")}>
        {rows.map((r) => {
          const percent = Math.round(r.percent);
          return (
            <li key={r.cli}>
              {/* The shared Meter (KIN-143): name and percent on one row, the bar, then the runner and reset in text. */}
              <Meter label={cliName(r.cli)} value={percent} valueText={formatPercent(t, percent, i18n.language)}
                tone={r.state === "full" ? "danger" : meterTone(percent)} className="cli-limit">
                {(r.state === "full" || r.state === "high") && <Badge tone={r.state === "full" ? "danger" : "warning"}>{t(`overview.limit_${r.state}`)}</Badge>}{" "}
                {t("overview.limitUsed", { percent, runner: r.runner })}
                {r.resetsAt && <> · {t("overview.limitResets", { date: formatDateTime(r.resetsAt, i18n.language) })}</>}
              </Meter>
            </li>
          );
        })}
      </ul>}
    </Card>
  );
}
