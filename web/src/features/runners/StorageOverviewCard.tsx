import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { StorageMachine, StorageVolume } from "../../api/types";
import { ErrorState } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { LevelBadge } from "../../ui/Badge";
import { formatDateTime } from "../../ui/format";
import { useStorageOverview } from "./queries";
import { AvailabilityBadge } from "./AvailabilityBadge";
import { OutputStorageSummary } from "./OutputStorageSummary";
import "./runners.css";
import { Skeleton } from "../../ui/Skeleton";
import { Name } from "../../ui/CliText";

/**
 * Compact Storage tile of the Overview (KIN-20, KIN-158, KB KIN-A-26): per machine its fullest volume with the level and
 * staleness; forecasts and every volume are on Infrastructure → Storage, which the tile links to.
 */
export function StorageOverviewCard() {
  const { t } = useTranslation();
  const q = useStorageOverview(true);
  const machines = q.data?.machines ?? [];
  return (
    <section className="card storage-card" aria-labelledby="ov-storage">
      <h2 id="ov-storage">{t("storage.title")}</h2>
      {q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : q.isPending ? (
        <Skeleton lines={2} />
      ) : (
        <>
          {!machines.some((m) => m.volumes.length > 0) ? (
            <p>{t("storage.empty")}</p>
          ) : (
            <ul className="machine-list">
              {machines.map((m) => (
                <MachineRow key={m.id} m={m} />
              ))}
            </ul>
          )}
          {q.data.runnerOutput && <OutputStorageSummary o={q.data.runnerOutput} />}
          <p className="storage-more">
            <Link to="/infrastructure/storage">{t("storage.openDetails")}</Link>
          </p>
        </>
      )}
    </section>
  );
}

function MachineRow({ m }: { m: StorageMachine }) {
  const { t } = useTranslation();
  const runner = m.kind === "runner";
  const name = runner ? m.name : t("storage.controlPlane");
  const v = fullest(m.volumes);
  return (
    <li className="machine">
      <div className="machine-head">
        <h3>{runner ? <Link to={`/runners/${encodeURIComponent(m.id)}`}><Name>{m.name}</Name></Link> : name}</h3>
        {runner && <AvailabilityBadge availability={m.availability} />}
      </div>
      {runner && !m.diskHeavyAllowed && <p className="warning">{t("storage.diskHeavyPaused")}</p>}
      {v ? <VolumeRow v={v} machine={name} /> : <p className="muted">{t("storage.noReport")}</p>}
    </li>
  );
}

/** The machine's fullest volume: the one that decides whether it needs attention. */
function fullest(vs: StorageVolume[]): StorageVolume | undefined {
  return vs.reduce<StorageVolume | undefined>((a, v) => (!a || v.usedPercent > a.usedPercent ? v : a), undefined);
}

/** One line per machine (KIN-158 compact tile); forecasts and every volume are on the Storage page. */
function VolumeRow({ v, machine }: { v: StorageVolume; machine: string }) {
  const { t, i18n } = useTranslation();
  const role = t(`storage.role_${v.role}`);
  const used = Math.round(v.usedPercent);
  return (
    <div className={`volume level-${v.level}${v.stale ? " stale" : ""}`}>
      <meter min={0} max={100} low={75} high={85} optimum={0} value={used}
        aria-label={t("storage.fullestLabel", { machine, role, percent: used })} />
      <p>
        <LevelBadge level={v.level}>{t(`storage.level_${v.level}`)}</LevelBadge>{" "}
        {t("storage.fullest", { role, percent: used })}
      </p>
      {v.stale && <p className="warning">{t("storage.stale", { date: formatDateTime(v.lastReportedAt, i18n.language) })}</p>}
    </div>
  );
}
