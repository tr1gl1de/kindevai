import { useId, useMemo, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { NodeBudget, NodePolicy, NodeSchedule, OnBoot, ResourcePolicy, Runner, Schedule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { DescriptionList } from "../../ui/DescriptionList";
import { ErrorState, FormAlert, PageError, PageSkeleton } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { SelectField, TextField } from "../../ui/Field";
import { FormFooter } from "../../ui/FormFooter";
import { formatBytes } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { Intro } from "../../ui/Intro";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { Skeleton } from "../../ui/Skeleton";
import { UnsavedChangesGuard } from "../../ui/unsaved";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useNodeSchedule, useSetNodeSchedule, useSetResourcePolicy } from "./api";
import { blocking, defaultPolicy, policyIssues, recoveryMargins, type PolicyField, type PolicyIssue } from "./policy";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";
import { numberFormat } from "../../ui/intl";
import { useRunner } from "../runners/api";
import { useNodeBudget, useNodeMetrics, useNodePolicy } from "../servers/api";
import "./ghRunners.css";

/**
 * Owner-only (KIN-220, KIN-A-30 §14.5): what CI may take of the server and when its runners may run first (KIN-276), then
 * the automatic management; the Resource Governor's thresholds are under "Fine tuning". Errors the server would refuse
 * block saving; conflicting but allowed settings are warned about; the recovery margins the governor adds are shown.
 */
export function ServerPolicyPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const runner = useRunner(id);
  const policy = useNodePolicy(id);
  const schedule = useNodeSchedule(id);
  const back = { to: `/machines/${encodeURIComponent(id)}?tab=limits`, label: t("machines.tab_limits") };
  // Cards of unknown height stand one under another: they show together.
  const loading = useFirstLoad(runner, policy, schedule, useNodeBudget(id), useNodeMetrics(id));
  if (loading || runner.isPending || policy.isPending) return <PageSkeleton back={back} title={t("ghPolicy.title")} />;
  if (isApiError(runner.error, "not_found")) return <PageError title={t("ghPolicy.title")} back={back} message={t("machines.notFoundText")} />;
  const failed = runner.error ?? policy.error;
  if (failed || !runner.data || !policy.data) {
    return (
      <PageError
        title={t("ghPolicy.title")}
        back={back}
        message={errorMessage(t, failed)}
        onRetry={() => {
          void runner.refetch();
          void policy.refetch();
        }}
      />
    );
  }
  return (
    <UnsavedChangesGuard key={id}>
      <PageHeader back={back} title={t("ghPolicy.heading", { name: runner.data.hostname })} />
      <Intro text={t("ghPolicy.intro")} more={t("ghPolicy.introMore")} />
      <PolicyForm runner={runner.data} current={policy.data} schedule={schedule} />
    </UnsavedChangesGuard>
  );
}

// The form keeps what the Owner typed; numbers are read when the policy is checked or saved.
type NumField =
  | "budgetCpu" | "budgetMemory" | "checkInterval" | "cooldown"
  | "suspendCpu" | "suspendMemory" | "suspendMemoryBytes" | "psiMemory" | "psiIo" | "suspendSustained"
  | "criticalMemory" | "criticalMemoryBytes"
  | "recoveryCpu" | "recoveryMemory" | "recoverySustained" | "startupInterval"
  | "disk";
type Unit = "percent" | "seconds" | "gb" | "gib" | "cores";
const UNITS: Record<NumField, Unit> = {
  budgetCpu: "cores", budgetMemory: "gb", checkInterval: "seconds", cooldown: "seconds",
  suspendCpu: "percent", suspendMemory: "percent", suspendMemoryBytes: "gib", psiMemory: "percent", psiIo: "percent", suspendSustained: "seconds",
  criticalMemory: "percent", criticalMemoryBytes: "gib",
  recoveryCpu: "percent", recoveryMemory: "percent", recoverySustained: "seconds", startupInterval: "seconds",
  disk: "gib",
};
const FIELDS = Object.keys(UNITS) as NumField[];
type Flag = "enabled" | "autoSuspend" | "autoResume" | "forceStop";

/** Only what the Owner changed: the other fields follow the server, so saving never puts old values back over new ones. */
interface Edit {
  num: Partial<Record<NumField, string>>;
  flag: Partial<Record<Flag, boolean>>;
}

interface Draft {
  num: Record<NumField, string>;
  flag: Record<Flag, boolean>;
  /** The values the texts were made from: an untouched field keeps its exact value (1 GiB is not "1.074 GB" again). */
  exact: Record<NumField, number>;
}

const SCALE: Record<Unit, number> = { percent: 1, seconds: 1, gb: 1e9, gib: 2 ** 30, cores: 1000 };
const show = (v: number, u: Unit) => String(Math.round((v / SCALE[u]) * 1000) / 1000);

function toDraft(p: ResourcePolicy, b: { cpuMillis: number; memoryBytes: number }): Draft {
  const v: Record<NumField, number> = {
    budgetCpu: b.cpuMillis, budgetMemory: b.memoryBytes, checkInterval: p.checkIntervalSec, cooldown: p.cooldownSec,
    suspendCpu: p.suspend.cpuAbovePercent, suspendMemory: p.suspend.memoryAvailableBelowPercent,
    suspendMemoryBytes: p.suspend.minAvailableMemoryBytes, psiMemory: p.suspend.psiMemorySomeAvg60, psiIo: p.suspend.psiIoFullAvg60,
    suspendSustained: p.suspend.sustainedSec, criticalMemory: p.critical.memoryAvailableBelowPercent,
    criticalMemoryBytes: p.critical.minAvailableMemoryBytes, recoveryCpu: p.recovery.cpuBelowPercent,
    recoveryMemory: p.recovery.memoryAvailableAbovePercent, recoverySustained: p.recovery.sustainedSec,
    startupInterval: p.recovery.startupIntervalSec, disk: p.disk.minFreeBytes,
  };
  return {
    num: Object.fromEntries(FIELDS.map((f) => [f, show(v[f], UNITS[f])])) as Record<NumField, string>,
    flag: { enabled: p.enabled, autoSuspend: p.autoSuspend, autoResume: p.autoResume, forceStop: p.critical.forceStop },
    exact: v,
  };
}

/** The number typed, in API units; NaN when it is not a number (seconds must be whole). */
function read(d: Draft, f: NumField): number {
  if (d.num[f] === show(d.exact[f], UNITS[f])) return d.exact[f];
  const raw = d.num[f].trim().replace(",", ".");
  if (!/^\d+(?:\.\d+)?$/.test(raw)) return NaN;
  const u = UNITS[f];
  if (u === "seconds" && raw.includes(".")) return NaN;
  // Percentages are fractional on the wire (PSI 0.5 must stay 0.5); sizes and CPUs are whole bytes / millicores.
  return u === "percent" ? Number(raw) : Math.round(Number(raw) * SCALE[u]);
}

function fromDraft(d: Draft): { policy: ResourcePolicy; budget: { cpuMillis: number; memoryBytes: number } } {
  const n = (f: NumField) => read(d, f);
  return {
    policy: {
      enabled: d.flag.enabled, checkIntervalSec: n("checkInterval"), cooldownSec: n("cooldown"),
      autoSuspend: d.flag.autoSuspend, autoResume: d.flag.autoResume,
      suspend: { cpuAbovePercent: n("suspendCpu"), memoryAvailableBelowPercent: n("suspendMemory"), minAvailableMemoryBytes: n("suspendMemoryBytes"),
        psiMemorySomeAvg60: n("psiMemory"), psiIoFullAvg60: n("psiIo"), sustainedSec: n("suspendSustained") },
      critical: { memoryAvailableBelowPercent: n("criticalMemory"), minAvailableMemoryBytes: n("criticalMemoryBytes"), forceStop: d.flag.forceStop },
      recovery: { cpuBelowPercent: n("recoveryCpu"), memoryAvailableAbovePercent: n("recoveryMemory"), sustainedSec: n("recoverySustained"),
        startupIntervalSec: n("startupInterval") },
      disk: { minFreeBytes: n("disk") },
    },
    budget: { cpuMillis: n("budgetCpu"), memoryBytes: n("budgetMemory") },
  };
}

/** The form field a policy issue is shown at. */
const ISSUE_FIELD: Record<PolicyField, NumField | Flag> = {
  checkInterval: "checkInterval", suspendCpu: "suspendCpu", suspendMemory: "suspendMemory", suspendMemoryBytes: "suspendMemoryBytes",
  criticalMemory: "criticalMemory", criticalMemoryBytes: "criticalMemoryBytes", recoveryCpu: "recoveryCpu", recoveryMemory: "recoveryMemory",
  cooldown: "cooldown", budgetCpu: "budgetCpu", budgetMemory: "budgetMemory", enabled: "enabled", autoResume: "autoResume", forceStop: "forceStop",
  disk: "disk",
};

/** The fields under "Fine tuning": an error in one of them opens it. */
const TUNING = FIELDS.filter((f) => f !== "budgetCpu" && f !== "budgetMemory");

const STANDARD = toDraft(defaultPolicy(), { cpuMillis: 0, memoryBytes: 0 });

function PolicyForm({ runner, current, schedule }: { runner: Runner; current: NodePolicy; schedule: ReturnType<typeof useNodeSchedule> }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const notify = useNotify();
  const save = useSetResourcePolicy(runner.id);
  const saveSchedule = useSetNodeSchedule(runner.id);
  const metrics = useNodeMetrics(runner.id);
  const budget = useNodeBudget(runner.id);
  const initial = useMemo(() => toDraft(current.policy, current.budget), [current]);
  const [edit, setEdit] = useState<Edit | null>(null);
  const draft: Draft = { ...initial, num: { ...initial.num, ...edit?.num }, flag: { ...initial.flag, ...edit?.flag } };
  const plan = useMemo(() => schedule.data && toPlan(schedule.data), [schedule.data]);
  const [planEdit, setPlanEdit] = useState<Partial<Plan> | null>(null);
  const planned = plan && { ...plan, ...planEdit };
  const [tuning, setTuning] = useState(false);
  const [tried, setTried] = useState(false);
  const [failed, setFailed] = useState<string[]>([]);
  const order = useMemo(() => [...FIELDS, "enabled", "autoResume", "forceStop"] as (NumField | Flag)[], []);
  const fe = useFieldErrors(order);

  const parsed = fromDraft(draft);
  const notNumbers = FIELDS.filter((f) => Number.isNaN(read(draft, f)));
  const issues: PolicyIssue[] = notNumbers.length ? [] : policyIssues(parsed.policy, parsed.budget);
  const errors: Partial<Record<NumField | Flag, string>> = {};
  for (const f of notNumbers) errors[f] = t(`ghPolicy.err_number_${UNITS[f]}`);
  for (const i of issues.filter((x) => x.level === "error")) errors[ISSUE_FIELD[i.field]] ??= t(`ghPolicy.issue_${i.code}`);
  const warnings = issues.filter((i) => i.level === "warning");
  const policyDirty = JSON.stringify(draft) !== JSON.stringify(initial);
  const planDirty = JSON.stringify(planned) !== JSON.stringify(plan);
  const planErrors = planDirty && planned?.on ? scheduleIssues(planned.schedule).filter((i) => i.level === "error") : [];
  const totalMemory = metrics.data?.hardware?.memoryBytes ?? metrics.data?.metrics?.memory?.totalBytes;
  const margins = recoveryMargins(parsed.policy, totalMemory);

  const setNum = (f: NumField, v: string) => setEdit((e) => ({ num: { ...e?.num, [f]: v }, flag: { ...e?.flag } }));
  const setFlag = (f: Flag, v: boolean) => setEdit((e) => ({ num: { ...e?.num }, flag: { ...e?.flag, [f]: v } }));

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (save.isPending || saveSchedule.isPending) return;
    setTried(true);
    setFailed([]);
    const policyBad = notNumbers.length > 0 || blocking(issues);
    if ((policyDirty && policyBad) || planErrors.length) {
      if (TUNING.some((f) => errors[f])) setTuning(true); // a closed field cannot take the focus
      const form = e.currentTarget;
      fe.show(policyDirty ? errors : {});
      if (!policyDirty || !policyBad) queueMicrotask(() => focusSchedule(form));
      return;
    }
    // The server keeps the two apart: one that is refused does not undo the other, and stays in the form as typed.
    const refused: string[] = [];
    if (policyDirty) {
      try {
        await save.mutateAsync(parsed);
        setEdit((now) => (now === edit ? null : now)); // what was typed meanwhile stays
      } catch (err) {
        refused.push(t("ghPolicy.policyNotSaved", { reason: isApiError(err, "validation") ? t("ghPolicy.refused") : errorMessage(t, err) }));
      }
    }
    if (planDirty && planned) {
      try {
        await saveSchedule.mutateAsync({ schedule: planned.on ? planned.schedule : null, onBoot: planned.onBoot });
        setPlanEdit((now) => (now === planEdit ? null : now));
      } catch (err) {
        refused.push(t("ghPolicy.scheduleNotSaved", { reason: isApiError(err, "validation") ? t("ghSchedule.refused") : errorMessage(t, err) }));
      }
    }
    if (refused.length === 1 && policyDirty && planDirty) refused.push(t("ghPolicy.restSaved"));
    setFailed(refused);
    if (refused.length === 0) {
      setTried(false);
      if (policyDirty || planDirty) notify(t("ghPolicy.saved"));
    }
  }

  const shown = (f: NumField | Flag) => (tried || policyDirty ? errors[f] : undefined);
  const num = (f: NumField, extra?: { hint?: string }) => (
    <TextField
      key={f}
      ref={fe.register(f)}
      label={t(`ghPolicy.f_${f}`)}
      hint={extra?.hint ?? t(`ghPolicy.unit_${UNITS[f]}`)}
      keepHint
      measure="short"
      inputMode={UNITS[f] === "seconds" ? "numeric" : "decimal"}
      value={draft.num[f]}
      error={shown(f)}
      onChange={(e) => setNum(f, e.target.value)}
    />
  );
  const flag = (f: Flag) => (
    <label className="gh-flag" key={f}>
      <input ref={fe.register(f)} type="checkbox" checked={draft.flag[f]} onChange={(e) => setFlag(f, e.target.checked)} />
      <span>
        <strong>{t(`ghPolicy.flag_${f}`)}</strong>
        <span className="muted small gh-block">{t(`ghPolicy.flagHint_${f}`)}</span>
        {shown(f) && <span className="field-error gh-block">{shown(f)}</span>}
      </span>
    </label>
  );
  const errorCount = (policyDirty ? Object.keys(errors).length : 0) + planErrors.length;
  const dirty = policyDirty || planDirty;
  const standard = TUNING.every((f) => read(draft, f) === STANDARD.exact[f]);

  return (
    <form className="gh-policy" onSubmit={(e) => void submit(e)} noValidate aria-label={t("ghPolicy.formLabel")}>
      <FormAlert message={tried && errorCount ? t("form.summary", { count: errorCount }) : failed.join(" ") || undefined} />
      {warnings.length > 0 && (
        <div className="warning gh-policy-warnings" aria-live="polite">
          <p>
            <strong>{t("ghPolicy.warningsTitle")}</strong>
          </p>
          <ul>
            {warnings.map((w) => (
              <li key={w.code}>{t(`ghPolicy.issue_${w.code}`)}</li>
            ))}
          </ul>
        </div>
      )}
      <Card title={t("ghPolicy.budgetTitle")}>
        <p className="muted">{t("ghPolicy.budgetIntro")}</p>
        <div className="gh-budget">
          <div className="gh-fields">
            {num("budgetCpu", { hint: t("ghPolicy.budgetHint_cores") })}
            {num("budgetMemory", { hint: t("ghPolicy.budgetHint_gb") })}
          </div>
          <BudgetFacts budget={budget.data} hwThreads={metrics.data?.hardware?.threads} hwMemory={totalMemory} cpuMillis={parsed.budget.cpuMillis} memoryBytes={parsed.budget.memoryBytes} lng={lng} />
        </div>
      </Card>
      <Card title={t("ghPolicy.scheduleTitle")}>
        {planned ? (
          <PlanFields value={planned} onChange={(patch) => setPlanEdit((p) => ({ ...p, ...patch }))} showErrors={tried} />
        ) : schedule.isError ? (
          <ErrorState message={errorMessage(t, schedule.error)} onRetry={() => void schedule.refetch()} />
        ) : (
          <Skeleton lines={4} />
        )}
      </Card>
      <Card title={t("ghPolicy.autoTitle")}>
        <div className="gh-flags">
          {flag("enabled")}
          {flag("autoSuspend")}
          {flag("autoResume")}
          {flag("forceStop")}
        </div>
      </Card>
      <details className="card gh-tuning" open={tuning} onToggle={(e) => setTuning(e.currentTarget.open)}>
        <summary>
          <h2>{t("ghPolicy.tuningTitle")}</h2>
          <span className="muted">{t(standard ? "ghPolicy.tuningDefault" : "ghPolicy.tuningChanged")}</span>
        </summary>
        <p className="muted">{t("ghPolicy.tuningIntro")}</p>
        <Group title={t("ghPolicy.suspendTitle")}>
          <p className="muted">{t("ghPolicy.suspendIntro")}</p>
          <div className="gh-fields">
            {num("suspendCpu")}
            {num("suspendMemory", { hint: t("ghPolicy.memoryPercentHint") })}
            {num("suspendMemoryBytes", { hint: t("ghPolicy.memoryBytesHint") })}
            {num("psiMemory", { hint: t("ghPolicy.psiHint") })}
            {num("psiIo", { hint: t("ghPolicy.psiHint") })}
            {num("suspendSustained")}
          </div>
        </Group>
        <Group title={t("ghPolicy.criticalTitle")}>
          <p className="muted">{t("ghPolicy.criticalIntro")}</p>
          <div className="gh-fields">
            {num("criticalMemory")}
            {num("criticalMemoryBytes")}
          </div>
        </Group>
        <Group title={t("ghPolicy.recoveryTitle")}>
          <p className="muted">{t("ghPolicy.recoveryIntro")}</p>
          <div className="gh-fields">
            {num("recoveryCpu")}
            {num("recoveryMemory")}
            {num("recoverySustained")}
            {num("startupInterval")}
          </div>
          {!notNumbers.length && <Margins m={margins} lng={lng} />}
        </Group>
        <Group title={t("ghPolicy.diskTitle")}>
          <div className="gh-fields">{num("disk", { hint: t("ghPolicy.diskHint") })}</div>
        </Group>
        <Group title={t("ghPolicy.timingTitle")}>
          <div className="gh-fields">
            {num("checkInterval")}
            {num("cooldown", { hint: t("ghPolicy.cooldownHint") })}
          </div>
        </Group>
        <Button
          variant="ghost"
          onClick={() => {
            // The thresholds go back to the defaults; the budget keeps what is typed.
            const { budgetCpu: _cpu, budgetMemory: _memory, ...thresholds } = STANDARD.num;
            setEdit((e) => ({ num: { ...e?.num, ...thresholds }, flag: STANDARD.flag }));
          }}
        >
          {t("ghPolicy.resetDefaults")}
        </Button>
      </details>
      {/* In view from anywhere on the page while there is something to save. */}
      <FormFooter dirty={dirty} saving={save.isPending || saveSchedule.isPending} label={t("ghPolicy.save")} sticky={dirty} />
    </form>
  );
}

/** A part of the fine tuning: a region named by its heading, inside the one card. */
function Group({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section className="gh-group" aria-labelledby={id}>
      <h3 id={id}>{title}</h3>
      {children}
    </section>
  );
}

/** The server's size, what CI may use, what stays protected for its own applications, and what is still free. */
function BudgetFacts(props: { budget?: NodeBudget; hwThreads?: number; hwMemory?: number; cpuMillis: number; memoryBytes: number; lng: string }) {
  const { t } = useTranslation();
  const { budget: b, hwThreads, hwMemory, cpuMillis, memoryBytes, lng } = props;
  const n = (v: number) => numberFormat(lng, { maximumFractionDigits: 2 }).format(v);
  const cpuProtected = hwThreads && cpuMillis > 0 && Number.isFinite(cpuMillis) ? Math.max(0, hwThreads - cpuMillis / 1000) : null;
  const memProtected = hwMemory && memoryBytes > 0 && Number.isFinite(memoryBytes) ? Math.max(0, hwMemory - memoryBytes) : null;
  const items: { key: string; label: string; value: ReactNode }[] = [
    {
      key: "size",
      label: t("ghPolicy.serverSize"),
      value: hwThreads || hwMemory ? t("ghPolicy.cpuMemory", { cpu: hwThreads ? n(hwThreads) : "—", memory: hwMemory ? formatBytes(hwMemory, lng) : "—" }) : "—",
    },
    {
      key: "protected",
      label: t("ghPolicy.protected"),
      value:
        cpuProtected === null && memProtected === null
          ? t("ghPolicy.protectedNone")
          : t("ghPolicy.cpuMemory", { cpu: cpuProtected === null ? "—" : n(cpuProtected), memory: memProtected === null ? "—" : formatBytes(memProtected, lng) }),
    },
  ];
  if (b) {
    items.push(
      { key: "allocated", label: t("ghPolicy.allocated"), value: t("ghPolicy.cpuMemory", { cpu: n(b.allocated.cpuMillis / 1000), memory: formatBytes(b.allocated.memoryBytes, lng) }) },
      {
        key: "available",
        label: t("ghPolicy.available"),
        value:
          b.capacity.cpuMillis > 0 || b.capacity.memoryBytes > 0
            ? t("ghPolicy.cpuMemory", {
                cpu: b.capacity.cpuMillis > 0 ? n(b.available.cpuMillis / 1000) : "—",
                memory: b.capacity.memoryBytes > 0 ? formatBytes(Math.max(0, b.available.memoryBytes), lng) : "—",
              })
            : t("ghPolicy.noLimit"),
      },
    );
  }
  const over = hwThreads && cpuMillis / 1000 > hwThreads || hwMemory && memoryBytes > hwMemory;
  return (
    <>
      <DescriptionList items={items} />
      {over && <p className="warning">{t("ghPolicy.budgetOverHardware")}</p>}
      {b && (b.available.cpuMillis < 0 || b.available.memoryBytes < 0) && <p className="warning">{t("ghPolicy.budgetBelowAllocated")}</p>}
    </>
  );
}

/** The recovery thresholds the governor really uses: the hysteresis keeps a band between suspend and resume. */
function Margins({ m, lng }: { m: ReturnType<typeof recoveryMargins>; lng: string }) {
  const { t } = useTranslation();
  const n = (v: number) => numberFormat(lng, { maximumFractionDigits: 1 }).format(v);
  const id = useId();
  return (
    <section className="gh-margins" aria-labelledby={id}>
      <h3 id={id}>{t("ghPolicy.marginsTitle")}</h3>
      <ul>
        <li>{m.cpu > 0 ? t("ghPolicy.marginCpu", { value: n(m.cpu) }) : t("ghPolicy.marginCpuOff")}</li>
        <li>
          {m.memory
            ? t(m.memory.raised ? "ghPolicy.marginMemoryRaised" : "ghPolicy.marginMemory", {
                suspend: formatBytes(m.memory.suspendBytes, lng),
                recovery: formatBytes(m.memory.recoveryBytes, lng),
              })
            : t("ghPolicy.marginMemoryRule")}
        </li>
        <li>{m.diskBytes > 0 ? t("ghPolicy.marginDisk", { value: formatBytes(m.diskBytes, lng) }) : t("ghPolicy.marginDiskOff")}</li>
        {(m.psiMemory > 0 || m.psiIo > 0) && <li>{t("ghPolicy.marginPsi", { memory: n(m.psiMemory), io: n(m.psiIo) })}</li>}
      </ul>
    </section>
  );
}

const ON_BOOT: OnBoot[] = ["respect_policy", "resume", "stay_off"];

/** The server's schedule (none: always on) and what its runners do after the host boots. */
interface Plan {
  on: boolean;
  schedule: Schedule;
  onBoot: OnBoot;
}
const toPlan = (s: NodeSchedule): Plan => ({
  on: !!s.schedule,
  schedule: s.schedule ?? { timezone: browserTimezone(), windows: [newWindow()] },
  onBoot: s.onBoot || "respect_policy",
});

/** The first wrong field of the schedule; a window without days marks none of its boxes. */
function focusSchedule(form: HTMLFormElement) {
  const wrong = form.querySelector<HTMLElement>('.gh-schedule [aria-invalid="true"]') ?? form.querySelector(".gh-window .field-error")?.closest(".gh-window")?.querySelector("input");
  wrong?.focus();
}

function PlanFields({ value, onChange, showErrors }: { value: Plan; onChange: (patch: Partial<Plan>) => void; showErrors: boolean }) {
  const { t } = useTranslation();
  const issues = value.on ? scheduleIssues(value.schedule) : [];
  return (
    <div className="gh-schedule-form">
      <fieldset className="gh-radios">
        <legend>{t("ghPolicy.whenRun")}</legend>
        <label>
          <input type="radio" name="sched" checked={!value.on} onChange={() => onChange({ on: false })} />
          {t("ghPolicy.alwaysOn")}
        </label>
        <label>
          <input type="radio" name="sched" checked={value.on} onChange={() => onChange({ on: true })} />
          {t("ghPolicy.onSchedule")}
        </label>
      </fieldset>
      {value.on && (
        <>
          <ScheduleEditor value={value.schedule} onChange={(schedule) => onChange({ schedule })} issues={issues} showErrors={showErrors} />
          {issues.some((i) => i.code === "never") && <p className="warning">{t("ghSchedule.warn_never")}</p>}
          <ScheduleNotes />
        </>
      )}
      <SelectField
        label={t("ghPolicy.onBoot")}
        hint={t(`ghPolicy.onBootHint_${value.onBoot}`)}
        value={value.onBoot}
        onChange={(e) => onChange({ onBoot: e.target.value as OnBoot })}
      >
        {ON_BOOT.map((o) => (
          <option key={o} value={o}>
            {t(`ghPolicy.onBoot_${o}`)}
          </option>
        ))}
      </SelectField>
    </div>
  );
}
