import { useEffect, useState, useSyncExternalStore } from "react";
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
import { useCappedWait } from "../../ui/useCappedWait";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useIntegrations } from "../integrations/queries";
import { MissingRunnerRight } from "../integrations/RunnerRight";
import { useRunners } from "../runners/queries";
import { useNodeBudget } from "../servers/api";
import { useDockerModes, useRepositories } from "./api";
import { deployIssues, initialDeploy, parseLabels, planFit, toDeployRequest, type DeployField, type DeployForm as Form, type DeployIssue, type LabelError } from "./deploy";
import { BlockedAccounts, DeployForm, usableRepositories, type Extra, type Setter } from "./DeployForm";
import { DeployProgress } from "./DeployProgress";
import { useDeployStore, type Confirm, type DeployStore } from "./deployStore";
import { ResourceSummary } from "./ResourceSummary";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { useDeployStart } from "./useDeployStart";
import "./ghRunners.css";

// KIN-220 (KIN-A-30 §14.4), one form since KIN-588: the decisions on the left, the review of what will happen beside
// them (above the button on a phone), and after the start the progress of each runner on the same page.

const FIELD_ORDER: DeployField[] = ["server", "repository", "count", "cpu", "memory", "labels", "mode", "trusted", "swap", "priority", "drain"];

/** The fields folded under Advanced settings (the runner's own schedule is there too). */
const ADVANCED_FIELDS: DeployField[] = ["labels", "mode", "trusted", "swap", "priority", "drain"];

/** The message of a field's error: labels say what is wrong, the others one text each. */
function fieldError(t: TFunction, f: DeployField, code: DeployIssue): string {
  if (f === "labels") return t(`ghDeploy.err_labels_${code as LabelError}`);
  return t(`ghDeploy.err_${f as Exclude<DeployField, "mode" | "labels">}`);
}

export function DeployPage() {
  const { t } = useTranslation();
  const store = useDeployStore();
  const { deployed } = useSyncExternalStore(store.subscribe, store.get);
  useEffect(() => {
    if (deployed) store.markSeen();
  }, [store, deployed]);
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
            <Compose machines={machines} store={store} />
          )}
        </>
      )}
    </div>
  );
}

function Compose({ machines, store }: { machines: Runner[]; store: DeployStore }) {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const server = params.get("server") ?? "";
  const kept = store.draft();
  const [form, setForm] = useState<Form>(() => {
    const was = kept?.form ?? initialDeploy();
    return server && server !== kept?.server ? { ...was, nodeId: server, trusted: false } : was;
  });
  const [extra, setExtra] = useState<Extra>(() => kept?.extra ?? { scheduleOn: false, schedule: { timezone: browserTimezone(), windows: [newWindow()] } });
  const [advancedOpen, setAdvancedOpen] = useState(kept?.advancedOpen ?? false);
  const [schedTried, setSchedTried] = useState(false);
  const fe = useFieldErrors(FIELD_ORDER);
  const { running, ask, refused, unsure } = useSyncExternalStore(store.subscribe, store.get);

  useEffect(() => {
    // Not after the start cleared it.
    if (!store.get().deployed) store.keep({ form, extra, advancedOpen, server });
  }, [store, form, extra, advancedOpen, server]);

  const set: Setter = (k, v) => {
    // Trust is given to one repository on one machine (KIN-588).
    setForm((f) => ({ ...f, [k]: v, ...((k === "nodeId" || k === "repositoryId") && f[k] !== v ? { trusted: false } : {}) }));
    const field: Partial<Record<keyof Form, DeployField>> = { nodeId: "server", repositoryId: "repository", dockerMode: "mode", drainMinutes: "drain" };
    fe.clear(field[k] ?? (k as DeployField));
    if (k === "dockerMode" || k === "trusted") fe.clear("trusted");
  };

  const repos = useRepositories("");
  const budget = useNodeBudget(form.nodeId);
  const integrations = useIntegrations();
  const modes = useDockerModes(form.nodeId);
  const machine = machines.find((r) => r.id === form.nodeId);
  const repository = usableRepositories(repos.data?.repositories).find((r) => r.id === form.repositoryId && !r.blocked);
  const req = toDeployRequest(form);
  const { run, check } = useDeployStart(store);
  const busy = !!running;
  // KIN-631: the note about refused accounts and what already runs on the machine can stand above the sliders and the button: the form
  // comes with them, so nothing is pushed away from under the pointer.
  const reading = useCappedWait(useFirstLoad(repos, budget, integrations));

  // A refusal that belongs to a field is shown there, also one that arrived while the page was left.
  const { show } = fe;
  const [opened, setOpened] = useState<typeof refused>();
  if (refused !== opened) {
    setOpened(refused);
    if (refused?.field && ADVANCED_FIELDS.includes(refused.field)) setAdvancedOpen(true);
  }
  useEffect(() => {
    if (!refused || reading) return; // no field to focus before the form is there
    store.markSeen();
    if (refused.field) show({ [refused.field]: refused.message(t) });
  }, [store, refused, reading, show, t]);

  // KIN-221: a host-socket deploy is confirmed with a step-up, and the grant is used up by the request it confirms.
  // Confirmations the page can foresee are asked first, so a refusal for them does not cost a second step-up.
  function start(confirm: Confirm) {
    const askFirst = (kind: "oversubscribed" | "critical_apps") => store.set({ ask: { kind, confirmed: confirm } });
    if (form.dockerMode === "host-socket") {
      if (modes.data?.protected && !confirm.criticalApps) return askFirst("critical_apps");
      if (budget.data && planFit(budget.data, req.count, req.cpuMillis, req.memoryBytes).over && !confirm.oversubscription) return askFirst("oversubscribed");
    }
    run(toDeployRequest(form, confirm), extra.scheduleOn ? extra.schedule : null);
  }

  function submit() {
    // A repository that turned public or out of reach is no longer a choice.
    const all = deployIssues({ ...form, repositoryId: repository?.id ?? null });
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
  if (reading) return <Skeleton lines={4} />;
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
        schedule: extra.scheduleOn ? extra.schedule : undefined,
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
            <FormAlert message={refused && !refused.field ? refused.message(t) : undefined} />
            <Button type="submit" variant="primary" loading={busy} loadingText={t("ghDeploy.deploying")} disabled={checking}>
              {t("ghDeploy.deploy", { count: req.count })}
            </Button>
          </>
        )}
        <BlockedAccounts whenChoice />
      </div>
      {ask && (
        <ConfirmDialog
          title={t(`ghDeploy.confirm_${ask.kind}_title`)}
          text={t(`ghDeploy.confirm_${ask.kind}_text`)}
          confirmLabel={t(`ghDeploy.confirm_${ask.kind}_action`)}
          cancelLabel={t("ghRunners.cancel")}
          busy={busy}
          onCancel={() => store.set({})}
          onConfirm={() => {
            const c = { ...ask.confirmed, ...(ask.kind === "oversubscribed" ? { oversubscription: true } : { criticalApps: true }) };
            store.set({});
            start(c);
          }}
        />
      )}
    </form>
  );
}
