import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Link, useSearchParams } from "react-router";
import type { Runner } from "../../api/types";
import { Button, buttonClass } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { useFieldErrors } from "../../ui/form";
import { PageHeader } from "../../ui/PageHeader";
import { Skeleton } from "../../ui/Skeleton";
import { useIntegrations } from "../integrations/queries";
import { MissingRunnerRight } from "../integrations/RunnerRight";
import { useRunners } from "../runners/queries";
import { useNodeBudget } from "../servers/api";
import { useDockerModes, useRepositories } from "./api";
import { deployIssues, initialDeploy, parseLabels, planFit, toDeployRequest, type DeployField, type DeployForm as Form, type DeployIssue, type LabelError } from "./deploy";
import { DeployForm, usableRepositories, type Extra, type Setter } from "./DeployForm";
import { DeployProgress, type Deployed } from "./DeployProgress";
import { ResourceSummary } from "./ResourceSummary";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { useDeployStart, type Confirm, type Unsure } from "./useDeployStart";
import "./ghRunners.css";

// KIN-220 (KIN-A-30 §14.4), one form since KIN-588: the decisions on the left, the review of what will happen beside
// them (above the button on a phone), and after the start the progress of each runner on the same page.

const FIELD_ORDER: DeployField[] = ["server", "repository", "count", "cpu", "memory", "labels", "trusted", "swap", "priority", "drain"];

/** The fields folded under Advanced settings (the runner's own schedule is there too). */
const ADVANCED_FIELDS: DeployField[] = ["labels", "trusted", "swap", "priority", "drain"];

interface Draft {
  form: Form;
  extra: Extra;
  advancedOpen: boolean;
  unsure?: Unsure;
  /** The ?server= the form was filled from: a link naming another machine wins over what is kept. */
  server: string;
}

/** What was typed and not yet started: following a link away and coming back finds it (KIN-588). Memory only. */
const drafts = new WeakMap<QueryClient, Draft>();

/** The message of a field's error: labels say what is wrong, the others one text each. */
function fieldError(t: TFunction, f: DeployField, code: DeployIssue): string {
  if (f === "labels") return t(`ghDeploy.err_labels_${code as LabelError}`);
  return t(`ghDeploy.err_${f}`);
}

export function DeployPage() {
  const { t } = useTranslation();
  const [deployed, setDeployed] = useState<Deployed>();
  useIntegrations(); // read early: the notice about the App's permission must not push the form down later
  const nodes = useRunners();
  const failed = useLoadFailed(nodes);
  // The servers a runner can be deployed on: approved and not revoked.
  const machines = nodes.data?.filter((r) => r.status === "approved");
  return (
    <div className="gh-deploy-page">
      <PageHeader back={{ to: "/github-runners", label: t("ghRunners.back") }} title={t("ghDeploy.title")} />
      {deployed ? (
        <DeployProgress {...deployed} />
      ) : (
        <>
          <p className="muted">{t("ghDeploy.intro")}</p>
          <MissingRunnerRight />
          {nodes.isPending ? (
            <Skeleton lines={4} />
          ) : failed || !machines ? (
            <ErrorState message={errorMessage(t, nodes.error)} onRetry={() => void nodes.refetch()} />
          ) : machines.length === 0 ? (
            <EmptyState title={t("ghDeploy.noServers")} level={2}>
              <p className="muted">{t("ghDeploy.noServersHint")}</p>
              <Link className={buttonClass("primary")} to="/machines/add">
                {t("ghDeploy.addServer")}
              </Link>
            </EmptyState>
          ) : (
            <Compose machines={machines} onDeployed={setDeployed} />
          )}
        </>
      )}
    </div>
  );
}

function Compose({ machines, onDeployed }: { machines: Runner[]; onDeployed: (d: Deployed) => void }) {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const qc = useQueryClient();
  const server = params.get("server") ?? "";
  const kept = drafts.get(qc);
  const [form, setForm] = useState<Form>(() => {
    const was = kept?.form ?? initialDeploy();
    return server && server !== kept?.server ? { ...was, nodeId: server } : was;
  });
  const [extra, setExtra] = useState<Extra>(() => kept?.extra ?? { scheduleOn: false, schedule: { timezone: browserTimezone(), windows: [newWindow()] } });
  const [advancedOpen, setAdvancedOpen] = useState(kept?.advancedOpen ?? false);
  const [unsure, setUnsure] = useState(kept?.unsure);
  const [schedTried, setSchedTried] = useState(false);
  const fe = useFieldErrors(FIELD_ORDER);

  useEffect(() => {
    drafts.set(qc, { form, extra, advancedOpen, unsure, server });
  }, [qc, form, extra, advancedOpen, unsure, server]);

  const set: Setter = (k, v) => {
    setForm((f) => ({ ...f, [k]: v }));
    if (fe.errors[k as DeployField]) fe.clear(k as DeployField);
    if (k === "dockerMode" || k === "trusted") fe.clear("trusted");
  };

  const repos = useRepositories("");
  const budget = useNodeBudget(form.nodeId);
  const modes = useDockerModes(form.nodeId);
  const machine = machines.find((r) => r.id === form.nodeId);
  const repository = usableRepositories(repos.data).find((r) => r.id === form.repositoryId);
  const req = toDeployRequest(form);
  const { run, check, ask, askFirst, closeAsk, error, busy } = useDeployStart({
    unsure,
    setUnsure,
    onDeployed: (d) => {
      drafts.delete(qc);
      onDeployed(d);
    },
  });
  const [confirmed, setConfirmed] = useState<Confirm>({ oversubscription: false, criticalApps: false });

  // KIN-221: a host-socket deploy is confirmed with a step-up, and the grant is used up by the request it confirms.
  // Confirmations the page can foresee are asked first, so a refusal for them does not cost a second step-up.
  function start(confirm: Confirm) {
    setConfirmed(confirm);
    if (form.dockerMode === "host-socket") {
      if (modes.data?.protected && !confirm.criticalApps) return askFirst("critical_apps");
      if (budget.data && planFit(budget.data, req.count, req.cpuMillis, req.memoryBytes).over && !confirm.oversubscription) return askFirst("oversubscribed");
    }
    run(toDeployRequest(form, confirm), extra.scheduleOn ? extra.schedule : null);
  }

  function submit() {
    const all = deployIssues(form);
    const mine = Object.fromEntries(FIELD_ORDER.filter((f) => all[f]).map((f) => [f, fieldError(t, f, all[f]!)]));
    const schedBad = extra.scheduleOn && scheduleIssues(extra.schedule).some((i) => i.level === "error");
    if (Object.keys(mine).length || schedBad) {
      setSchedTried(true);
      // Each refused attempt opens what hides the reason, also when it was shut since the last one.
      if (schedBad || ADVANCED_FIELDS.some((f) => mine[f])) setAdvancedOpen(true);
      fe.show(mine);
      return;
    }
    start({ oversubscription: false, criticalApps: false });
  }

  // A host-socket deploy waits for what start() needs to ask its confirmations before the step-up.
  const checking = form.dockerMode === "host-socket" && !!form.nodeId && (modes.isPending || budget.isPending);
  return (
    <form
      className="gh-deploy"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        if (!unsure && !checking) submit();
      }}
    >
      <DeployForm form={form} set={set} errors={fe.errors} register={fe.register} machines={machines} extra={extra} setExtra={setExtra}
        schedTried={schedTried} advancedOpen={advancedOpen} onAdvancedOpen={setAdvancedOpen} />
      <ResourceSummary plan={{
        nodeId: form.nodeId,
        machine: machine?.hostname,
        online: machine?.availability === "online",
        repository: repository?.fullName,
        count: req.count,
        cpuMillis: req.cpuMillis,
        memoryBytes: req.memoryBytes,
        labels: parseLabels(form.labels).labels,
        dockerMode: form.dockerMode,
      }} />
      <div className="gh-deploy-actions">
        {unsure ? (
          <>
            <p className="warning" role="alert">{t("ghDeploy.lostUnknown")}</p>
            <Button variant="primary" loading={busy} onClick={check}>
              {t("ghDeploy.lostCheck")}
            </Button>
          </>
        ) : (
          <>
            <FormAlert message={error} />
            <Button type="submit" variant="primary" loading={busy} loadingText={t("ghDeploy.deploying")} disabled={checking}>
              {t("ghDeploy.deploy", { count: req.count })}
            </Button>
          </>
        )}
      </div>
      {ask && (
        <ConfirmDialog
          title={t(`ghDeploy.confirm_${ask}_title`)}
          text={t(`ghDeploy.confirm_${ask}_text`)}
          confirmLabel={t(`ghDeploy.confirm_${ask}_action`)}
          cancelLabel={t("ghRunners.cancel")}
          busy={busy}
          onCancel={closeAsk}
          onConfirm={() => {
            const c = { ...confirmed, ...(ask === "oversubscribed" ? { oversubscription: true } : { criticalApps: true }) };
            closeAsk();
            start(c);
          }}
        />
      )}
    </form>
  );
}
