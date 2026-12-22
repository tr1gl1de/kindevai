import { useTranslation } from "react-i18next";
import type { SpaceConsumer, StorageForecast, StorageMachineDetail, StorageVolume } from "../../api/types";
import { LevelBadge } from "../../ui/Badge";
import { Name } from "../../ui/CliText";
import { errorMessage, useShownData } from "../../ui/errors";
import { NotApplied } from "../../ui/NotApplied";
import { ErrorState, Loading } from "../../ui/feedback";
import { formatBytes, formatDateTime } from "../../ui/format";
import { useStorageMachine } from "./api";
import { HistoryChart } from "./HistoryChart";
import { MirrorTable } from "./Mirrors";
import { StorageMeter } from "./StorageMeter";
import { numberFormat } from "../../ui/intl";
import "./runners.css";

/**
 * One machine's volumes with history and forecast, and what takes the space (KIN-55): on the Storage page and on the
 * machine's own (KIN-275), which lists the mirrors apart, with their clean-up.
 */
export function MachineVolumes({ id, days, consumers }: { id: string; days: 7 | 30; consumers: "all" | "withoutMirrors" | false }) {
  const { t } = useTranslation();
  const q = useStorageMachine(id, days);
  const data = useShownData(q);
  if (!data) return q.isError ? <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} /> : <Loading />;
  const c = data.consumers;
  return (
    <div aria-busy={q.isPlaceholderData}>
      <NotApplied q={q} />
      {data.volumes.length === 0 ? (
        <p className="muted">{t("storage.noReport")}</p>
      ) : (
        data.volumes.map((v) => <VolumeDetail key={v.role} v={v} d={data} notApplied={q.notApplied} />)
      )}
      {consumers && <Consumers c={c && consumers === "withoutMirrors" ? { ...c, mirrors: undefined } : c} />}
    </div>
  );
}

function VolumeDetail({ v, d, notApplied }: { v: StorageVolume; d: StorageMachineDetail; notApplied?: boolean }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const role = t(`storage.role_${v.role}`);
  const used = Math.round(v.usedPercent);
  const samples = d.history[v.role] ?? [];
  return (
    <section className={`volume-detail level-${v.level}${v.stale ? " stale" : ""}`} aria-label={role}>
      <h3 className="heading-text">
        {role} <code className="muted"><Name>{v.mountOrVolumeId}</Name></code>
      </h3>
      <StorageMeter label={role} percent={used} level={v.level} stale={v.stale} />
      <p>
        <LevelBadge level={v.level}>{t(`storage.level_${v.level}`)}</LevelBadge>{" "}
        <span>{t("storage.used", { percent: used })}</span> ·{" "}
        {t("storage.free", { free: formatBytes(v.availableBytes, lng), total: formatBytes(v.totalBytes, lng) })}
      </p>
      <p className="muted small">
        {t("storagePage.path")}: <code>{v.path}</code>
      </p>
      <p className={v.stale ? "warning" : "muted"}>
        {t(v.stale ? "storage.stale" : "storage.reported", { date: formatDateTime(v.lastReportedAt, lng) })}
      </p>
      <ForecastTable v={v} />
      {samples.length < 2 ? ( // one measurement is a dot, not a history
        !notApplied && <p className="muted">{t("storagePage.noHistory")}</p>
      ) : (
        <HistoryChart samples={samples} days={d.days} role={role} />
      )}
    </section>
  );
}

function ForecastTable({ v }: { v: StorageVolume }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  // KIN-279: without a forecast there is nothing to put into a table.
  if (v.forecast7d.state !== "ok" && v.forecast30d.state !== "ok") {
    const unneeded = v.forecast7d.state === "not_needed" || v.forecast30d.state === "not_needed";
    return <p className="muted">{t(unneeded ? "storage.forecastNotNeeded" : "storagePage.noForecast")}</p>;
  }
  const when = (n: number | null) => (n === 0 ? t("storage.reached") : t("storage.inDays", { count: n ?? 0 }));
  const row = (label: string, f: StorageForecast) => (
    <tr key={label}>
      <th scope="row">{label}</th>
      {f.state === "ok" ? (
        <>
          <td>{t("storagePage.growth", { size: `${f.growthBytesPerDay < 0 ? "−" : "+"}${formatBytes(Math.abs(f.growthBytesPerDay), lng)}` })}</td>
          <td>{when(f.daysTo85)}</td>
          <td>{when(f.daysTo90)}</td>
        </>
      ) : (
        <td colSpan={3}>{t(f.state === "not_needed" ? "storage.forecastNotNeeded" : "storage.forecastInsufficient")}</td>
      )}
    </tr>
  );
  return (
    <div className="table-wrap">
      <table className="compact">
        <caption>{t("storagePage.forecastTitle")}</caption>
        <thead>
          <tr>
            <th scope="col">{t("storagePage.colWindow")}</th>
            <th scope="col">{t("storagePage.colGrowth")}</th>
            <th scope="col">85%</th>
            <th scope="col">90%</th>
          </tr>
        </thead>
        <tbody>
          {row(t("storagePage.window7"), v.forecast7d)}
          {row(t("storagePage.window30"), v.forecast30d)}
        </tbody>
      </table>
    </div>
  );
}

function Consumers({ c }: { c: StorageMachineDetail["consumers"] }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  if (!c) {
    return (
      <div className="consumers">
        <h3 className="heading-text">{t("storagePage.consumersTitle")}</h3>
        <p className="muted">
          {t("storagePage.consumersNone")} <code>ai-runner run --measure-space</code>
        </p>
      </div>
    );
  }
  const items = [...c.items].sort((a, b) => b.bytes - a.bytes);
  const size = (x: SpaceConsumer) =>
    x.partial ? t("storagePage.atLeast", { size: formatBytes(x.bytes, lng) }) : formatBytes(x.bytes, lng);
  const num = numberFormat(lng);
  return (
    <div className="consumers">
      <div className="table-wrap">
        <table className="compact">
          <caption>
            <h3 className="heading-text">{t("storagePage.consumersTitle")}</h3>
            <span className="muted small">{t("storagePage.consumersMeasured", { date: formatDateTime(c.measuredAt, lng) })}</span>
          </caption>
          <thead>
            <tr>
              <th scope="col">{t("storagePage.colCategory")}</th>
              <th scope="col">{t("storagePage.colSize")}</th>
              <th scope="col">{t("storagePage.colEntries")}</th>
            </tr>
          </thead>
          <tbody>
            {items.map((x) => (
              <tr key={x.category}>
                <th scope="row">{t(`storagePage.consumer_${x.category}`)}</th>
                <td>{size(x)}</td>
                <td>{x.category === "container_cache" ? "—" : num.format(x.entries)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {items.some((x) => x.partial) && <p className="muted small">{t("storagePage.partialNote")}</p>}
      {c.mirrors && c.mirrors.length > 0 && (
        <MirrorTable
          mirrors={c.mirrors}
          caption={
            <>
              <h3 className="heading-text">{t("mirrors.title")}</h3>
              <span className="muted small">{t("mirrors.storageHint")}</span>
            </>
          }
        />
      )}
    </div>
  );
}
