import { useDeferredValue, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { api, isApiError } from "../../api/client";
import type { DockerMode, DockerModes, GHRunner, Runner, Schedule } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { CopyButton } from "../../ui/CopyButton";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { ciQueuedIcon, errorIcon, ghRunnersIcon, successIcon } from "../../ui/icons";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { SelectField, TextField } from "../../ui/Field";
import { useFieldErrors } from "../../ui/form";
import { Intro } from "../../ui/Intro";
import { DURATION } from "../../ui/motion/motion";
import { useEnterMotion } from "../../ui/motion/useEnterMotion";
import { Skeleton } from "../../ui/Skeleton";
import { Slider } from "../../ui/Slider";
import { useIntegrations } from "../integrations/queries";
import { MissingRunnerRight } from "../integrations/RunnerRight";
import { useRunners } from "../runners/queries";
import { useNodeBudget, useNodeMetrics, useNodePolicy } from "../servers/api";
import { AllocationCard, UsageCard } from "../servers/nodeCards";
import { useDeploy, useDockerModes, useGHRunners, useRefreshRepositories, useRepositories } from "./api";
import { deployIssues, initialDeploy, MAX_COUNT, parseLabels, planFit, toDeployRequest, type DeployField, type DeployForm, type DeployIssue, type LabelError } from "./deploy";
import { formatGib, LIMITS, toCores, toGib } from "./limits";
import { cores, ONLINE_STATES } from "./model";
import { opErrorMessage, ReasonLabel, StateBadge } from "./parts";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { ResourceSliders, useNodeRoom, type Field } from "./RunnerSettings";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";
import { numberFormat } from "../../ui/intl";
import { StepPanel, Steps } from "../../ui/Wizard";
import { Disclosure } from "../../ui/Disclosure";
import { NotApplied } from "../../ui/NotApplied";
import { pauses, triggers } from "./policy";
import "./ghRunners.css";

// KIN-220 (KIN-A-30 §14.4): the deploy wizard. The spec's eleven steps are grouped into five screens: 1 server (pick
// or add, its size, load, allocation and budget), 2 repository, 3 runners (count, CPU, memory; labels, auto management
// and the rest under Advanced settings), 4 plan and confirm, 5 deploy progress with the registration/readiness check.

const STEPS = ["server", "repository", "runners", "review", "progress"] as const;
type Step = (typeof STEPS)[number];

const STEP_FIELDS: Record<Exclude<Step, "review" | "progress">, DeployField[]> = {
  server: ["server"],
  repository: ["repository"],
  runners: ["count", "cpu", "memory", "labels", "trusted", "swap", "priority", "drain"],
};
const FIELD_ORDER: DeployField[] = ["server", "repository", "count", "cpu", "memory", "labels", "trusted", "swap", "priority", "drain"];

/** The fields folded under Advanced settings (the runner's own schedule is there too). */
const ADVANCED_FIELDS: DeployField[] = ["labels", "trusted", "swap", "priority", "drain"];

/** Repositories listed per page of the picker. */
export const REPO_PAGE = 8;

/** A wizard state beyond the form: the runner's own schedule (Advanced). */
interface Extra {
  scheduleOn: boolean;
  schedule: Schedule;
}

export function DeployPage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const [form, setForm] = useState<DeployForm>(() => ({ ...initialDeploy(), nodeId: params.get("server") ?? "" }));
  const [extra, setExtra] = useState<Extra>(() => ({ scheduleOn: false, schedule: { timezone: browserTimezone(), windows: [newWindow()] } }));
  const [step, setStep] = useState<Step>("server");
  const [moved, setMoved] = useState(false);
  const [deployed, setDeployed] = useState<{ ids: string[]; at: number; scheduleFailed: number } | null>(null);
  const fe = useFieldErrors(FIELD_ORDER);
  const [schedTried, setSchedTried] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const set = <K extends keyof DeployForm>(k: K, v: DeployForm[K]) => {
    setForm((f) => ({ ...f, [k]: v }));
    if (fe.errors[k as DeployField]) fe.clear(k as DeployField);
    if (k === "dockerMode" || k === "trusted") fe.clear("trusted");
  };

  const go = (s: Step) => {
    setStep(s);
    setMoved(true);
  };
  function next() {
    if (step === "review" || step === "progress") return;
    const all = deployIssues(form);
    const mine = Object.fromEntries(STEP_FIELDS[step].filter((f) => all[f]).map((f) => [f, fieldError(t, f, all[f]!)]));
    const schedBad = step === "runners" && extra.scheduleOn && scheduleIssues(extra.schedule).some((i) => i.level === "error");
    if (Object.keys(mine).length || schedBad) {
      setSchedTried(true);
      // Each refused attempt opens what hides the reason, also when it was shut since the last one.
      if (schedBad || ADVANCED_FIELDS.some((f) => mine[f])) setAdvancedOpen(true);
      fe.show(mine);
      return;
    }
    go(STEPS[STEPS.indexOf(step) + 1]!);
  }
  const panel = useRef<HTMLDivElement>(null);
  const at = (x: string | undefined) => STEPS.indexOf(x as Step);
  useEnterMotion(panel, step, (from) => ({ opacity: 0, transform: `translateX(${at(step) < at(from) ? -8 : 8}px)` }), DURATION.fast);
  useIntegrations(); // read before the repository step, whose notice about the App's permission must not push it down
  const machines = useRunners();
  const noMachine = !!machines.data && usable(machines.data).length === 0; // its empty state has the one thing to do
  const back = () => go(STEPS[Math.max(0, STEPS.indexOf(step) - 1)]!);

  return (
    <>
      <PageHeader back={{ to: "/github-runners", label: t("ghRunners.back") }} title={t("ghDeploy.title")} />
      <Intro text={t("ghDeploy.intro")} more={t("ghDeploy.introMore")} />
      <StepList current={step} />
      <div ref={panel}>
        {step === "server" && (
          <StepPanel title={t("ghDeploy.step_server")} focus={moved} footer={!noMachine && <Nav onNext={next} />}>
            <ServerStep form={form} set={set} error={fe.errors.server} register={fe.register("server")} />
          </StepPanel>
        )}
        {step === "repository" && (
          <StepPanel title={t("ghDeploy.step_repository")} focus={moved} footer={<Nav onBack={back} onNext={next} />}>
            <RepositoryStep form={form} set={set} error={fe.errors.repository} register={fe.register("repository")} />
          </StepPanel>
        )}
        {step === "runners" && (
          <StepPanel title={t("ghDeploy.step_runners")} focus={moved} footer={<Nav onBack={back} onNext={next} />}>
            <RunnersStep form={form} set={set} errors={fe.errors} register={fe.register} extra={extra} setExtra={setExtra} schedTried={schedTried}
              advancedOpen={advancedOpen} onAdvancedOpen={setAdvancedOpen} />
          </StepPanel>
        )}
        {step === "review" && (
          <StepPanel title={t("ghDeploy.step_review")} focus={moved}>
            <ReviewStep
              form={form}
              extra={extra}
              onBack={back}
              onEdit={(s) => go(s)}
              onDeployed={(ids, scheduleFailed) => {
                setDeployed({ ids, at: Date.now(), scheduleFailed });
                go("progress");
              }}
            />
          </StepPanel>
        )}
        {step === "progress" && deployed && (
          <StepPanel title={t("ghDeploy.step_progress")} focus={moved}>
            <ProgressStep ids={deployed.ids} since={deployed.at} scheduleFailed={deployed.scheduleFailed} labels={parseLabels(form.labels).labels} />
          </StepPanel>
        )}
      </div>
    </>
  );
}

function StepList({ current }: { current: Step }) {
  const { t } = useTranslation();
  return <Steps label={t("ghDeploy.stepsLabel")} doneText={t("ghDeploy.stepDone")} current={current} steps={STEPS.map((id) => ({ id, label: t(`ghDeploy.step_${id}`) }))} />;
}

function Nav({ onBack, onNext }: { onBack?: () => void; onNext: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="form-actions">
      <Button variant="primary" onClick={onNext}>
        {t("ghDeploy.next")}
      </Button>
      {onBack && <Button onClick={onBack}>{t("ghDeploy.back")}</Button>}
    </div>
  );
}

/** The message of a field's error: labels say what is wrong, the others one text each. */
function fieldError(t: TFunction, f: DeployField, code: DeployIssue): string {
  if (f === "labels") return t(`ghDeploy.err_labels_${code as LabelError}`);
  return t(`ghDeploy.err_${f}`);
}

type Setter = <K extends keyof DeployForm>(k: K, v: DeployForm[K]) => void;

/** The servers a runner can be deployed on: approved and not revoked. */
const usable = (rs: Runner[]) => rs.filter((r) => r.status === "approved");

function ServerStep({ form, set, error, register }: { form: DeployForm; set: Setter; error?: string; register: (el: HTMLElement | null) => void }) {
  const { t } = useTranslation();
  const nodes = useRunners();
  const failed = useLoadFailed(nodes);
  if (nodes.isPending) return <Skeleton lines={3} />;
  if (failed || !nodes.data) return <ErrorState message={errorMessage(t, nodes.error)} onRetry={() => void nodes.refetch()} />;
  const list = usable(nodes.data);
  if (list.length === 0) {
    return (
      <EmptyState title={t("ghDeploy.noServers")} level={3}>
        <p className="muted">{t("ghDeploy.noServersHint")}</p>
        <Link className={buttonClass("primary")} to="/machines/add">
          {t("ghDeploy.addServer")}
        </Link>
      </EmptyState>
    );
  }
  const chosen = list.find((r) => r.id === form.nodeId);
  return (
    <>
      <SelectField label={t("ghDeploy.server")} hint={t("ghDeploy.serverHint")} error={error} ref={register} value={form.nodeId} onChange={(e) => set("nodeId", e.target.value)}>
        <option value="">{t("ghDeploy.chooseServer")}</option>
        {list.map((r) => (
          <option key={r.id} value={r.id}>
            {r.hostname}
            {r.availability === "online" ? "" : ` — ${t("ghDeploy.notOnline")}`}
          </option>
        ))}
      </SelectField>
      <p className="gh-or">
        {t("ghDeploy.orAdd")} <Link className="tap-link" to="/machines/add">{t("ghDeploy.addServer")}</Link>
      </p>
      {chosen && <ServerFacts key={chosen.id} server={chosen} />}
    </>
  );
}

/**
 * What is free on the server in one line (KIN-276), with the way to its budget; the rest opens on demand: size, live load
 * (third-party and Kindevai use), allocated limits vs actual use, protected and available budget.
 */
function ServerFacts({ server }: { server: Runner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const metrics = useNodeMetrics(server.id);
  const policy = useNodePolicy(server.id);
  const budget = useNodeBudget(server.id);
  const hw = metrics.data?.hardware;
  const n = (v: number) => numberFormat(lng, { maximumFractionDigits: 2 }).format(v);
  const b = policy.data?.budget;
  const protectedText = () => {
    if (!b || (b.cpuMillis === 0 && b.memoryBytes === 0)) return t("ghDeploy.protectedNone");
    const cpu = hw && b.cpuMillis > 0 ? n(Math.max(0, hw.threads - b.cpuMillis / 1000)) : "—";
    const mem = hw && b.memoryBytes > 0 ? formatGib(Math.max(0, hw.memoryBytes - b.memoryBytes), lng, t("ghPolicy.unitShort_gib")) : "—";
    return t("ghPolicy.cpuMemory", { cpu, memory: mem });
  };
  const bd = useShownData(budget);
  const budgetFailed = !bd && budget.isError;
  const limited = !!bd && (bd.capacity.cpuMillis > 0 || bd.capacity.memoryBytes > 0);
  const free =
    bd && limited
      ? t("ghPolicy.cpuMemory", {
          cpu: bd.capacity.cpuMillis > 0 ? n(Math.max(0, bd.available.cpuMillis) / 1000) : "—",
          memory: bd.capacity.memoryBytes > 0 ? formatGib(Math.max(0, bd.available.memoryBytes), lng, t("ghPolicy.unitShort_gib")) : "—",
        })
      : t("ghPolicy.noLimit");
  return (
    <div className="gh-server">
      {/* The details below stay mounted: their card reads the budget too, and mounting it again after an error would ask again. */}
      {budget.isPending ? (
        <Skeleton lines={1} />
      ) : budgetFailed ? (
        <ErrorState message={errorMessage(t, budget.error)} onRetry={() => void budget.refetch()} />
      ) : (
        <p className="gh-free">
          <strong>{limited ? t("ghDeploy.free", { size: free }) : t("ghDeploy.freeUnlimited")}</strong>
        </p>
      )}
      <Link className="tap-link" to={`/machines/${encodeURIComponent(server.id)}/policy`}>
        {t("ghDeploy.editBudget")}
      </Link>
      <Disclosure className="gh-server-more" title={t("ghDeploy.serverMore")}>
        <div className="gh-server-facts">
          <Card title={t("ghDeploy.budgetTitle")} headingLevel={3}>
            {policy.isPending || budget.isPending ? (
              <Skeleton lines={3} />
            ) : (
              <DescriptionList
                className="gh-facts"
                items={[
                  { key: "size", label: t("ghPolicy.serverSize"), value: hw ? t("ghPolicy.cpuMemory", { cpu: n(hw.threads), memory: formatGib(hw.memoryBytes, lng, t("ghPolicy.unitShort_gib")) }) : "—" },
                  {
                    key: "ci",
                    label: t("ghDeploy.ciBudget"),
                    value: b && (b.cpuMillis > 0 || b.memoryBytes > 0)
                      ? t("ghPolicy.cpuMemory", { cpu: b.cpuMillis > 0 ? n(b.cpuMillis / 1000) : "—", memory: b.memoryBytes > 0 ? formatGib(b.memoryBytes, lng, t("ghPolicy.unitShort_gib")) : "—" })
                      : t("ghDeploy.ciBudgetNone"),
                  },
                  { key: "protected", label: t("ghPolicy.protected"), value: protectedText() },
                  {
                    key: "available",
                    label: t("ghPolicy.available"),
                    value: bd ? free : "—",
                  },
                ]}
              />
            )}
          </Card>
          <UsageCard q={metrics} headingLevel={3} />
          <AllocationCard id={server.id} metrics={metrics.data} headingLevel={3} />
        </div>
      </Disclosure>
    </div>
  );
}

function RepositoryStep({ form, set, error, register }: { form: DeployForm; set: Setter; error?: string; register: (el: HTMLElement | null) => void }) {
  const { t } = useTranslation();
  const [query, setQuery] = useState("");
  const deferred = useDeferredValue(query.trim());
  // Paging restarts with every new search: the count belongs to the query it was raised for.
  const [paging, setPaging] = useState({ query: "", shown: REPO_PAGE });
  const repos = useRepositories(deferred);
  const reposFailed = useLoadFailed(repos);
  const refresh = useRefreshRepositories();
  const [refreshed, setRefreshed] = useState(false);
  const all = repos.data;
  const usableRepos = useMemo(() => (all ?? []).filter((r) => r.private && !r.archived), [all]);
  const hidden = (all?.length ?? 0) - usableRepos.length;
  const shown = paging.query === deferred ? paging.shown : REPO_PAGE;
  const page = usableRepos.slice(0, shown);
  const sync = (
    <Button
      size="sm"
      loading={refresh.isPending}
      loadingText={t("ghDeploy.syncing")}
      onClick={() => void refresh.mutateAsync().then(() => setRefreshed(true), () => undefined)}
    >
      {t("ghDeploy.sync")}
    </Button>
  );
  return (
    <>
      <MissingRunnerRight />
      <TextField label={t("ghDeploy.searchRepo")} type="search" value={query} autoComplete="off" onChange={(e) => setQuery(e.target.value)} />
      {refreshed && <output className="muted small gh-block">{t("ghDeploy.syncQueued")}</output>}
      {refresh.isError && <FormAlert message={opErrorMessage(t, refresh.error)} />}
      <NotApplied q={repos} />
      {repos.isPending ? (
        <Skeleton lines={4} />
      ) : reposFailed ? (
        <ErrorState message={errorMessage(t, repos.error)} onRetry={() => void repos.refetch()} />
      ) : repos.notApplied && usableRepos.length === 0 ? (
        sync // nothing is said about matches of a search that was not made
      ) : all && all.length === 0 && !deferred ? (
        <div className="warning gh-no-repos">
          <p>
            <strong>{t("ghDeploy.noRepos")}</strong>
          </p>
          <p>{t("ghDeploy.noReposPermission")}</p>
          <p>
            <Link to="/integrations">{t("ghDeploy.openGitHubSettings")}</Link>
          </p>
          {sync}
        </div>
      ) : usableRepos.length === 0 ? (
        <>
          <p className="muted">{deferred ? t("ghDeploy.noRepoMatch") : t("ghDeploy.noPrivateRepos")}</p>
          {sync}
        </>
      ) : (
        <RadioGroup legend={t("ghDeploy.repository")} error={error} name="repo" value={form.repositoryId === null ? undefined : String(form.repositoryId)}
          onValueChange={(v) => set("repositoryId", page.find((r) => String(r.id) === v)!.id)}>
          <ul className="plain-list gh-repos">
            {page.map((r, i) => (
              <li key={r.id}>
                <Radio className="gh-repo" value={String(r.id)} ref={i === 0 ? register : undefined}>
                  <Name>{r.fullName}</Name>
                  <Badge>{t("ghDeploy.private")}</Badge>
                </Radio>
              </li>
            ))}
          </ul>
          <p className="muted small" aria-live="polite">
            {t("ghDeploy.reposShown", { count: page.length, total: usableRepos.length })}
          </p>
          <div className="form-actions">
            {shown < usableRepos.length && (
              <Button size="sm" onClick={() => setPaging({ query: deferred, shown: shown + REPO_PAGE })}>
                {t("ghDeploy.moreRepos")}
              </Button>
            )}
            {sync}
          </div>
        </RadioGroup>
      )}
      {hidden > 0 && <p className="muted small">{t("ghDeploy.publicHidden", { count: hidden })}</p>}
      <p className="muted small">{t("ghDeploy.repoPermissionHint")}</p>
    </>
  );
}

const MODES: DockerMode[] = ["dind", "isolated", "host-socket"];
const RISK = { dind: "dind_privileged", isolated: "isolated_no_docker", "host-socket": "host_socket_root" } as const;
const MODE_KEY = { dind: "mode_dind", isolated: "mode_isolated", "host-socket": "mode_host_socket" } as const;

const MAIN: Field[] = ["cpu", "memory"];
const ADVANCED: Field[] = ["swap", "priority", "drain"];

/** The form's numbers for the sliders (KIN-409), in the server's units; a value the form cannot read is the default. */
function sliderValues(f: DeployForm) {
  const req = toDeployRequest(f);
  return {
    count: req.count,
    cpu: req.cpuMillis || LIMITS.runner.defaultCpuMillis,
    memory: req.memoryBytes || LIMITS.runner.defaultMemoryBytes,
    swap: req.swapBytes,
    priority: req.priority,
    drain: req.drainTimeoutSec,
  };
}

function RunnersStep({
  form,
  set,
  errors,
  register,
  extra,
  setExtra,
  schedTried,
  advancedOpen,
  onAdvancedOpen,
}: {
  form: DeployForm;
  set: Setter;
  errors: Partial<Record<DeployField, string>>;
  register: (f: DeployField) => (el: HTMLElement | null) => void;
  extra: Extra;
  setExtra: (e: Extra) => void;
  schedTried: boolean;
  advancedOpen: boolean;
  onAdvancedOpen: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const modes = useDockerModes(form.nodeId);
  const policy = useNodePolicy(form.nodeId);
  const p = policy.data?.policy;
  const room = useNodeRoom(form.nodeId);
  const values = sliderValues(form);
  const sliders = {
    values,
    room,
    count: values.count,
    others: room.budget?.allocated,
    errors,
    register,
    text: (f: Field) => ({ label: t(`ghDeploy.${f}`), hint: t(`ghDeploy.${f}Hint`) }),
    onChange: (f: Field, v: number) => {
      if (f === "cpu") set("cpu", String(toCores(v)));
      else if (f === "memory" || f === "swap") set(f, String(toGib(v)));
      else if (f === "priority") set("priority", String(v));
      else set("drainMinutes", String(v / 60));
    },
  };
  return (
    <>
      <div className="item" ref={(el) => register("count")(el?.querySelector<HTMLElement>('input[type="range"]') ?? null)}>
        <Slider
          label={t("ghDeploy.count")}
          min={LIMITS.runner.deployCountMin}
          max={MAX_COUNT}
          value={values.count}
          defaultValue={1}
          onChange={(v) => set("count", String(v))}
          hint={room.budget ? t("ghDeploy.countOnNode", { count: room.budget.runners }) : undefined}
          error={errors.count}
        />
      </div>
      <ResourceSliders fields={MAIN} {...sliders} />
      <div className="gh-auto">
        <h3>{t("ghDeploy.autoTitle")}</h3>
        <p className="muted">
          {t(!p ? "ghDeploy.autoUnknown" : !pauses(p) ? "ghDeploy.autoOff" : !triggers(p) ? "ghDeploy.autoNoTrigger" : p.autoResume ? "ghDeploy.autoOn" : "ghDeploy.autoOnManualResume")}{" "}
          <Link to={`/machines/${encodeURIComponent(form.nodeId)}/policy`}>{t("ghDeploy.autoEdit")}</Link>
        </p>
      </div>
      <Disclosure variant="section" className="gh-advanced" title={t("ghDeploy.advanced")} headingLevel={3} open={advancedOpen} onOpenChange={onAdvancedOpen}>
        <div className="gh-advanced-body">
          <TextField
            ref={register("labels")}
            label={t("ghDeploy.labels")}
            hint={t("ghDeploy.labelsHint")}
            keepHint
            error={errors.labels}
            spellCheck={false}
            autoComplete="off"
            value={form.labels}
            onChange={(e) => set("labels", e.target.value)}
          />
          <DockerModeChoice form={form} set={set} modes={modes.data} error={errors.trusted} register={register("trusted")} />
          <ResourceSliders fields={ADVANCED} gauges={false} {...sliders} />
          <p className="muted small">{t("ghDeploy.restartPolicy")}</p>
          <RadioGroup legend={t("ghDeploy.scheduleLegend")} name="own-schedule" value={extra.scheduleOn ? "own" : "machine"}
            onValueChange={(v) => setExtra({ ...extra, scheduleOn: v === "own" })}>
            <Radio value="machine">
              {t("ghDeploy.scheduleServer")}
            </Radio>
            <Radio value="own">
              {t("ghDeploy.scheduleOwn")}
            </Radio>
          </RadioGroup>
          {extra.scheduleOn && (
            <>
              <ScheduleEditor
                value={extra.schedule}
                onChange={(s) => setExtra({ ...extra, schedule: s })}
                issues={scheduleIssues(extra.schedule)}
                showErrors={schedTried}
              />
              {scheduleIssues(extra.schedule).some((i) => i.code === "never") && <p className="warning">{t("ghSchedule.warn_never")}</p>}
              <ScheduleNotes />
            </>
          )}
        </div>
      </Disclosure>
    </>
  );
}

/** KIN-217: the Docker modes with their risk; host-socket needs the trusted opt-in (and step-up on deploy). */
function DockerModeChoice({
  form,
  set,
  modes,
  error,
  register,
}: {
  form: DeployForm;
  set: Setter;
  modes?: DockerModes;
  error?: string;
  register: (el: HTMLElement | null) => void;
}) {
  const { t } = useTranslation();
  const profile = (m: DockerMode) => modes?.modes.find((x) => x.mode === m);
  return (
    <RadioGroup legend={t("ghDeploy.dockerMode")} name="docker-mode" value={form.dockerMode} onValueChange={(m) => set("dockerMode", m)}>
      {MODES.map((m) => {
        const p = profile(m);
        const unavailable = p ? !p.available : false;
        return (
          <Radio key={m} className="gh-mode" value={m} disabled={unavailable} note={t(`ghRunners.risk_${RISK[m]}`)}>
            <strong>{t(`ghDeploy.${MODE_KEY[m]}`)}</strong>
            {p?.recommended && <Badge tone="success">{t("ghDeploy.recommended")}</Badge>}
            {unavailable && <Badge>{t("ghDeploy.modeUnavailable")}</Badge>}
          </Radio>
        );
      })}
      {form.dockerMode === "host-socket" && (
        <div className="warning gh-host-socket">
          <p>{t("ghDeploy.hostSocketWarning")}</p>
          {modes?.protected && <p>{t("ghDeploy.criticalAppsWarning")}</p>}
          <Checkbox ref={register} checked={form.trusted} error={error} onCheckedChange={(on) => set("trusted", on)}>
            {t("ghDeploy.trustedOptIn")}
          </Checkbox>
        </div>
      )}
    </RadioGroup>
  );
}

type Confirm = { oversubscription: boolean; criticalApps: boolean };

function ReviewStep({
  form,
  extra,
  onBack,
  onEdit,
  onDeployed,
}: {
  form: DeployForm;
  extra: Extra;
  onBack: () => void;
  onEdit: (s: Step) => void;
  onDeployed: (ids: string[], scheduleFailed: number) => void;
}) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const deploy = useDeploy();
  const nodes = useRunners();
  const repos = useRepositories("");
  const budget = useNodeBudget(form.nodeId);
  const modes = useDockerModes(form.nodeId);
  const [ask, setAsk] = useState<"oversubscribed" | "critical_apps" | null>(null);
  const [error, setError] = useState<string>();
  const [scheduling, setScheduling] = useState(false);
  const confirmed = useRef<Confirm>({ oversubscription: false, criticalApps: false });

  const server = nodes.data?.find((r) => r.id === form.nodeId);
  const repo = repos.data?.find((r) => r.id === form.repositoryId);
  const req = toDeployRequest(form);
  const fit = budget.data ? planFit(budget.data, req.count, req.cpuMillis, req.memoryBytes) : null;
  const n = (v: number) => numberFormat(lng, { maximumFractionDigits: 2 }).format(v);

  // KIN-221: a host-socket deploy is confirmed with a step-up, and the grant is used up by the request it confirms.
  // Confirmations the page can foresee are asked first, so a refusal for them does not cost a second step-up.
  function start(confirm: Confirm) {
    if (form.dockerMode === "host-socket") {
      confirmed.current = confirm;
      if (modes.data?.protected && !confirm.criticalApps) return setAsk("critical_apps");
      if (fit?.over && !confirm.oversubscription) return setAsk("oversubscribed");
    }
    void run(confirm);
  }

  async function run(confirm: Confirm) {
    setError(undefined);
    confirmed.current = confirm;
    try {
      const res = await deploy.mutateAsync(toDeployRequest(form, confirm));
      const ids = res.runners.map((r) => r.id);
      let failed = 0;
      if (extra.scheduleOn) {
        setScheduling(true);
        const out = await Promise.allSettled(ids.map((id) => api<GHRunner>("PUT", `/api/ghrunners/${encodeURIComponent(id)}/schedule`, { schedule: extra.schedule })));
        failed = out.filter((x) => x.status === "rejected").length;
        setScheduling(false);
      }
      onDeployed(ids, failed);
    } catch (e) {
      if (isApiError(e, "oversubscribed")) setAsk("oversubscribed");
      else if (isApiError(e, "critical_apps")) setAsk("critical_apps");
      else if (isApiError(e, "public_repository")) setError(t("ghDeploy.err_public_repository"));
      else if (isApiError(e, "node_full")) setError(t("ghDeploy.err_node_full"));
      else if (isApiError(e, "validation")) setError(t("ghDeploy.err_validation", { field: String(e.body?.field ?? "") }));
      else setError(opErrorMessage(t, e));
    }
  }

  const labels = parseLabels(form.labels).labels;
  const runsOn = `runs-on: [${labels.join(", ")}]`;
  const busy = deploy.isPending || scheduling;
  // A host-socket deploy waits for what start() needs to ask its confirmations before the step-up.
  const checking = form.dockerMode === "host-socket" && (modes.isPending || budget.isPending);
  return (
    <>
      <p className="muted">{t("ghDeploy.reviewIntro")}</p>
      <DescriptionList
        items={[
          { key: "server", label: t("ghDeploy.server"), value: <EditLink onEdit={() => onEdit("server")} label={t("ghDeploy.server")}><Name>{server?.hostname ?? form.nodeId}</Name></EditLink> },
          { key: "repo", label: t("ghDeploy.repository"), value: <EditLink onEdit={() => onEdit("repository")} label={t("ghDeploy.repository")}><Name>{repo?.fullName ?? String(form.repositoryId)}</Name></EditLink> },
          {
            key: "runners",
            label: t("ghDeploy.planRunners"),
            value: (
              <EditLink onEdit={() => onEdit("runners")} label={t("ghDeploy.planRunners")}>
                {t("ghDeploy.planEach", { count: req.count, cpu: cores(req.cpuMillis, lng), memory: formatGib(req.memoryBytes, lng, t("ghPolicy.unitShort_gib")) })}
              </EditLink>
            ),
          },
          { key: "total", label: t("ghDeploy.planTotal"), value: t("ghPolicy.cpuMemory", { cpu: n(req.count * req.cpuMillis / 1000), memory: formatGib(req.count * req.memoryBytes, lng, t("ghPolicy.unitShort_gib")) }) },
          {
            key: "left",
            label: t("ghDeploy.planLeft"),
            value: !fit ? "—" : !fit.limited ? t("ghPolicy.noLimit") : t("ghPolicy.cpuMemory", {
              cpu: fit.cpuLeft === null ? "—" : n(fit.cpuLeft / 1000),
              memory: fit.memoryLeft === null ? "—" : fit.memoryLeft < 0 ? `−${formatGib(-fit.memoryLeft, lng, t("ghPolicy.unitShort_gib"))}` : formatGib(fit.memoryLeft, lng, t("ghPolicy.unitShort_gib")),
            }),
          },
          { key: "labels", label: t("ghDeploy.labels"), value: labels.join(", ") },
          { key: "mode", label: t("ghDeploy.dockerMode"), value: t(`ghDeploy.${MODE_KEY[form.dockerMode]}`) },
          { key: "priority", label: t("ghDeploy.priority"), value: req.priority },
          { key: "schedule", label: t("ghDeploy.scheduleLegend"), value: extra.scheduleOn ? t("ghDeploy.scheduleOwnSummary", { count: extra.schedule.windows.length, tz: extra.schedule.timezone }) : t("ghDeploy.scheduleServer") },
        ]}
      />
      {fit?.over && <p className="warning">{t("ghDeploy.overWarning")}</p>}
      {form.dockerMode !== "dind" && <p className="warning">{t(`ghRunners.risk_${RISK[form.dockerMode]}`)}</p>}
      <div className="gh-snippet">
        <p className="muted small">{t("ghDeploy.workflowHint")}</p>
        <pre>
          <code>{runsOn}</code>
        </pre>
        <CopyButton text={runsOn} label={t("ghDeploy.copyRunsOn")} failedHint={t("ghDeploy.copyFailed")} />
      </div>
      <FormAlert message={error} />
      <div className="form-actions">
        <Button variant="primary" loading={busy} loadingText={t("ghDeploy.deploying")} disabled={checking} onClick={() => start({ oversubscription: false, criticalApps: false })}>
          {t("ghDeploy.deploy", { count: req.count })}
        </Button>
        <Button onClick={onBack} disabled={busy}>
          {t("ghDeploy.back")}
        </Button>
      </div>
      {ask && (
        <ConfirmDialog
          title={t(`ghDeploy.confirm_${ask}_title`)}
          text={t(`ghDeploy.confirm_${ask}_text`)}
          confirmLabel={t(`ghDeploy.confirm_${ask}_action`)}
          cancelLabel={t("ghRunners.cancel")}
          busy={busy}
          onCancel={() => setAsk(null)}
          onConfirm={() => {
            const c = { ...confirmed.current, ...(ask === "oversubscribed" ? { oversubscription: true } : { criticalApps: true }) };
            setAsk(null);
            start(c);
          }}
        />
      )}
    </>
  );
}

function EditLink({ children, onEdit, label }: { children: ReactNode; onEdit: () => void; label: string }) {
  const { t } = useTranslation();
  return (
    <span className="gh-edit">
      <span>{children}</span>
      <Button size="sm" variant="ghost" onClick={onEdit} aria-label={t("ghDeploy.change", { what: label })}>
        {t("ghDeploy.changeShort")}
      </Button>
    </span>
  );
}

/** How long readiness may take before the page suggests what to check (image pull, registration). */
export const SLOW_MS = 5 * 60_000;

type Check = "done" | "pending" | "failed";

/** The readiness of a new runner: running on its server and registered on GitHub (KIN-A-30 §14.4 step 11). */
export function readiness(r: GHRunner | undefined): { started: Check; registered: Check; ready: boolean } {
  if (!r) return { started: "pending", registered: "pending", ready: false };
  const started: Check = ONLINE_STATES.includes(r.actual) ? "done" : r.actual === "failed" || r.actual === "offline" ? "failed" : "pending";
  const registered: Check = r.registration === "registered" ? "done" : r.registration === "lost" ? "failed" : "pending";
  return { started, registered, ready: started === "done" && registered === "done" };
}

function ProgressStep({ ids, since, scheduleFailed, labels }: { ids: string[]; since: number; scheduleFailed: number; labels: string[] }) {
  const { t } = useTranslation();
  const q = useGHRunners(3_000);
  const mine = ids.map((id) => q.data?.find((r) => r.id === id));
  const states = mine.map(readiness);
  const ready = states.filter((s) => s.ready).length;
  const failed = states.filter((s) => s.started === "failed" || s.registered === "failed").length;
  // Past SLOW_MS without every runner settled, the page says what to check.
  const [late, setLate] = useState(false);
  useEffect(() => {
    const h = setTimeout(() => setLate(true), Math.max(0, since + SLOW_MS - Date.now()));
    return () => clearTimeout(h);
  }, [since]);
  const slow = late && ready + failed < ids.length;
  const all = ready === ids.length;
  const runsOn = `runs-on: [${labels.join(", ")}]`;
  return (
    <>
      <output className={all ? "gh-progress-done" : "gh-progress"} aria-live="polite">
        {all ? t("ghDeploy.allReady", { count: ids.length }) : t("ghDeploy.progress", { ready, count: ids.length })}
      </output>
      {failed > 0 && <p className="warning" role="alert">{t("ghDeploy.someFailed", { count: failed })}</p>}
      {slow && <p className="warning">{t("ghDeploy.slow")}</p>}
      {scheduleFailed > 0 && <p className="warning">{t("ghDeploy.scheduleFailed", { count: scheduleFailed })}</p>}
      {q.isError && <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />}
      <ul className="plain-list gh-progress-list">
        {ids.map((id, i) => {
          const r = mine[i];
          const s = states[i]!;
          return (
            <li key={id} className="gh-progress-item">
              <div className="gh-progress-head">
                {r ? <Link to={`/github-runners/${encodeURIComponent(id)}`}>{r.name}</Link> : <span>{id}</span>}
                {r && <StateBadge state={r.actual} />}
              </div>
              <ol className="plain-list gh-checks">
                <CheckItem state="done" label={t("ghDeploy.check_created")} />
                <CheckItem state={s.started} label={t("ghDeploy.check_started")} />
                <CheckItem state={s.registered} label={t("ghDeploy.check_registered")} />
                <CheckItem state={s.ready ? "done" : s.started === "failed" || s.registered === "failed" ? "failed" : "pending"} label={t("ghDeploy.check_ready")} />
              </ol>
              {r?.reason && (
                <p className="muted small">
                  <ReasonLabel reason={r.reason} />
                  {r.reasonDetail ? ` · ${r.reasonDetail}` : ""}
                </p>
              )}
            </li>
          );
        })}
      </ul>
      {all && (
        <div className="gh-snippet">
          <p className="muted small">{t("ghDeploy.workflowHint")}</p>
          <pre>
            <code>{runsOn}</code>
          </pre>
        </div>
      )}
      <div className="form-actions">
        <Link className={buttonClass("primary")} to="/github-runners">
          <Icon of={ghRunnersIcon} />
          {t("ghDeploy.toList")}
        </Link>
      </div>
    </>
  );
}

function CheckItem({ state, label }: { state: Check; label: string }) {
  const { t } = useTranslation();
  return (
    <li className="gh-check-item" data-state={state}>
      <span className="gh-check-icon">
        <Icon of={state === "done" ? successIcon : state === "failed" ? errorIcon : ciQueuedIcon} size={16} />
      </span>
      <span>{label}</span>
      <span className="visually-hidden">{t(`ghDeploy.checkState_${state}`)}</span>
    </li>
  );
}
