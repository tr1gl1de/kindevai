import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Card } from "../../ui/Card";
import { ErrorState } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { formatBytes } from "../../ui/format";
import { Skeleton } from "../../ui/Skeleton";
import { useGHRunners } from "./api";
import { cores, summarize, type Summary } from "./model";
import "./ghRunners.css";

const COUNTS: { key: keyof Summary & ("online" | "idle" | "busy" | "offline" | "suspended" | "failed"); label: `ghRunners.tile${"Online" | "Idle" | "Busy" | "Offline" | "Suspended" | "Failed"}`; tone?: string }[] = [
  { key: "online", label: "ghRunners.tileOnline", tone: "success" },
  { key: "idle", label: "ghRunners.tileIdle" },
  { key: "busy", label: "ghRunners.tileBusy" },
  { key: "offline", label: "ghRunners.tileOffline", tone: "danger" },
  { key: "suspended", label: "ghRunners.tileSuspended", tone: "warning" },
  { key: "failed", label: "ghRunners.tileFailed", tone: "danger" },
];

/**
 * Overview tile (KIN-219, KIN-A-30 §14.1, Owner): GitHub runners by state (online = idle + busy + draining), the sum
 * of their limits and why capacity is unavailable (reasons with runner counts). Refreshed once a minute, from the
 * runner list — never per governor measurement.
 */
export function GHRunnersTile() {
  const { t, i18n } = useTranslation();
  const q = useGHRunners(60_000);
  const s = q.data && q.data.length > 0 ? summarize(q.data) : null;
  // KIN-219: the totals and the link sit in the header, so the tile stays short on the Overview (KIN-185 height).
  const actions = (
    <div className="gh-tile-head">
      {s && (
        <span className="muted">
          {t("ghRunners.tileTotals", { count: s.total, cpu: cores(s.cpuMillis, i18n.language), memory: formatBytes(s.memoryBytes, i18n.language) })}
        </span>
      )}
      <Link className="gh-tap" to="/github-runners">{t("ghRunners.tileOpen")}</Link>
    </div>
  );
  return (
    <Card title={t("ghRunners.tile")} className="gh-tile" actions={actions}>
      {q.isError ? (
        <ErrorState message={coreErrorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : q.isPending ? (
        <Skeleton lines={2} />
      ) : !s ? (
        <p className="muted">{t("ghRunners.tileEmpty")}</p>
      ) : (
        <TileBody s={s} />
      )}
    </Card>
  );
}

function TileBody({ s }: { s: Summary }) {
  const { t } = useTranslation();
  return (
    <>
      <ul className="gh-tile-counts" aria-label={t("ghRunners.tileCounts")}>
        {COUNTS.map((c) => (
          <li key={c.key} data-tone={s[c.key] > 0 ? c.tone : undefined}>
            <span className="gh-tile-value">{s[c.key]}</span>
            <span className="gh-tile-label">{t(c.label)}</span>
          </li>
        ))}
      </ul>
      {s.unavailable.length === 0 ? (
        <p className="gh-tile-why">{t("ghRunners.tileAllAvailable")}</p>
      ) : (
        <div className="gh-tile-why">
          <span id="gh-tile-why" className="gh-tile-why-label">
            {t("ghRunners.tileUnavailable")}
          </span>
          <ul className="gh-tile-reasons" aria-labelledby="gh-tile-why">
            {s.unavailable.map((u) => (
              <li key={u.key}>
                <span>{t(`ghRunners.reason_${u.key}`)}</span>{" "}
                {/* The chip shows the bare number; assistive technology hears "2 runners". */}
                <span className="gh-tile-reason-count" aria-hidden="true">
                  {u.count}
                </span>
                <span className="visually-hidden">{t("ghRunners.tileReasonCount", { count: u.count })}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  );
}
