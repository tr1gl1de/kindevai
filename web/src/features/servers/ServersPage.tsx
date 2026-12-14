import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { ProvisioningJob, Runner } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { DataTable, LIST_CARDS_BELOW, type Column } from "../../ui/DataTable";
import { EmptyState, ErrorState, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatBytes } from "../../ui/format";
import { Intro } from "../../ui/Intro";
import { RelativeTime } from "../../ui/RelativeTime";
import { AddRunnerDialog } from "../runners/AddRunner";
import { useRunners } from "../runners/api";
import { finalStatus, useNodeMetrics, useProvisioningJobs } from "./api";
import { UpdateOutdatedAgents } from "./AgentUpdate";
import { AgentVersion } from "./AgentVersion";
import { ConnectionBadge } from "./ConnectionBadge";
import { cpuPercent, dockerVersion, filesystemPercent, listedServers, mainFilesystem, memoryPercent } from "./model";
import { UsageMeter } from "./NodeMeters";
import { JobStatusBadge } from "./JobStatusBadge";
import "./servers.css";

/** Owner-only (KIN-218): the machines that run Kindevai's work, with their live load, and adding one over SSH. */
export function ServersPage() {
  const { t } = useTranslation();
  // KIN-257: while an agent update runs, refresh until its outcome arrives.
  const runners = useRunners((rs) => (rs?.some((r) => r.agentUpdatePending) ? 10_000 : false));
  const empty = runners.data !== undefined && listedServers(runners.data).length === 0;
  const [adding, setAdding] = useState(false);
  const overSsh = (variant: "primary" | "secondary") => (
    <Link to="/servers/add" className={buttonClass(variant)}>
      {t("servers.add")}
    </Link>
  );
  return (
    <>
      <div className="page-head">
        <PageHeading>{t("servers.title")}</PageHeading>
        {!empty && (
          <div className="page-head-actions">
            {runners.data && <UpdateOutdatedAgents runners={listedServers(runners.data)} />}
            {overSsh("primary")}
          </div>
        )}
      </div>
      <Intro text={t("servers.intro")} more={t("servers.introMore")} />
      <PendingJobs />
      <Section title={t("servers.listTitle")}>
        <DataTable
          caption={t("servers.listTitle")}
          columns={useColumns()}
          rows={runners.data && listedServers(runners.data)}
          rowKey={(r) => r.id}
          rowHref={(r) => `/servers/${encodeURIComponent(r.id)}`}
          cardsBelow={LIST_CARDS_BELOW}
          error={runners.isError && <ErrorState message={errorMessage(t, runners.error)} onRetry={() => void runners.refetch()} />}
          empty={
            <EmptyState
              title={t("servers.empty")}
              action={
                // KIN-266: the ready install command first, SSH as the alternative.
                <>
                  <Button variant="primary" onClick={() => setAdding(true)}>
                    {t("runners.add")}
                  </Button>
                  {overSsh("secondary")}
                </>
              }
            >
              <p className="muted">{t("servers.emptyHint")}</p>
            </EmptyState>
          }
        />
      </Section>
      {adding && <AddRunnerDialog onClose={() => setAdding(false)} />}
    </>
  );
}

function useColumns(): Column<Runner>[] {
  const { t } = useTranslation();
  return [
    { key: "name", header: t("servers.name"), render: (r) => <Name>{r.hostname}</Name>, sortValue: (r) => r.hostname },
    { key: "connection", header: t("servers.connection"), render: (r) => <ConnectionBadge runner={r} />, sortValue: (r) => r.availability },
    { key: "cpu", header: t("servers.cpu"), render: (r) => <LoadCell id={r.id} kind="cpu" />, className: "server-meter-cell" },
    { key: "memory", header: t("servers.memory"), render: (r) => <LoadCell id={r.id} kind="memory" />, className: "server-meter-cell" },
    { key: "disk", header: t("servers.disk"), render: (r) => <LoadCell id={r.id} kind="disk" />, className: "server-meter-cell", hideBelow: 1100 },
    { key: "agent", header: t("servers.agent"), render: (r) => <AgentVersion runner={r} />, hideBelow: 960, className: "cell-nowrap" },
    {
      key: "docker",
      header: t("servers.docker"),
      render: (r) => {
        const v = dockerVersion(r);
        return v === null ? <span className="muted">{t("servers.notReported")}</span> : v || t("servers.dockerPresent");
      },
      hideBelow: 880,
      className: "cell-nowrap",
    },
  ];
}

/** One live reading of a listed server; each row asks for its own node's metrics. */
function LoadCell({ id, kind }: { id: string; kind: "cpu" | "memory" | "disk" }) {
  const { t, i18n } = useTranslation();
  const q = useNodeMetrics(id);
  const m = q.data?.metrics;
  const stale = q.data?.stale ?? false;
  if (kind === "cpu") return <UsageMeter size="mini" label={t("servers.cpu")} percent={cpuPercent(m)} stale={stale} />;
  if (kind === "memory") {
    const total = m?.memory?.totalBytes;
    return (
      <UsageMeter
        size="mini"
        label={t("servers.memory")}
        percent={memoryPercent(m)}
        detail={total ? formatBytes(total, i18n.language) : undefined}
        stale={stale}
      />
    );
  }
  const fs = mainFilesystem(m);
  return (
    <UsageMeter
      size="mini"
      label={t("servers.disk")}
      percent={filesystemPercent(fs)}
      detail={fs ? formatBytes(fs.totalBytes, i18n.language) : undefined}
      stale={stale}
    />
  );
}

const DAY = 24 * 3600 * 1000;

/** Additions over SSH that are still going or ended in the last day, each resumable in the wizard. */
function PendingJobs() {
  const { t } = useTranslation();
  const jobs = useProvisioningJobs();
  const [since] = useState(() => Date.now() - DAY); // fixed while the page is open
  const shown = (jobs.data ?? [])
    .filter((j) => !finalStatus(j.status) || (j.status === "failed" && Date.parse(j.updatedAt) > since))
    .slice(0, 5);
  if (shown.length === 0) return null;
  const columns: Column<ProvisioningJob>[] = [
    { key: "host", header: t("servers.jobHost"), render: (j) => <Name>{j.host}</Name> },
    { key: "status", header: t("servers.jobStatus"), render: (j) => <JobStatusBadge status={j.status} /> },
    { key: "updated", header: t("servers.jobUpdated"), render: (j) => <RelativeTime iso={j.updatedAt} />, className: "cell-nowrap" },
  ];
  return (
    <Section title={t("servers.jobsTitle")}>
      <DataTable
        caption={t("servers.jobsTitle")}
        columns={columns}
        rows={shown}
        rowKey={(j) => j.id}
        rowHref={(j) => `/servers/add?job=${encodeURIComponent(j.id)}`}
      />
    </Section>
  );
}
