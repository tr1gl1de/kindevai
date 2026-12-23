import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { DockerMode, DockerModes, GHRepository, Runner, Schedule } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { ComboboxField } from "../../ui/Combobox";
import { Disclosure } from "../../ui/Disclosure";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { SelectField, TextField } from "../../ui/Field";
import { numberFormat } from "../../ui/intl";
import { Skeleton } from "../../ui/Skeleton";
import { Slider } from "../../ui/Slider";
import { useDockerModes, useRefreshRepositories, useRepositories } from "./api";
import { MAX_COUNT, parseLabels, toDeployRequest, type DeployField, type DeployForm as Form } from "./deploy";
import { formatGib, LIMITS, toCores, toGib } from "./limits";
import { opErrorMessage } from "./parts";
import { MODE_KEY, RISK } from "./ResourceSummary";
import { ResourceSliders, useNodeRoom, type Field } from "./RunnerSettings";
import { scheduleIssues } from "./schedule";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";

/** The runner's own schedule (Advanced): state beyond what the deploy request carries. */
export interface Extra {
  scheduleOn: boolean;
  schedule: Schedule;
}

export type Setter = <K extends keyof Form>(k: K, v: Form[K]) => void;
type Register = (f: DeployField) => (el: HTMLElement | null) => void;
type Errors = Partial<Record<DeployField, string>>;

const MODES: DockerMode[] = ["dind", "isolated", "host-socket"];
const MAIN: Field[] = ["cpu", "memory"];
const ADVANCED: Field[] = ["swap", "priority", "drain"];

/** The repositories a runner may be given: private and not archived (self-hosted runners on a public one run anyone's code). */
export const usableRepositories = (all: readonly GHRepository[] | undefined) => (all ?? []).filter((r) => r.private && !r.archived);

/**
 * What a person decides when deploying (KIN-588): machine, repository, how many and how big; everything else is folded
 * under Advanced settings with safe defaults and summed up beside it.
 */
export function DeployForm({ form, set, errors, register, machines, extra, setExtra, schedTried, advancedOpen, onAdvancedOpen }: {
  form: Form;
  set: Setter;
  errors: Errors;
  register: Register;
  machines: Runner[];
  extra: Extra;
  setExtra: (e: Extra) => void;
  schedTried: boolean;
  advancedOpen: boolean;
  onAdvancedOpen: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const modes = useDockerModes(form.nodeId);
  const room = useNodeRoom(form.nodeId);
  const req = toDeployRequest(form);
  const sliders = {
    values: {
      cpu: req.cpuMillis || LIMITS.runner.defaultCpuMillis,
      memory: req.memoryBytes || LIMITS.runner.defaultMemoryBytes,
      swap: req.swapBytes,
      priority: req.priority,
      drain: req.drainTimeoutSec,
    },
    room,
    errors,
    register,
    gauges: false,
    text: (f: Field) => ({ label: t(`ghDeploy.${f}`), hint: f === "cpu" || f === "memory" ? "" : t(`ghDeploy.${f}Hint`) }),
    onChange: (f: Field, v: number) => {
      if (f === "cpu") set("cpu", String(toCores(v)));
      else if (f === "memory" || f === "swap") set(f, String(toGib(v)));
      else if (f === "priority") set("priority", String(v));
      else set("drainMinutes", String(v / 60));
    },
  };
  return (
    <div className="gh-deploy-fields">
      <div className="gh-deploy-where">
        <div>
          <SelectField label={t("ghDeploy.server")} error={errors.server} ref={register("server")} value={form.nodeId} onChange={(e) => set("nodeId", e.target.value)}>
            <option value="">{t("ghDeploy.chooseServer")}</option>
            {machines.map((r) => (
              <option key={r.id} value={r.id}>
                {r.hostname}
                {r.availability === "online" ? "" : ` — ${t("ghDeploy.notOnline")}`}
              </option>
            ))}
          </SelectField>
          <Link className="tap-link small" to="/machines/add">{t("ghDeploy.addServer")}</Link>
        </div>
        <Repository form={form} set={set} error={errors.repository} register={register("repository")} />
      </div>
      <BlockedAccounts whenChoice={false} />
      <div className="item" ref={(el) => register("count")(el?.querySelector<HTMLElement>('input[type="range"]') ?? null)}>
        <Slider
          label={t("ghDeploy.count")}
          min={LIMITS.runner.deployCountMin}
          max={MAX_COUNT}
          value={req.count}
          defaultValue={1}
          onChange={(v) => set("count", String(v))}
          hint={room.budget && room.budget.runners > 0 ? t("ghDeploy.countOnNode", { count: room.budget.runners }) : undefined}
          error={errors.count}
        />
      </div>
      <ResourceSliders fields={MAIN} {...sliders} />
      <div>
        <Disclosure variant="section" className="gh-advanced" title={t("ghDeploy.advanced")} headingLevel={2} open={advancedOpen} onOpenChange={onAdvancedOpen}>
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
            <DockerModeChoice form={form} set={set} modes={modes.data} modeError={errors.mode} error={errors.trusted} registerMode={register("mode")} register={register("trusted")} />
            <ResourceSliders fields={ADVANCED} {...sliders} />
            <p className="muted small">{t("ghDeploy.restartPolicy")}</p>
            <RadioGroup legend={t("ghDeploy.scheduleLegend")} name="own-schedule" value={extra.scheduleOn ? "own" : "machine"}
              onValueChange={(v) => setExtra({ ...extra, scheduleOn: v === "own" })}>
              <Radio value="machine">{t("ghDeploy.scheduleServer")}</Radio>
              <Radio value="own">{t("ghDeploy.scheduleOwn")}</Radio>
            </RadioGroup>
            {extra.scheduleOn && (
              <>
                <ScheduleEditor value={extra.schedule} onChange={(s) => setExtra({ ...extra, schedule: s })} issues={scheduleIssues(extra.schedule)} showErrors={schedTried} />
                {scheduleIssues(extra.schedule).some((i) => i.code === "never") && <p className="warning">{t("ghSchedule.warn_never")}</p>}
                <ScheduleNotes />
              </>
            )}
          </div>
        </Disclosure>
        {!advancedOpen && <AdvancedSummary form={form} extra={extra} />}
      </div>
    </div>
  );
}

/** What is under "Advanced" now, in one sentence, so a fold never hides a choice. */
function AdvancedSummary({ form, extra }: { form: Form; extra: Extra }) {
  const { t, i18n } = useTranslation();
  const req = toDeployRequest(form);
  const labels = parseLabels(form.labels).labels;
  return (
    <p className="muted small gh-advanced-summary">
      {t("ghDeploy.advancedSummary", {
        labels: labels.length ? labels.join(", ") : "—",
        mode: t(`ghDeploy.${MODE_KEY[form.dockerMode]}`),
        swap: req.swapBytes > 0 ? t("ghDeploy.swapShort", { size: formatGib(req.swapBytes, i18n.language, t("ghPolicy.unitShort_gib")) }) : t("ghDeploy.noSwapShort"),
        priority: numberFormat(i18n.language).format(req.priority),
        drain: t("ghDeploy.drainShort", { minutes: req.drainTimeoutSec / 60 }),
        schedule: t(extra.scheduleOn ? "ghDeploy.scheduleShortOwn" : "ghDeploy.scheduleShortMachine"),
      })}
    </p>
  );
}

function Repository({ form, set, error, register }: { form: Form; set: Setter; error?: string; register: (el: HTMLElement | null) => void }) {
  const { t } = useTranslation();
  const repos = useRepositories("");
  const failed = useLoadFailed(repos);
  const refresh = useRefreshRepositories();
  const [refreshed, setRefreshed] = useState(false);
  const all = repos.data?.repositories;
  const blocked = repos.data?.installations ?? [];
  const refused = blocked.length > 0 && hasChoice(all);
  const usable = useMemo(() => usableRepositories(all), [all]);
  const hidden = (all?.length ?? 0) - usable.length;
  if (repos.isPending) return <Skeleton lines={2} />;
  if (failed || !all) return <ErrorState message={errorMessage(t, repos.error)} onRetry={() => void repos.refetch()} />;
  const sync = (
    <Button size="sm" variant="ghost" loading={refresh.isPending} loadingText={t("ghDeploy.syncing")}
      onClick={() => void refresh.mutateAsync().then(() => setRefreshed(true), () => undefined)}>
      {t("ghDeploy.sync")}
    </Button>
  );
  return (
    <div ref={(el) => register(el?.querySelector<HTMLElement>('[role="combobox"]') ?? null)}>
      {all.length === 0 && blocked.length > 0 ? null : all.length === 0 ? (
        <div className="warning gh-no-repos">
          <p>
            <strong>{t("ghDeploy.noRepos")}</strong>
          </p>
          <p>{t("ghDeploy.noReposPermission")}</p>
          <p>
            <Link to="/integrations">{t("ghDeploy.openGitHubSettings")}</Link>
          </p>
        </div>
      ) : usable.length === 0 ? (
        <p className="muted">{t("ghDeploy.noPrivateRepos")}</p>
      ) : (
        <ComboboxField
          label={t("ghDeploy.repository")}
          error={error}
          options={usable.map((r) => ({
            value: String(r.id),
            label: r.fullName,
            disabled: !!r.blocked,
            hint: r.blocked && t(r.blocked === "suspended" ? "ghRunners.appSuspended" : "ghRunners.appRefused"),
          }))}
          value={form.repositoryId === null ? undefined : String(form.repositoryId)}
          onValueChange={(v) => set("repositoryId", Number(v))}
          placeholder={t("ghDeploy.chooseRepository")}
          searchLabel={t("ghDeploy.searchRepo")}
          emptyText={t("ghDeploy.noMatch")}
        />
      )}
      {/* KIN-631: whoever misses a repository here learns why; the note itself stands after the start button. */}
      {refused && (
        <div className="small">
          <a className="tap-link" href={`#${NOTE_ID}`} onClick={(e) => {
            e.preventDefault(); // the address stays: it is a place on this page, not a step back
            document.getElementById(NOTE_ID)?.focus();
          }}>
            {t("ghDeploy.accountsRefused", { count: blocked.length })}
          </a>
        </div>
      )}
      {sync}
      {refreshed && <output className="muted small gh-block">{t("ghDeploy.syncQueued")}</output>}
      {refresh.isError && <FormAlert message={opErrorMessage(t, refresh.error)} />}
      {usable.length === 0 && error && <p className="warning">{error}</p>}
      {hidden > 0 && <p className="muted small">{t("ghDeploy.publicHidden", { count: hidden })}</p>}
      {all.length === 0 && blocked.length === 0 && <p className="muted small">{t("ghDeploy.repoPermissionHint")}</p>}
    </div>
  );
}

const NOTE_ID = "gh-refused-accounts";
const hasChoice = (all: readonly GHRepository[] | undefined) => usableRepositories(all).some((r) => !r.blocked);

/**
 * KIN-621: the accounts GitHub gives the App nothing of, why, and what their owner does. Placed twice (KIN-631): with
 * nothing to choose it is the answer and stands under the empty picker; beside a repository that works it stands after
 * the start button, which it pushed off the screen.
 */
export function BlockedAccounts({ whenChoice }: { whenChoice: boolean }) {
  const { t } = useTranslation();
  const data = useRepositories("").data;
  const accounts = data?.installations ?? [];
  if (accounts.length === 0 || hasChoice(data?.repositories) !== whenChoice) return null;
  return (
    <div id={NOTE_ID} role="group" aria-label={t("ghDeploy.accountsRefused", { count: accounts.length })} tabIndex={-1} className="warning gh-blocked">
      {accounts.map(({ account, reason }) => (
        <p key={account}>
          <strong>
            {reason === "suspended" ? t("ghDeploy.accountSuspended", { account }) : t(`ghRunners.refusedWhy_${reason}`, { account })}
          </strong>{" "}
          {reason === "suspended" ? t("ghRunners.suspendedResume", { account }) : t(`ghRunners.refusedResume_${reason}`, { account })}
        </p>
      ))}
    </div>
  );
}

/** KIN-217: the Docker modes with their risk; host-socket needs the trusted opt-in (and step-up on deploy). */
function DockerModeChoice({ form, set, modes, modeError, error, registerMode, register }: {
  form: Form;
  set: Setter;
  modes?: DockerModes;
  modeError?: string;
  error?: string;
  registerMode: (el: HTMLElement | null) => void;
  register: (el: HTMLElement | null) => void;
}) {
  const { t } = useTranslation();
  const profile = (m: DockerMode) => modes?.modes.find((x) => x.mode === m);
  return (
    <RadioGroup ref={registerMode} error={modeError} legend={t("ghDeploy.dockerMode")} name="docker-mode" value={form.dockerMode} onValueChange={(m) => set("dockerMode", m)}>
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
