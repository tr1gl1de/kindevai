import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { EnrollmentToken, ProvisioningJob, Runner, RunnerCheck } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, DENSE_LIST_BELOW, type Column } from "../../ui/DataTable";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { FilterBar, FilterCheck } from "../../ui/FilterBar";
import { formatBytes, formatDateTime } from "../../ui/format";
import { Intro } from "../../ui/Intro";
import { useListMotion } from "../../ui/motion/useListMotion";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { RelativeTime } from "../../ui/RelativeTime";
import { useUrlParams } from "../../ui/useUrlParams";
import { useRunnerChecks } from "../network/runnerChecks";
import { AddRunnerDialog } from "../runners/AddRunner";
import { useEnrollmentTokens, useRevokeEnrollmentToken, useRunners } from "../runners/api";
import { UsageIndicator, usageSortValue } from "../runners/UsageSummary";
import { UpdateOutdatedAgents } from "../servers/AgentUpdate";
import { finalStatus, useNodeMetrics, useProvisioningJobs } from "../servers/api";
import { JobStatusBadge } from "../servers/JobStatusBadge";
import { cpuPercent, filesystemPercent, listedServers, mainFilesystem, memoryPercent } from "../servers/model";
import { UsageMeter } from "../servers/NodeMeters";
import { MachineStatus } from "./MachineStatus";
import { missing, type Step } from "./readiness";
import { useKeepFocus } from "./show";
import "./machines.css";

/** A machine just added comes online without a reload; an agent update or a step of its setup shows sooner. */
const POLL_MS = 15_000;

/** Owner-only (KIN-275): every machine once — its status, what it still needs, its load and its CLI limits. */
export function MachinesPage() {
  const { t } = useTranslation();
  const runners = useRunners(POLL_MS);
  const [adding, setAdding] = useState(false);
  const listed = runners.data && listedServers(runners.data);
  const empty = listed?.length === 0;
  // KIN-162: with no machine the empty state carries the one primary action instead of the heading.
  const add = (
    <Button variant="primary" onClick={() => setAdding(true)}>
      {t("runners.add")}
    </Button>
  );
  return (
    <>
      <PageHeader title={t("machines.title")} secondary={listed && <UpdateOutdatedAgents runners={listed} />} action={listed && !empty && add} />
      {empty && <Intro text={t("machines.intro")} more={t("machines.introMore")} />}
      <MachineList runners={runners} add={add} />
      <PendingJobs />
      <PendingTokens />
      {adding && <AddRunnerDialog onClose={() => setAdding(false)} />}
    </>
  );
}

function MachineList({ runners, add }: { runners: ReturnType<typeof useRunners>; add: ReactNode }) {
  const { t } = useTranslation();
  const checks = useRunnerChecks(POLL_MS);
  const [params, setParams] = useUrlParams();
  const all = runners.data ?? [];
  const revoked = all.length - listedServers(all).length;
  const showRevoked = params.get("revoked") === "1" && revoked > 0;
  const columns = useColumns(checks.data);
  return (
    <>
      {revoked > 0 && (
        <FilterBar
          label={t("machines.filters")}
          lead={<FilterCheck label={t("machines.showRevoked", { count: revoked })} checked={showRevoked} onChange={(on) => setParams((p) => (on ? p.set("revoked", "1") : p.delete("revoked")))} />}
        />
      )}
      {checks.isError && !checks.data && <ErrorState message={t("machines.checksFailed")} onRetry={() => void checks.refetch()} />}
      <DataTable
        caption={t("machines.title")}
        columns={columns}
        rows={runners.data && (showRevoked ? all : listedServers(all))}
        rowKey={(r) => r.id}
        rowHref={(r) => `/machines/${encodeURIComponent(r.id)}`}
        listBelow={DENSE_LIST_BELOW}
        error={runners.isError && !runners.data && <ErrorState message={errorMessage(t, runners.error)} onRetry={() => void runners.refetch()} />}
        empty={
          <EmptyState title={t("runners.empty")} action={add}>
            <p className="muted">{t("runners.emptyHint")}</p>
          </EmptyState>
        }
      />
    </>
  );
}

function useColumns(checks: RunnerCheck[] | undefined): Column<Runner>[] {
  const { t } = useTranslation();
  return [
    { key: "name", header: t("runners.hostname"), render: (r) => <Name>{r.hostname}</Name>, sortValue: (r) => r.hostname },
    {
      key: "status",
      inList: "status",
      header: t("runners.status"),
      render: (r) => <MachineStatus runner={r} />,
      sortValue: (r) => (r.status === "approved" ? r.availability : r.status),
    },
    { key: "todo", inList: "below", header: t("machines.needs"), render: (r) => <Needs runner={r} check={checks?.find((c) => c.runnerId === r.id)} /> },
    { key: "load", header: t("machines.loadTitle"), render: (r) => <LoadCell runner={r} />, className: "machine-load-cell", hideBelow: 720 },
    {
      key: "usage",
      inList: "facts",
      header: t("cliUsage.title"),
      render: (r) => <UsageIndicator snapshots={r.usage} />,
      sortValue: (r) => usageSortValue(r.usage),
      hideBelow: 860,
    },
    {
      key: "projects",
      header: t("runners.projects"),
      render: (r) => (r.projects.length ? r.projects.map((p) => p.name || p.id).join(", ") : <span className="muted">{t("runners.noProjects")}</span>),
      hideBelow: 1000,
    },
  ];
}

/** A step a click on the machine's page takes; "not connected" is what the status says already. */
const actionable = (s: Step): s is Exclude<Step, "online"> => s !== "online";

/** What the machine still needs before it gets work, the next step first; nothing when it is ready. */
function Needs({ runner: r, check }: { runner: Runner; check: RunnerCheck | undefined }) {
  const { t } = useTranslation();
  if (r.status === "revoked") return null;
  const to = `/machines/${encodeURIComponent(r.id)}`;
  // Nothing else can be done before the approval, and the switch is all a disabled machine waits for.
  const steps = missing(r, check).filter(actionable);
  const shown = steps[0] === "approve" || steps[0] === "enable" ? steps.slice(0, 1) : steps;
  // An old program is something to do too, said in words: the row's one badge is its status.
  const outdated = r.agentStatus === "outdated" && (
    <Link to={to} title={t("servers.agentOutdatedHint", { version: r.controlPlaneVersion ?? "" })}>
      {t("servers.agentOutdated")}
    </Link>
  );
  if (shown.length === 0) {
    const legacy = check?.mode === "legacy" && <Link to={`${to}?tab=access`}>{t("machines.need_legacy")}</Link>;
    if (!legacy && !outdated) return null;
    return (
      <div className="row machine-needs">
        {legacy}
        {outdated}
      </div>
    );
  }
  return (
    <div className="row machine-needs">
      <span>{shown.map((s) => t(`machines.need_${s}`)).join(", ")}</span>
      {outdated}
      <Link className={buttonClass("secondary", "sm")} to={to} aria-label={t("machines.setUpNamed", { name: r.hostname })}>
        {t("machines.setUp")}
      </Link>
    </div>
  );
}

/** The live readings of a machine as one group; each row asks for its own. */
function LoadCell({ runner }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const q = useNodeMetrics(runner.id);
  const m = q.data?.metrics;
  const fs = mainFilesystem(m);
  const readings = [
    { label: t("servers.cpu"), percent: cpuPercent(m), total: undefined },
    { label: t("servers.memory"), percent: memoryPercent(m), total: m?.memory?.totalBytes },
    { label: t("servers.disk"), percent: filesystemPercent(fs), total: fs?.totalBytes },
  ];
  return (
    <div>
      {readings.map((x) => (
        <div key={x.label} className="machine-load-line">
          {/* The bar is named by itself: the word is for the eye. */}
          <span className="muted" aria-hidden="true">{x.label}</span>
          <UsageMeter size="mini" label={x.label} percent={x.percent} detail={x.total ? formatBytes(x.total, i18n.language) : undefined} stale={q.data?.stale} />
        </div>
      ))}
    </div>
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
    { key: "status", inList: "status", header: t("servers.jobStatus"), render: (j) => <JobStatusBadge status={j.status} /> },
    { key: "updated", inList: "facts", header: t("servers.jobUpdated"), render: (j) => <RelativeTime iso={j.updatedAt} />, className: "cell-nowrap" },
  ];
  return (
    <Section title={t("servers.jobsTitle")}>
      <DataTable
        caption={t("servers.jobsTitle")}
        columns={columns}
        rows={shown}
        rowKey={(j) => j.id}
        rowHref={(j) => `/machines/add?job=${encodeURIComponent(j.id)}`}
      />
    </Section>
  );
}

/** Tokens that can still enroll a machine, so the Owner can withdraw one handed out by mistake. */
function PendingTokens() {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const tokens = useEnrollmentTokens();
  const tokensFailed = useLoadFailed(tokens);
  const revoke = useRevokeEnrollmentToken();
  const [confirm, setConfirm] = useState<EnrollmentToken | null>(null);
  closeWhenRefused(tokens, confirm !== null, () => setConfirm(null));
  const [error, setError] = useState<string>();
  const motion = useListMotion();
  const pending = tokens.data?.filter((tok) => tok.state === "pending") ?? [];
  useKeepFocus(pending.length);

  async function run(tok: EnrollmentToken) {
    setError(undefined);
    try {
      const request = revoke.mutateAsync(tok.id);
      motion.expectChange(request);
      await request;
      notify(t("runners.tokenRevoked"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  if (tokensFailed) return <ErrorState message={errorMessage(t, tokens.error)} onRetry={() => void tokens.refetch()} />;
  if (pending.length === 0) return <FormAlert message={error} />;
  const columns: Column<EnrollmentToken>[] = [
    { key: "state", header: t("runners.tokenState"), render: (tok) => t(`runners.tokenState_${tok.state}`) },
    { key: "expires", inList: "facts", header: t("runners.tokenExpires"), render: (tok) => formatDateTime(tok.expiresAt, i18n.language) },
    {
      key: "revoke",
      header: t("runners.revokeToken"),
      hideHeader: true,
      render: (tok) => (
        <Button variant="danger" size="sm" onClick={() => setConfirm(tok)}>
          {t("runners.revokeToken")}
        </Button>
      ),
    },
  ];
  return (
    <Section title={t("runners.tokensTitle")}>
      <FormAlert message={error} />
      <DataTable caption={t("runners.tokensTitle")} columns={columns} rows={pending} rowKey={(tok) => tok.id} motion={motion} />
      {confirm && (
        <ConfirmDialog
          title={t("runners.revokeTokenTitle")}
          text={t("runners.revokeTokenText")}
          confirmLabel={t("runners.revokeToken")}
          cancelLabel={t("users.cancel")}
          busy={revoke.isPending}
          onConfirm={() => void run(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </Section>
  );
}
