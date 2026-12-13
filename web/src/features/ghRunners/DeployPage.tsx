import { useDeferredValue, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import { api, isApiError } from "../../api/client";
import type { DockerMode, DockerModes, GHRunner, Runner, Schedule } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { CopyButton } from "../../ui/CopyButton";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage } from "../../ui/errors";
import { SelectField, TextField } from "../../ui/Field";
import { formatBytes } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { Intro } from "../../ui/Intro";
import { DURATION } from "../../ui/motion/motion";
import { useEnterMotion } from "../../ui/motion/useEnterMotion";
import { Skeleton } from "../../ui/Skeleton";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useRunners } from "../runners/queries";
import { useNodeBudget, useNodeMetrics, useNodePolicy } from "../servers/api";
import { AllocationCard, UsageCard } from "../servers/nodeCards";
import { useDeploy, useDockerModes, useGHRunners, useRefreshRepositories, useRepositories } from "./api";
import { deployIssues, initialDeploy, MAX_COUNT, parseLabels, planFit, toDeployRequest, type DeployField, type DeployForm, type DeployIssue, type LabelError } from "./deploy";
import { cores, ONLINE_STATES } from "./model";
import { opErrorMessage, ReasonLabel, StateBadge } from "./parts";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";
import { numberFormat } from "../../ui/intl";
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
      fe.show(mine);
      return;
    }
    go(STEPS[STEPS.indexOf(step) + 1]!);
  }
  const panel = useRef<HTMLDivElement>(null);
  const at = (x: string | undefined) => STEPS.indexOf(x as Step);
  useEnterMotion(panel, step, (from) => ({ opacity: 0, transform: `translateX(${at(step) < at(from) ? -8 : 8}px)` }), DURATION.fast);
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
            <RunnersStep form={form} set={set} errors={fe.errors} register={fe.register} extra={extra} setExtra={setExtra} schedTried={schedTried} />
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
  const at = STEPS.indexOf(current);
  return (
    <ol className="gh-steps" aria-label={t("ghDeploy.stepsLabel")}>
      {STEPS.map((s, i) => (
        <li key={s} aria-current={s === current ? "step" : undefined} data-done={i < at || undefined}>
          <span className="gh-step-number" aria-hidden="true">
            {i + 1}
          </span>
          <span>{t(`ghDeploy.step_${s}`)}</span>
          {i < at && <span className="visually-hidden">{t("ghDeploy.stepDone")}</span>}
        </li>
      ))}
    </ol>
  );
}

/** A step's panel: a region named by its heading, which takes focus when the step opens (not on page load). */
function StepPanel({ title, focus, footer, children }: { title: string; focus: boolean; footer?: ReactNode; children: ReactNode }) {
  const id = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);
  return (
    <section className="card gh-step" aria-labelledby={id}>
      <h2 id={id} ref={heading} tabIndex={-1}>
        {title}
      </h2>
      {children}
      {footer}
    </section>
  );
}

function Nav({ onBack, onNext }: { onBack?: () => void; onNext: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="form-actions gh-nav">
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
  if (nodes.isPending) return <Skeleton lines={3} />;
  if (nodes.isError) return <ErrorState message={errorMessage(t, nodes.error)} onRetry={() => void nodes.refetch()} />;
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
      <div className="gh-row">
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
          {t("ghDeploy.orAdd")} <Link to="/machines/add">{t("ghDeploy.addServer")}</Link>
        </p>
      </div>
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
    const mem = hw && b.memoryBytes > 0 ? formatBytes(Math.max(0, hw.memoryBytes - b.memoryBytes), lng) : "—";
    return t("ghPolicy.cpuMemory", { cpu, memory: mem });
  };
  const bd = budget.data;
  const limited = !!bd && (bd.capacity.cpuMillis > 0 || bd.capacity.memoryBytes > 0);
  const free =
    bd && limited
      ? t("ghPolicy.cpuMemory", {
          cpu: bd.capacity.cpuMillis > 0 ? n(Math.max(0, bd.available.cpuMillis) / 1000) : "—",
          memory: bd.capacity.memoryBytes > 0 ? formatBytes(Math.max(0, bd.available.memoryBytes), lng) : "—",
        })
      : t("ghPolicy.noLimit");
  return (
    <div className="gh-server">
      {/* The details below stay mounted: their card reads the budget too, and mounting it again after an error would ask again. */}
      {budget.isPending ? (
        <Skeleton lines={1} />
      ) : budget.isError ? (
        <ErrorState message={errorMessage(t, budget.error)} onRetry={() => void budget.refetch()} />
      ) : (
        <p className="gh-free">
          <strong>{limited ? t("ghDeploy.free", { size: free }) : t("ghDeploy.freeUnlimited")}</strong>
        </p>
      )}
      <Link className="gh-tap" to={`/machines/${encodeURIComponent(server.id)}/policy`}>
        {t("ghDeploy.editBudget")}
      </Link>
      <details className="fold gh-server-more">
        <summary>{t("ghDeploy.serverMore")}</summary>
        <div className="gh-server-facts">
          <Card title={t("ghDeploy.budgetTitle")} headingLevel={3}>
            {policy.isPending || budget.isPending ? (
              <Skeleton lines={3} />
            ) : (
              <DescriptionList
                className="gh-facts"
                items={[
                  { key: "size", label: t("ghPolicy.serverSize"), value: hw ? t("ghPolicy.cpuMemory", { cpu: n(hw.threads), memory: formatBytes(hw.memoryBytes, lng) }) : "—" },
                  {
                    key: "ci",
                    label: t("ghDeploy.ciBudget"),
                    value: b && (b.cpuMillis > 0 || b.memoryBytes > 0)
                      ? t("ghPolicy.cpuMemory", { cpu: b.cpuMillis > 0 ? n(b.cpuMillis / 1000) : "—", memory: b.memoryBytes > 0 ? formatBytes(b.memoryBytes, lng) : "—" })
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
      </details>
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
  const refresh = useRefreshRepositories();
  const [refreshed, setRefreshed] = useState(false);
  const errId = useId();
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
      <TextField label={t("ghDeploy.searchRepo")} type="search" value={query} autoComplete="off" onChange={(e) => setQuery(e.target.value)} />
      {refreshed && <output className="muted small gh-block">{t("ghDeploy.syncQueued")}</output>}
      {refresh.isError && <FormAlert message={opErrorMessage(t, refresh.error)} />}
      {repos.isPending ? (
        <Skeleton lines={4} />
      ) : repos.isError ? (
        <ErrorState message={errorMessage(t, repos.error)} onRetry={() => void repos.refetch()} />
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
        <fieldset className="gh-repos" aria-describedby={error ? errId : undefined} aria-invalid={error ? true : undefined}>
          <legend>{t("ghDeploy.repository")}</legend>
          {error && (
            <p id={errId} className="field-error">
              {error}
            </p>
          )}
          <ul>
            {page.map((r, i) => (
              <li key={r.id}>
                <label className="gh-repo">
                  <input
                    type="radio"
                    name="repo"
                    ref={i === 0 ? register : undefined}
                    checked={form.repositoryId === r.id}
                    onChange={() => set("repositoryId", r.id)}
                  />
                  <Name>{r.fullName}</Name>
                  <Badge>{t("ghDeploy.private")}</Badge>
                </label>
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
        </fieldset>
      )}
      {hidden > 0 && <p className="muted small">{t("ghDeploy.publicHidden", { count: hidden })}</p>}
      <p className="muted small">{t("ghDeploy.repoPermissionHint")}</p>
    </>
  );
}

const MODES: DockerMode[] = ["dind", "isolated", "host-socket"];
const RISK = { dind: "dind_privileged", isolated: "isolated_no_docker", "host-socket": "host_socket_root" } as const;
const MODE_KEY = { dind: "mode_dind", isolated: "mode_isolated", "host-socket": "mode_host_socket" } as const;

function RunnersStep({
  form,
  set,
  errors,
  register,
  extra,
  setExtra,
  schedTried,
}: {
  form: DeployForm;
  set: Setter;
  errors: Partial<Record<DeployField, string>>;
  register: (f: DeployField) => (el: HTMLElement | null) => void;
  extra: Extra;
  setExtra: (e: Extra) => void;
  schedTried: boolean;
}) {
  const { t } = useTranslation();
  const modes = useDockerModes(form.nodeId);
  const policy = useNodePolicy(form.nodeId);
  const advancedHasError = (["labels", "trusted", "swap", "priority", "drain"] as DeployField[]).some((f) => errors[f]) ||
    (schedTried && extra.scheduleOn && scheduleIssues(extra.schedule).some((i) => i.level === "error"));
  const p = policy.data?.policy;
  return (
    <>
      <div className="gh-fields">
        <TextField
          ref={register("count")}
          label={t("ghDeploy.count")}
          hint={t("ghDeploy.countHint", { max: MAX_COUNT })}
          error={errors.count}
          measure="short"
          inputMode="numeric"
          value={form.count}
          onChange={(e) => set("count", e.target.value)}
        />
        <TextField
          ref={register("cpu")}
          label={t("ghDeploy.cpu")}
          hint={t("ghDeploy.cpuHint")}
          error={errors.cpu}
          measure="short"
          inputMode="decimal"
          value={form.cpu}
          onChange={(e) => set("cpu", e.target.value)}
        />
        <TextField
          ref={register("memory")}
          label={t("ghDeploy.memory")}
          hint={t("ghDeploy.memoryHint")}
          error={errors.memory}
          measure="short"
          inputMode="decimal"
          value={form.memory}
          onChange={(e) => set("memory", e.target.value)}
        />
      </div>
      <div className="gh-auto">
        <h3>{t("ghDeploy.autoTitle")}</h3>
        <p className="muted">
          {!p ? t("ghDeploy.autoUnknown") : p.enabled ? t(p.autoResume ? "ghDeploy.autoOn" : "ghDeploy.autoOnManualResume") : t("ghDeploy.autoOff")}{" "}
          <Link to={`/machines/${encodeURIComponent(form.nodeId)}/policy`}>{t("ghDeploy.autoEdit")}</Link>
        </p>
      </div>
      <details className="gh-advanced" open={advancedHasError || undefined}>
        <summary>{t("ghDeploy.advanced")}</summary>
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
          <div className="gh-fields">
            <TextField
              ref={register("swap")}
              label={t("ghDeploy.swap")}
              hint={t("ghDeploy.swapHint")}
              error={errors.swap}
              measure="short"
              inputMode="decimal"
              value={form.swap}
              onChange={(e) => set("swap", e.target.value)}
            />
            <TextField
              ref={register("priority")}
              label={t("ghDeploy.priority")}
              hint={t("ghDeploy.priorityHint")}
              error={errors.priority}
              measure="short"
              inputMode="numeric"
              value={form.priority}
              onChange={(e) => set("priority", e.target.value)}
            />
            <TextField
              ref={register("drain")}
              label={t("ghDeploy.drain")}
              hint={t("ghDeploy.drainHint")}
              error={errors.drain}
              measure="short"
              inputMode="numeric"
              value={form.drainMinutes}
              onChange={(e) => set("drainMinutes", e.target.value)}
            />
          </div>
          <p className="muted small">{t("ghDeploy.restartPolicy")}</p>
          <fieldset className="gh-radios">
            <legend>{t("ghDeploy.scheduleLegend")}</legend>
            <label>
              <input type="radio" name="own-schedule" checked={!extra.scheduleOn} onChange={() => setExtra({ ...extra, scheduleOn: false })} />
              {t("ghDeploy.scheduleServer")}
            </label>
            <label>
              <input type="radio" name="own-schedule" checked={extra.scheduleOn} onChange={() => setExtra({ ...extra, scheduleOn: true })} />
              {t("ghDeploy.scheduleOwn")}
            </label>
          </fieldset>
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
      </details>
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
    <fieldset className="gh-modes">
      <legend>{t("ghDeploy.dockerMode")}</legend>
      {MODES.map((m) => {
        const p = profile(m);
        const unavailable = p ? !p.available : false;
        return (
          <label key={m} className="gh-mode">
            <input type="radio" name="docker-mode" checked={form.dockerMode === m} disabled={unavailable} onChange={() => set("dockerMode", m)} />
            <span>
              <strong>{t(`ghDeploy.${MODE_KEY[m]}`)}</strong>
              {p?.recommended && <Badge tone="success">{t("ghDeploy.recommended")}</Badge>}
              {unavailable && <Badge>{t("ghDeploy.modeUnavailable")}</Badge>}
              <span className="muted small gh-block">{t(`ghRunners.risk_${RISK[m]}`)}</span>
            </span>
          </label>
        );
      })}
      {form.dockerMode === "host-socket" && (
        <div className="warning gh-host-socket">
          <p>{t("ghDeploy.hostSocketWarning")}</p>
          {modes?.protected && <p>{t("ghDeploy.criticalAppsWarning")}</p>}
          <label className="gh-flag">
            <input
              ref={register}
              type="checkbox"
              checked={form.trusted}
              aria-invalid={error ? true : undefined}
              onChange={(e) => set("trusted", e.target.checked)}
            />
            <span>
              {t("ghDeploy.trustedOptIn")}
              {error && <span className="field-error gh-block">{error}</span>}
            </span>
          </label>
        </div>
      )}
    </fieldset>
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
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[]; confirm: Confirm } | null>(null);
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
      const su = stepUpRequired(e);
      if (su) setStepUp({ ...su, confirm });
      else if (isApiError(e, "oversubscribed")) setAsk("oversubscribed");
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
                {t("ghDeploy.planEach", { count: req.count, cpu: cores(req.cpuMillis, lng), memory: formatBytes(req.memoryBytes, lng) })}
              </EditLink>
            ),
          },
          { key: "total", label: t("ghDeploy.planTotal"), value: t("ghPolicy.cpuMemory", { cpu: n(req.count * req.cpuMillis / 1000), memory: formatBytes(req.count * req.memoryBytes, lng) }) },
          {
            key: "left",
            label: t("ghDeploy.planLeft"),
            value: !fit ? "—" : !fit.limited ? t("ghPolicy.noLimit") : t("ghPolicy.cpuMemory", {
              cpu: fit.cpuLeft === null ? "—" : n(fit.cpuLeft / 1000),
              memory: fit.memoryLeft === null ? "—" : fit.memoryLeft < 0 ? `−${formatBytes(-fit.memoryLeft, lng)}` : formatBytes(fit.memoryLeft, lng),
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
      <div className="form-actions gh-nav">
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
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("ghDeploy.stepUpAction")}
          methods={stepUp.methods}
          onCancel={() => setStepUp(null)}
          onGranted={() => {
            const c = stepUp.confirm;
            setStepUp(null);
            void run(c);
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
      <ul className="gh-progress-list">
        {ids.map((id, i) => {
          const r = mine[i];
          const s = states[i]!;
          return (
            <li key={id} className="gh-progress-item">
              <div className="gh-progress-head">
                {r ? <Link to={`/github-runners/${encodeURIComponent(id)}`}>{r.name}</Link> : <span>{id}</span>}
                {r && <StateBadge state={r.actual} />}
              </div>
              <ol className="gh-checks">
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
      <span aria-hidden="true" className="gh-check-icon">
        {state === "done" ? "✓" : state === "failed" ? "✕" : "…"}
      </span>
      <span>{label}</span>
      <span className="visually-hidden">{t(`ghDeploy.checkState_${state}`)}</span>
    </li>
  );
}
