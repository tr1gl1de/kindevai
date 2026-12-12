import { useTranslation } from "react-i18next";
import type { RunnerOutputStorage } from "../../api/types";
import { LevelBadge } from "../../ui/Badge";
import { formatBytes, formatDateTime } from "../../ui/format";
import { StorageMeter } from "./StorageMeter";
import "./runners.css";

// Runner output stored in the Control Plane's database against its limit (KIN-52, KIN-59, KB KIN-A-18). The
// dashboard's compact block and the usage lines the Storage page shares with it; the page's sections stay in
// OutputStorage.tsx, which loads with that page (KIN-190: first-visit JS).

const badgeLevel = { ok: "ok", high: "high", full: "critical" } as const;

export function Usage({ o }: { o: RunnerOutputStorage }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const pct = Math.min(100, Math.round(o.usedPercent));
  return (
    <>
      <StorageMeter label={t("storageOutput.title")} percent={pct} level={badgeLevel[o.state]} />
      <p>
        <LevelBadge level={badgeLevel[o.state]}>{t(`storageOutput.state_${o.state}`)}</LevelBadge>{" "}
        {t("storageOutput.used", { used: formatBytes(o.usedBytes, lng), limit: formatBytes(o.limitBytes, lng), percent: pct })}
      </p>
    </>
  );
}

/** The warning while output is being dropped, otherwise a note about drops in the window (if any). */
export function Drops({ o }: { o: RunnerOutputStorage }) {
  const { t, i18n } = useTranslation();
  const date = o.lastDroppedAt ? formatDateTime(o.lastDroppedAt, i18n.language) : "";
  if (o.state === "full") {
    return <p className="warning">{t("storageOutput.dropping", { date })}</p>;
  }
  if (o.droppedEvents > 0) {
    return <p className="muted">{t("storageOutput.droppedRecently", { count: o.droppedEvents, hours: o.dropsWindowHours, date })}</p>;
  }
  return null;
}

/** Compact block of the dashboard's Storage card. */
export function OutputStorageSummary({ o }: { o: RunnerOutputStorage }) {
  const { t } = useTranslation();
  return (
    <div className={`volume output-storage state-${o.state}`}>
      <p className="volume-head">
        <span className="volume-role">{t("storageOutput.title")}</span>
      </p>
      <Usage o={o} />
      <Drops o={o} />
    </div>
  );
}
