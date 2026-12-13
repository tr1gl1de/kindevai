import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { Runner } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DescriptionList } from "../../ui/DescriptionList";
import { errorMessage } from "../../ui/errors";
import { FormAlert, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { formatBytes, formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { Segmented } from "../../ui/Segmented";
import { Tabs } from "../../ui/Tabs";
import { useUrlParams } from "../../ui/useUrlParams";
import { useRunnerChecks } from "../network/runnerChecks";
import { RunnerWork } from "../queues/RunnerWork";
import { useRunner, useRunnerAction, type RunnerAction } from "../runners/api";
import { CapabilitiesSection } from "../runners/Capabilities";
import { CliUsageSection } from "../runners/CliUsage";
import { EgressCheckSection } from "../runners/EgressCheck";
import { MachineVolumes } from "../runners/MachineVolumes";
import { MirrorsSection } from "../runners/Mirrors";
import { ParallelSteps } from "../runners/ParallelSteps";
import { ProjectsForm } from "../runners/ProjectsForm";
import { TerminalSection } from "../runners/terminal/TerminalSection";
import { TerminalSessionsSection } from "../runners/TerminalSessions";
import { AgentUpdateCard } from "../servers/AgentUpdate";
import { useManagedRunners, useNodeMetrics } from "../servers/api";
import { AllocationCard, DecisionsCard, InventoryCard, PolicyCard, UsageCard, WorkloadsCard } from "../servers/nodeCards";
import { MachineStatus } from "./MachineStatus";
import { Overview } from "./Overview";
import "./machines.css";

const TABS = ["overview", "work", "github", "limits", "storage", "access"] as const;
export type MachineTab = (typeof TABS)[number];

/** What there is to see: a machine that waits for approval has done nothing yet, a revoked one never will again. */
const tabsOf = (r: Runner): readonly MachineTab[] =>
  r.status === "pending" ? ["overview", "access"] : r.status === "revoked" ? ["access", "limits"] : TABS;

/** The page follows the machine: it comes online, updates its agent or gets a sign-in without a reload. */
const POLL_MS = 15_000;

/** Owner-only: everything about one machine (KIN-275), where the server's and the runner's pages were. */
export function MachinePage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const runner = useRunner(id, POLL_MS);
  const back = { to: "/machines", label: t("machines.back") };
  if (runner.isPending) return <PageSkeleton back={back} title={t("machines.detailTitle")} />;
  if (isApiError(runner.error, "not_found")) {
    return (
      <>
        <PageHeading>{t("machines.notFound")}</PageHeading>
        <p>{t("machines.notFoundText")}</p>
        <Link to="/machines">{t("machines.back")}</Link>
      </>
    );
  }
  if (!runner.data) {
    return <PageError title={t("machines.detailTitle")} back={back} message={errorMessage(t, runner.error)} onRetry={() => void runner.refetch()} />;
  }
  return <Machine key={id} runner={runner.data} />;
}

function Machine({ runner: r }: { runner: Runner }) {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useUrlParams();
  const metrics = useNodeMetrics(r.id);
  const checks = useRunnerChecks(5_000);
  const managed = useManagedRunners(r.id);
  const ids = tabsOf(r);
  const tab = ids.find((x) => x === params.get("tab")) ?? ids[0]!;
  const open = (next: string) => setParams((p) => (next === ids[0] ? p.delete("tab") : p.set("tab", next)));
  const hw = metrics.data?.hardware;
  const github = managed.data?.length ?? 0;
  const content: Record<MachineTab, ReactNode> = {
    overview: <Overview runner={r} metrics={metrics} checks={checks} managed={managed} onOpen={open} />,
    work: (
      <Columns>
        <RunnerWork runnerId={r.id} />
        <UsageCard q={metrics} />
      </Columns>
    ),
    github: (
      <div className="machine-stack">
        <WorkloadsCard runner={r} />
        <AllocationCard id={r.id} metrics={metrics.data} />
      </div>
    ),
    limits: r.status === "revoked" ? (
        <CliUsageSection runner={r} />
      ) : (
        <>
          <Columns>
            <CliUsageSection runner={r} />
            <ParallelSteps runner={r} />
            <PolicyCard id={r.id} />
          </Columns>
          <DecisionsCard id={r.id} />
        </>
      ),
    storage: <Storage runner={r} />,
    access: <Access runner={r} metrics={metrics} />,
  };
  return (
    <>
      <PageHeader back={{ to: "/machines", label: t("machines.back") }} title={r.hostname} status={<MachineStatus runner={r} />} />
      <p className="machine-facts muted">
        {[
          `${r.os}/${r.arch}`,
          r.agentVersion || r.version,
          hw && t("machines.threads", { count: hw.threads }),
          hw && formatBytes(hw.memoryBytes, i18n.language),
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
      {r.status === "revoked" && <p className="warning">{t("machines.revokedNotice")}</p>}
      <Tabs
        label={t("machines.tabsLabel")}
        selected={tab}
        onSelect={open}
        tabs={ids.map((x) => ({
          id: x,
          label: x === "github" && github > 0 ? `${t("machines.tab_github")} · ${github}` : t(`machines.tab_${x}`),
          content: content[x],
        }))}
      />
    </>
  );
}

const Columns = ({ children }: { children: ReactNode }) => <div className="machine-columns">{children}</div>;

function Storage({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const [days, setDays] = useState<7 | 30>(7);
  return (
    <div className="machine-stack">
      <Card
        title={t("machines.disksTitle")}
        actions={
          <Segmented
            label={t("storagePage.window")}
            value={days}
            onChange={setDays}
            options={([7, 30] as const).map((d) => ({ value: d, label: t("storagePage.days", { count: d }) }))}
          />
        }
      >
        <MachineVolumes id={r.id} days={days} consumers="withoutMirrors" />
      </Card>
      <MirrorsSection runner={r} />
    </div>
  );
}

/** Who and what may use the machine, what it is, and the way to take it out of service. */
function Access({ runner: r, metrics }: { runner: Runner; metrics: ReturnType<typeof useNodeMetrics> }) {
  const { t, i18n } = useTranslation();
  const date = (iso: string | null, empty: string) => (iso ? formatDateTime(iso, i18n.language) : empty);
  const works = r.status === "approved" || r.status === "disabled";
  return (
    <Columns>
      {works && <Projects runner={r} />}
      {works && <EgressCheckSection runner={r} />}
      {r.status === "approved" && <TerminalSection runner={r} />}
      {r.status !== "pending" && <TerminalSessionsSection runner={r} />}
      <Card title={t("runners.details")}>
        <DescriptionList
          items={[
            { label: t("runners.fingerprint"), value: r.fingerprint, mono: true },
            { label: t("runners.publicKey"), value: r.publicKey, mono: true },
            { label: t("runners.enrolled"), value: date(r.enrolledAt, "") },
            { label: t("runners.approvedAt"), value: date(r.approvedAt, "—") },
            { label: t("runners.lastSeen"), value: date(r.lastSeenAt, t("runners.never")) },
            { label: t("runners.lastHeartbeat"), value: date(r.lastHeartbeatAt, t("runners.never")) },
          ]}
        />
      </Card>
      <AgentUpdateCard runner={r} />
      <InventoryCard runner={r} metrics={metrics} />
      {r.status !== "pending" && <CapabilitiesSection runner={r} />}
      {r.status !== "revoked" && <Lifecycle runner={r} />}
    </Columns>
  );
}

/** The projects of a machine that is approved already. */
function Projects({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(r.id);
  return (
    <ProjectsForm
      key={r.projects.map((p) => p.id).join(",")}
      runner={r}
      busy={action.isPending}
      onSubmit={async (projectIds) => {
        await action.mutateAsync({ kind: "projects", projectIds });
        notify(t("runners.projectsSaved", { name: r.hostname }));
      }}
    />
  );
}

/** Disable, enable and revoke (KIN-186: in a card of their own), each named and confirmed. */
function Lifecycle({ runner: r }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(r.id);
  const [confirm, setConfirm] = useState<"disable" | "revoke" | null>(null);
  const [error, setError] = useState<string>();

  async function run(a: RunnerAction, done: "disabled" | "enabled" | "revoked") {
    setError(undefined);
    try {
      await action.mutateAsync(a);
      notify(t(`runners.${done}`, { name: r.hostname }));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(null);
    }
  }

  return (
    <Card title={t("runners.accessTitle")}>
      <p className="muted">{t("runners.accessHint")}</p>
      <FormAlert message={error} />
      <div className="form-actions">
        {r.status === "approved" && <Button onClick={() => setConfirm("disable")}>{t("runners.disable")}</Button>}
        {r.status === "disabled" && (
          <Button loading={action.isPending} loadingText={t("form.submitting")} onClick={() => void run({ kind: "enable" }, "enabled")}>
            {t("runners.enable")}
          </Button>
        )}
        <Button variant="danger" onClick={() => setConfirm("revoke")}>
          {t("runners.revoke")}
        </Button>
      </div>
      {confirm && (
        <ConfirmDialog
          title={t(confirm === "revoke" ? "runners.revokeTitle" : "runners.disableTitle", { name: r.hostname })}
          text={t(confirm === "revoke" ? "runners.revokeText" : "runners.disableText")}
          confirmLabel={t(confirm === "revoke" ? "runners.revoke" : "runners.disable")}
          cancelLabel={t("users.cancel")}
          busy={action.isPending}
          onConfirm={() => void run({ kind: confirm }, confirm === "revoke" ? "revoked" : "disabled")}
          onCancel={() => setConfirm(null)}
        />
      )}
    </Card>
  );
}
