import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { CLIUsageWindowState, Runner } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { Meter } from "../../ui/Meter";
import { formatDateTime } from "../../ui/format";
import { useRunners } from "../runners/api";

interface Row {
  cli: string;
  percent: number;
  runner: string;
  resetsAt: string | null;
  state: CLIUsageWindowState;
}

/** Per CLI, the fullest current window across the approved runners' fresh snapshots (KIN-142); stale ones never count. */
export function fullestByCli(runners: Runner[]): Row[] {
  const best = new Map<string, Row>();
  for (const r of runners) {
    if (r.status !== "approved") continue;
    for (const s of r.usage ?? []) {
      if (s.stale) continue;
      for (const w of s.windows) {
        if (w.usedPercent === null) continue;
        const cur = best.get(s.cli);
        if (!cur || w.usedPercent > cur.percent) {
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
  const rows = fullestByCli(q.data ?? []);
  if (rows.length === 0) return null;
  return (
    <Card title={t("overview.limitsTitle")} footer={<Link to="/runners">{t("overview.openRunners")}</Link>}>
      <ul className="cli-limits" aria-label={t("overview.limitsTitle")}>
        {rows.map((r) => {
          const percent = Math.round(r.percent);
          return (
            <li key={r.cli}>
              <div className="cli-limit-head">
                <span className="cli-name">{r.cli}</span>
                {(r.state === "full" || r.state === "high") && (
                  <Badge tone={r.state === "full" ? "danger" : "warning"}>{t(`overview.limit_${r.state}`)}</Badge>
                )}
              </div>
              <Meter value={percent} label={t("overview.limitMeter", { cli: r.cli, percent })} />
              <p className="muted">
                {t("overview.limitUsed", { percent, runner: r.runner })}
                {r.resetsAt && <> · {t("overview.limitResets", { date: formatDateTime(r.resetsAt, i18n.language) })}</>}
              </p>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}
