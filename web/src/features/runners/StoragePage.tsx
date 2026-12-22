import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { StorageMachine, StorageVolume } from "../../api/types";
import { Badge, LevelBadge } from "../../ui/Badge";
import { Name } from "../../ui/CliText";
import { DataTable, type Column } from "../../ui/DataTable";
import { EmptyState, ErrorState, Loading, PageHeading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { formatBytes } from "../../ui/format";
import { Intro } from "../../ui/Intro";
import { Segmented } from "../../ui/Segmented";
import { useStorageOverview } from "./api";
import { AvailabilityBadge } from "./AvailabilityBadge";
import { MachineVolumes } from "./MachineVolumes";
import { AgentArtifactsSection, OutputStorageSection } from "./OutputStorage";
import { StorageMeter } from "./StorageMeter";
import "./runners.css";

const RANK = { ok: 0, warning: 1, high: 2, critical: 3 } as const;

/** The volume that decides how the machine stands: the worst level, then the fullest. */
const worst = (m: StorageMachine): StorageVolume | undefined =>
  [...m.volumes].sort((a, b) => RANK[b.level] - RANK[a.level] || b.usedPercent - a.usedPercent)[0];

/**
 * Settings → Storage (KIN-55, KB KIN-A-26): a row per machine with its fullest volume and when it runs out; the history,
 * the forecasts and what takes the space open under the row (KIN-279).
 */
export function StoragePage() {
  const { t, i18n } = useTranslation();
  const q = useStorageOverview(true);
  const data = useShownData(q);
  const machines = data?.machines ?? [];
  const nameOf = (m: StorageMachine) => (m.kind === "runner" ? m.name : t("storage.controlPlane"));

  const forecast = (v: StorageVolume) => {
    const f = v.forecast7d.state === "ok" ? v.forecast7d : v.forecast30d.state === "ok" ? v.forecast30d : v.forecast7d;
    if (f.state !== "ok" || f.daysTo90 === null) return <span className="muted">{t(f.state === "not_needed" ? "storage.forecastNotNeeded" : "storage.forecastInsufficient")}</span>;
    return t("storagePage.reaches90", { when: f.daysTo90 === 0 ? t("storage.reached") : t("storage.inDays", { count: f.daysTo90 }) });
  };

  const columns: Column<StorageMachine>[] = [
    {
      key: "name",
      header: t("storagePage.colMachine"),
      render: (m) => (
        <>
          <strong>{m.kind === "runner" ? <Name>{nameOf(m)}</Name> : nameOf(m)}</strong>
          {!m.diskHeavyAllowed && <p className="warning small">{t("storage.diskHeavyPaused")}</p>}
        </>
      ),
    },
    { key: "state", inList: "facts", header: t("storagePage.colConnection"), hideBelow: 760, render: (m) => m.kind === "runner" && <AvailabilityBadge availability={m.availability} /> },
    {
      key: "used",
      inList: "below",
      className: "storage-used",
      header: t("storagePage.colFullest"),
      render: (m) => {
        const v = worst(m);
        if (!v) return <span className="muted">{t("storage.noReport")}</span>;
        const percent = Math.round(v.usedPercent);
        const role = t(`storage.role_${v.role}`);
        return (
          <>
            <StorageMeter label={`${nameOf(m)}: ${role}`} percent={percent} level={v.level} stale={v.stale} />
            <span className="small">
              {t("storage.fullest", { role, percent })} · {t("storage.free", { free: formatBytes(v.availableBytes, i18n.language), total: formatBytes(v.totalBytes, i18n.language) })}
            </span>
          </>
        );
      },
    },
    {
      key: "level",
      inList: "status",
      header: t("storagePage.colState"),
      render: (m) => {
        const v = worst(m);
        return v ? <LevelBadge level={v.level}>{t(`storage.level_${v.level}`)}</LevelBadge> : <Badge>{t("storagePage.noData")}</Badge>;
      },
    },
    {
      key: "forecast",
      hideBelow: 900,
      header: t("storagePage.forecastTitle"),
      render: (m) => {
        const v = worst(m);
        return v && forecast(v);
      },
    },
  ];

  return (
    <>
      <PageHeading>{t("storagePage.title")}</PageHeading>
      <Intro text={t("storagePage.intro")} more={t("storagePage.introMore")} />
      {q.isPending ? (
        <Loading />
      ) : !data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <>
          {machines.some((m) => m.volumes.length > 0) ? (
            <DataTable
              caption={t("storagePage.title")}
              columns={columns}
              rows={machines}
              rowKey={(m) => m.id}
              rowId={(m) => `machine-${m.id}`}
              listBelow={600}
              details={{ label: t("storagePage.details"), name: nameOf, render: (m) => <MachineDetails m={m} name={nameOf(m)} /> }}
            />
          ) : (
            <EmptyState title={t("storagePage.emptyTitle")}>
              <p>{t("storage.empty")}</p>
              <Link to="/machines">{t("storagePage.openRunners")}</Link>
            </EmptyState>
          )}
          {(data.runnerOutput || data.agentArtifacts) && (
            <div className="server-storage">
              {data.runnerOutput && <OutputStorageSection o={data.runnerOutput} machines={machines} />}
              {data.agentArtifacts && <AgentArtifactsSection a={data.agentArtifacts} />}
            </div>
          )}
        </>
      )}
    </>
  );
}

/** One machine's volumes, read when its row opens. */
function MachineDetails({ m, name }: { m: StorageMachine; name: string }) {
  const { t } = useTranslation();
  const [days, setDays] = useState<7 | 30>(7);
  const runner = m.kind === "runner";
  return (
    <section aria-label={name}>
      <div className="storage-details-head">
        <Segmented
          label={t("storagePage.window")}
          value={days}
          onChange={setDays}
          options={([7, 30] as const).map((d) => ({ value: d, label: t("storagePage.days", { count: d }) }))}
        />
        {runner && (
          <Link className="tap-link" to={`/machines/${encodeURIComponent(m.id)}`}>
            {t("storagePage.runnerDetails")}
          </Link>
        )}
      </div>
      <MachineVolumes id={m.id} days={days} consumers={runner && "all"} />
    </section>
  );
}
