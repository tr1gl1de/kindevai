import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { StorageMachine } from "../../api/types";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { EmptyState, ErrorState, Loading, PageHeading } from "../../ui/feedback";
import { Segmented } from "../../ui/Segmented";
import { errorMessage } from "../../ui/errors";
import { useStorageMachines, useStorageOverview } from "./api";
import { AvailabilityBadge } from "./AvailabilityBadge";
import { MachineVolumes } from "./MachineVolumes";
import { AgentArtifactsSection, OutputStorageSection } from "./OutputStorage";
import "./runners.css";
import { Intro } from "../../ui/Intro";
import { Name } from "../../ui/CliText";

type Days = 7 | 30;

/** Infrastructure → Storage (KIN-55, KB KIN-A-26): per machine the fill history, all volumes, forecasts, consumers. */
export function StoragePage() {
  const { t } = useTranslation();
  const q = useStorageOverview(true);
  const [days, setDays] = useState<Days>(7);
  const machines = q.data?.machines ?? [];
  const loading = useFirstLoad(q, useStorageMachines(machines.map((m) => m.id), days));
  return (
    <>
      <PageHeading>{t("storagePage.title")}</PageHeading>
      <Intro text={t("storagePage.intro")} more={t("storagePage.introMore")} />
      {q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : q.isPending || loading ? (
        <Loading />
      ) : !machines.some((m) => m.volumes.length > 0) ? (
        <>
          <EmptyState title={t("storagePage.emptyTitle")}>
            <p>{t("storage.empty")}</p>
            <Link to="/machines">{t("storagePage.openRunners")}</Link>
          </EmptyState>
          {q.data.runnerOutput && <OutputStorageSection o={q.data.runnerOutput} machines={machines} />}
          {q.data.agentArtifacts && <AgentArtifactsSection a={q.data.agentArtifacts} />}
        </>
      ) : (
        <>
          <Segmented
            label={t("storagePage.window")}
            value={days}
            onChange={setDays}
            options={([7, 30] as const).map((d) => ({ value: d, label: t("storagePage.days", { count: d }) }))}
          />
          {machines.map((m) => (
            <MachineSection key={m.id} m={m} days={days} />
          ))}
          {q.data.runnerOutput && <OutputStorageSection o={q.data.runnerOutput} machines={machines} />}
          {q.data.agentArtifacts && <AgentArtifactsSection a={q.data.agentArtifacts} />}
        </>
      )}
    </>
  );
}

function MachineSection({ m, days }: { m: StorageMachine; days: Days }) {
  const { t } = useTranslation();
  const runner = m.kind === "runner";
  const name = runner ? m.name : t("storage.controlPlane");
  const headingId = `storage-${m.id}`;
  return (
    <section className="card storage-machine" id={`machine-${m.id}`} aria-labelledby={headingId}>
      <div className="machine-head">
        <h2 id={headingId}>{runner ? <Name>{name}</Name> : name}</h2>
        {runner && <AvailabilityBadge availability={m.availability} />}
        {runner && <Link to={`/machines/${encodeURIComponent(m.id)}`}>{t("storagePage.runnerDetails")}</Link>}
      </div>
      {runner && !m.diskHeavyAllowed && <p className="warning">{t("storage.diskHeavyPaused")}</p>}
      <MachineVolumes id={m.id} days={days} consumers={runner && "all"} />
    </section>
  );
}
