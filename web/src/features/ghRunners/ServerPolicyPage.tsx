import { useId, useMemo, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { NodeBudget, NodeMetricsSample, NodePolicy, NodeSchedule, OnBoot, ResourcePolicy, Runner, Schedule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { DescriptionList } from "../../ui/DescriptionList";
import { ErrorState, FormAlert, PageError, PageSkeleton } from "../../ui/feedback";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { SelectField } from "../../ui/Field";
import { FormFooter } from "../../ui/FormFooter";
import { useFieldErrors } from "../../ui/form";
import { Intro } from "../../ui/Intro";
import { LimitGauge } from "../../ui/LimitGauge";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { Skeleton } from "../../ui/Skeleton";
import { Slider } from "../../ui/Slider";
import { UnsavedChangesGuard } from "../../ui/unsaved";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useNodeSchedule, useSetNodeSchedule, useSetResourcePolicy } from "./api";
import { budgetMemoryStop, CORE_STEP, FALLBACK, firstPositive, GIB, GIB_STEP, LIMITS, scaleEnd, type Scale } from "./limits";
import { blocking, defaultPolicy, memoryBands, policyIssues, recoveryMargins, type PolicyField, type PolicyIssue } from "./policy";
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
  const runnerFailed = useLoadFailed(runner);
  const policyFailed = useLoadFailed(policy);
  const schedule = useNodeSchedule(id);
  const back = { to: `/machines/${encodeURIComponent(id)}?tab=limits`, label: t("machines.tab_limits") };
  // Cards of unknown height stand one under another: they show together.
  const loading = useFirstLoad(runner, policy, schedule, useNodeBudget(id), useNodeMetrics(id));
  if (loading || runner.isPending || policy.isPending) return <PageSkeleton back={back} title={t("ghPolicy.title")} />;
  if (isApiError(runner.error, "not_found")) return <PageError title={t("ghPolicy.title")} back={back} message={t("machines.notFoundText")} />;
  if (runnerFailed || policyFailed || !runner.data || !policy.data) {
    return (
      <PageError
        title={t("ghPolicy.title")}
        back={back}
        message={errorMessage(t, runner.error ?? policy.error)}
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

// The form keeps numbers in the server's units (percent, seconds, bytes, millicores); each slider shows them in its own.
type NumField =
  | "budgetCpu" | "budgetMemory" | "checkInterval" | "cooldown"
  | "suspendCpu" | "suspendMemory" | "suspendMemoryBytes" | "psiMemory" | "psiIo" | "suspendSustained"
  | "criticalMemory" | "criticalMemoryBytes"
  | "recoveryCpu" | "recoveryMemory" | "recoverySustained" | "startupInterval"
  | "disk";
type Unit = "percent" | "seconds" | "gib" | "cores";
const UNITS: Record<NumField, Unit> = {
  budgetCpu: "cores", budgetMemory: "gib", checkInterval: "seconds", cooldown: "seconds",
  suspendCpu: "percent", suspendMemory: "percent", suspendMemoryBytes: "gib", psiMemory: "percent", psiIo: "percent", suspendSustained: "seconds",
  criticalMemory: "percent", criticalMemoryBytes: "gib",
  recoveryCpu: "percent", recoveryMemory: "percent", recoverySustained: "seconds", startupInterval: "seconds",
  disk: "gib",
};
const FIELDS = Object.keys(UNITS) as NumField[];
type Flag = "enabled" | "autoSuspend" | "autoResume" | "forceStop";

/** Only what the Owner changed: the other fields follow the server, so saving never puts old values back over new ones. */
interface Edit {
  num: Partial<Record<NumField, number>>;
  flag: Partial<Record<Flag, boolean>>;
}

interface Draft {
  num: Record<NumField, number>;
  flag: Record<Flag, boolean>;
}

const SCALE: Record<Unit, number> = { percent: 1, seconds: 1, gib: GIB, cores: 1000 };
const STEP: Record<Unit, number> = { percent: 1, seconds: 1, gib: GIB_STEP, cores: CORE_STEP };
/** Pressure stall thresholds are fractional on the wire (0.5 must not become 0, off). */
const FINE: Partial<Record<NumField, number>> = { psiMemory: 0.5, psiIo: 0.5 };
/** A value of the server in the slider's unit, and back (sizes and CPUs are whole bytes / millicores). */
const shown = (f: NumField, v: number) => v / SCALE[UNITS[f]];
const stored = (f: NumField, v: number) => (UNITS[f] === "percent" ? v : Math.round(v * SCALE[UNITS[f]]));
/** Fields where 0 means no budget, and thresholds where 0 turns the check off. */
const BUDGET: NumField[] = ["budgetCpu", "budgetMemory"];
const OFF_AT_ZERO: NumField[] = ["suspendCpu", "suspendMemory", "suspendMemoryBytes", "psiMemory", "psiIo", "criticalMemory", "criticalMemoryBytes", "recoveryCpu", "recoveryMemory", "disk"];

function toDraft(p: ResourcePolicy, b: { cpuMillis: number; memoryBytes: number }): Draft {
  return {
    num: {
      budgetCpu: b.cpuMillis, budgetMemory: b.memoryBytes, checkInterval: p.checkIntervalSec, cooldown: p.cooldownSec,
      suspendCpu: p.suspend.cpuAbovePercent, suspendMemory: p.suspend.memoryAvailableBelowPercent,
      suspendMemoryBytes: p.suspend.minAvailableMemoryBytes, psiMemory: p.suspend.psiMemorySomeAvg60, psiIo: p.suspend.psiIoFullAvg60,
      suspendSustained: p.suspend.sustainedSec, criticalMemory: p.critical.memoryAvailableBelowPercent,
      criticalMemoryBytes: p.critical.minAvailableMemoryBytes, recoveryCpu: p.recovery.cpuBelowPercent,
      recoveryMemory: p.recovery.memoryAvailableAbovePercent, recoverySustained: p.recovery.sustainedSec,
      startupInterval: p.recovery.startupIntervalSec, disk: p.disk.minFreeBytes,
    },
    flag: { enabled: p.enabled, autoSuspend: p.autoSuspend, autoResume: p.autoResume, forceStop: p.critical.forceStop },
  };
}

function fromDraft(d: Draft): { policy: ResourcePolicy; budget: { cpuMillis: number; memoryBytes: number } } {
  const n = d.num;
  return {
    policy: {
      enabled: d.flag.enabled, checkIntervalSec: n.checkInterval, cooldownSec: n.cooldown,
      autoSuspend: d.flag.autoSuspend, autoResume: d.flag.autoResume,
      suspend: { cpuAbovePercent: n.suspendCpu, memoryAvailableBelowPercent: n.suspendMemory, minAvailableMemoryBytes: n.suspendMemoryBytes,
        psiMemorySomeAvg60: n.psiMemory, psiIoFullAvg60: n.psiIo, sustainedSec: n.suspendSustained },
      critical: { memoryAvailableBelowPercent: n.criticalMemory, minAvailableMemoryBytes: n.criticalMemoryBytes, forceStop: d.flag.forceStop },
      recovery: { cpuBelowPercent: n.recoveryCpu, memoryAvailableAbovePercent: n.recoveryMemory, sustainedSec: n.recoverySustained,
        startupIntervalSec: n.startupInterval },
      disk: { minFreeBytes: n.disk },
    },
    budget: { cpuMillis: n.budgetCpu, memoryBytes: n.budgetMemory },
  };
}

/** What the machine has, for the ends of the size scales; undefined while unknown. */
interface Machine {
  threads?: number;
  memoryBytes?: number;
  diskBytes?: number;
}

/** A field's scale in its shown unit: the server's range (KIN-409 AC 1); sizes and CPUs end at the machine (see scaleEnd). */
function scaleOf(f: NumField, m: Machine, ...keep: number[]): Scale {
  const u = UNITS[f];
  const step = FINE[f] ?? STEP[u];
  const P = LIMITS.policy;
  if (u === "percent") return { min: P.percentMin, max: P.percentMax, step };
  if (u === "seconds") return { min: P.secondsMin, max: P.secondsMax, step };
  if (u === "cores") return { min: 0, max: scaleEnd(0, step, P.budgetCpuMillisMax / 1000, m.threads ?? FALLBACK.cores, ...keep), step };
  const hard = (f === "budgetMemory" ? P.budgetMemoryBytesMax : P.bytesMax) / GIB;
  const practical = f === "disk" ? (m.diskBytes ? m.diskBytes / GIB : FALLBACK.diskGib) : m.memoryBytes ? m.memoryBytes / GIB : FALLBACK.memoryGib;
  return { min: 0, max: scaleEnd(0, step, hard, practical, ...keep), step };
}

/** The form field a policy issue is shown at. */
const ISSUE_FIELD: Record<PolicyField, NumField | Flag> = {
  checkInterval: "checkInterval", suspendCpu: "suspendCpu", suspendMemory: "suspendMemory", suspendMemoryBytes: "suspendMemoryBytes",
  criticalMemory: "criticalMemory", criticalMemoryBytes: "criticalMemoryBytes", recoveryCpu: "recoveryCpu", recoveryMemory: "recoveryMemory",
  cooldown: "cooldown", budgetCpu: "budgetCpu", budgetMemory: "budgetMemory", enabled: "enabled", autoResume: "autoResume", forceStop: "forceStop",
  disk: "disk",
};
const isNum = (f: NumField | Flag): f is NumField => f in UNITS;

/** The fields under "Fine tuning": an error in one of them opens it. */
const TUNING = FIELDS.filter((f) => !BUDGET.includes(f));

const STANDARD = toDraft(defaultPolicy(), { cpuMillis: 0, memoryBytes: 0 });

/** Bytes in GiB, the unit of every size on this page. */
function useGib() {
  const { t, i18n } = useTranslation();
  return (bytes: number) => `${numberFormat(i18n.language, { maximumFractionDigits: 2 }).format(bytes / GIB)} ${t("ghPolicy.unitShort_gib")}`;
}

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
  const draft: Draft = { num: { ...initial.num, ...edit?.num }, flag: { ...initial.flag, ...edit?.flag } };
  const plan = useMemo(() => schedule.data && toPlan(schedule.data), [schedule.data]);
  const [planEdit, setPlanEdit] = useState<Partial<Plan> | null>(null);
  const planned = plan && { ...plan, ...planEdit };
  const parsed = fromDraft(draft);
  const issues: PolicyIssue[] = policyIssues(parsed.policy, parsed.budget);
  const warnings = issues.filter((i) => i.level === "warning");
  // A stored threshold that is only warned about is shown where it stands: the fine tuning opens at it.
  const [tuning, setTuning] = useState(() => policyIssues(current.policy, current.budget).some((i) => i.level === "warning" && isNum(ISSUE_FIELD[i.field]) && TUNING.includes(ISSUE_FIELD[i.field] as NumField)));
  const [tried, setTried] = useState(false);
  const [failed, setFailed] = useState<string[]>([]);
  const order = useMemo(() => [...FIELDS, "enabled", "autoResume", "forceStop"] as (NumField | Flag)[], []);
  const fe = useFieldErrors(order);
  const gib = useGib();

  const errors: Partial<Record<NumField | Flag, string>> = {};
  for (const i of issues.filter((x) => x.level === "error")) errors[ISSUE_FIELD[i.field]] ??= t(`ghPolicy.issue_${i.code}`);
  const policyDirty = JSON.stringify(draft) !== JSON.stringify(initial);
  const planDirty = JSON.stringify(planned) !== JSON.stringify(plan);
  const planErrors = planDirty && planned?.on ? scheduleIssues(planned.schedule).filter((i) => i.level === "error") : [];
  const sample = metrics.data && !metrics.data.stale ? metrics.data.metrics : null;
  const totalMemory = firstPositive(metrics.data?.hardware?.memoryBytes, metrics.data?.metrics?.memory?.totalBytes);
  const machine: Machine = {
    threads: firstPositive(metrics.data?.hardware?.threads, metrics.data?.metrics?.cpu?.cores),
    memoryBytes: totalMemory,
    diskBytes: Math.max(0, ...(metrics.data?.metrics?.filesystems ?? []).map((x) => x.totalBytes)) || undefined,
  };
  const margins = recoveryMargins(parsed.policy, totalMemory);

  const setNum = (f: NumField, v: number) => setEdit((e) => ({ num: { ...e?.num, [f]: v }, flag: { ...e?.flag } }));
  const setFlag = (f: Flag, v: boolean) => setEdit((e) => ({ num: { ...e?.num }, flag: { ...e?.flag, [f]: v } }));

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (save.isPending || saveSchedule.isPending) return;
    setTried(true);
    setFailed([]);
    const policyBad = blocking(issues);
    if ((policyDirty && policyBad) || planErrors.length) {
      if (TUNING.some((f) => errors[f])) setTuning(true); // a closed field cannot take the focus
      const form = e.currentTarget;
      fe.show(policyDirty ? errors : {});
      if (!policyDirty || !policyBad) queueMicrotask(() => focusSchedule(form));
      return;
    }
    // The server keeps the two apart: one that is refused does not undo the other, and stays in the form as set.
    const refused: string[] = [];
    if (policyDirty) {
      try {
        await save.mutateAsync(parsed);
        setEdit((now) => (now === edit ? null : now)); // what was changed meanwhile stays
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

  const shownError = (f: NumField | Flag) => (tried || policyDirty ? errors[f] : undefined);
  /** The use now that a threshold is measured against (fresh metrics only), in the field's shown unit. */
  const markerOf = (f: NumField): { value: number; label: string } | undefined => {
    const b = budget.data;
    if (f === "budgetCpu" && b) return { value: b.allocated.cpuMillis / 1000, label: t("ghPolicy.allocated") };
    if (f === "budgetMemory" && b) return { value: b.allocated.memoryBytes / GIB, label: t("ghPolicy.allocated") };
    if (!sample) return undefined;
    const mem = sample.memory;
    if ((f === "suspendCpu" || f === "recoveryCpu") && sample.cpu) return { value: sample.cpu.usagePercent, label: t("ghPolicy.now_cpu") };
    if ((f === "suspendMemory" || f === "criticalMemory" || f === "recoveryMemory") && mem && mem.totalBytes > 0)
      return { value: Math.round((mem.availableBytes / mem.totalBytes) * 1000) / 10, label: t("ghPolicy.now_memory") };
    if ((f === "suspendMemoryBytes" || f === "criticalMemoryBytes") && mem) return { value: mem.availableBytes / GIB, label: t("ghPolicy.now_memory") };
    if (f === "psiMemory" && sample.pressure?.memory) return { value: sample.pressure.memory.someAvg60, label: t("ghPolicy.now_pressure") };
    if (f === "psiIo" && sample.pressure?.io) return { value: sample.pressure.io.fullAvg60, label: t("ghPolicy.now_pressure") };
    return undefined;
  };
  const unitOf = (u: Unit) => (u === "percent" ? t("ui.units.percent") : u === "seconds" ? t("ui.units.seconds") : t(`ghPolicy.unitShort_${u}`));
  const num = (f: NumField, extra?: { hint?: string }) => {
    const u = UNITS[f];
    const n = numberFormat(lng, { maximumFractionDigits: 2 });
    const unit = unitOf(u);
    const words = (v: number) =>
      v === 0 && BUDGET.includes(f) ? t("ghPolicy.noLimit") : v === 0 && OFF_AT_ZERO.includes(f) ? t("ghPolicy.off") : `${n.format(v)} ${unit}`;
    const fallback = BUDGET.includes(f) ? 0 : shown(f, STANDARD.num[f]);
    const scale = scaleOf(f, machine, shown(f, initial.num[f]), fallback);
    const warning = warnings.find((w) => ISSUE_FIELD[w.field] === f);
    return (
      <div key={f} className="item" ref={(el) => fe.register(f)(el?.querySelector<HTMLElement>('input[type="range"]') ?? null)}>
        <Slider
          label={t(`ghPolicy.f_${f}`)}
          unit={unit}
          {...scale}
          value={shown(f, draft.num[f])}
          defaultValue={fallback}
          valueText={words}
          onChange={(v) => setNum(f, stored(f, f === "budgetMemory" ? budgetMemoryStop(v, shown(f, draft.num[f])) : v))}
          marker={markerOf(f)}
          hint={extra?.hint ?? t(`ghPolicy.unit_${u}`)}
          error={shownError(f)}
        />
        {warning && <p className="warning">{t(`ghPolicy.issue_${warning.code}`)}</p>}
      </div>
    );
  };
  const flag = (f: Flag) => (
    <Checkbox key={f} ref={fe.register(f)} checked={draft.flag[f]} onCheckedChange={(on) => setFlag(f, on)} note={t(`ghPolicy.flagHint_${f}`)} error={shownError(f)}>
      <strong>{t(`ghPolicy.flag_${f}`)}</strong>
    </Checkbox>
  );
  const errorCount = (policyDirty ? Object.keys(errors).length : 0) + planErrors.length;
  const dirty = policyDirty || planDirty;
  const standard = TUNING.every((f) => draft.num[f] === STANDARD.num[f]);
  const flagWarnings = warnings.filter((w) => !isNum(ISSUE_FIELD[w.field]));

  return (
    <form className="gh-policy" onSubmit={(e) => void submit(e)} noValidate aria-label={t("ghPolicy.formLabel")}>
      <FormAlert message={tried && errorCount ? t("form.summary", { count: errorCount }) : failed.join(" ") || undefined} />
      {flagWarnings.length > 0 && (
        <div className="warning gh-policy-warnings" aria-live="polite">
          <p>
            <strong>{t("ghPolicy.warningsTitle")}</strong>
          </p>
          <ul>
            {flagWarnings.map((w) => (
              <li key={w.code}>{t(`ghPolicy.issue_${w.code}`)}</li>
            ))}
          </ul>
        </div>
      )}
      <Card title={t("ghPolicy.budgetTitle")}>
        <p className="muted">{t("ghPolicy.budgetIntro")}</p>
        <div className="gh-budget">
          <div className="gh-sliders">
            {num("budgetCpu", { hint: t("ghPolicy.budgetHint_cores") })}
            {num("budgetMemory", { hint: t("ghPolicy.budgetHint_gib") })}
          </div>
          <BudgetFacts budget={budget.data} hwThreads={machine.threads} hwMemory={machine.memoryBytes} cpuMillis={parsed.budget.cpuMillis} memoryBytes={parsed.budget.memoryBytes} lng={lng} gib={gib} />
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
          <div className="gh-sliders">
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
          <div className="gh-sliders">
            {num("criticalMemory")}
            {num("criticalMemoryBytes")}
          </div>
        </Group>
        <Group title={t("ghPolicy.recoveryTitle")}>
          <p className="muted">{t("ghPolicy.recoveryIntro")}</p>
          <div className="gh-sliders">
            {num("recoveryCpu")}
            {num("recoveryMemory")}
            {num("recoverySustained")}
            {num("startupInterval")}
          </div>
          <Bands policy={parsed.policy} now={sample} totalMemory={totalMemory} gib={gib} />
          <Margins m={margins} lng={lng} gib={gib} />
        </Group>
        <Group title={t("ghPolicy.diskTitle")}>
          <div className="gh-sliders">{num("disk", { hint: t("ghPolicy.diskHint") })}</div>
        </Group>
        <Group title={t("ghPolicy.timingTitle")}>
          <div className="gh-sliders">
            {num("checkInterval")}
            {num("cooldown", { hint: t("ghPolicy.cooldownHint") })}
          </div>
        </Group>
        <Button
          variant="ghost"
          onClick={() => {
            // The thresholds go back to the defaults; the budget keeps what is set.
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

/** The server's size, what CI may use, what stays protected for its own applications, and how much is given out. */
function BudgetFacts(props: { budget?: NodeBudget; hwThreads?: number; hwMemory?: number; cpuMillis: number; memoryBytes: number; lng: string; gib: (b: number) => string }) {
  const { t } = useTranslation();
  const { budget: b, hwThreads, hwMemory, cpuMillis, memoryBytes, lng, gib } = props;
  const n = (v: number) => numberFormat(lng, { maximumFractionDigits: 2 }).format(v);
  const cpuProtected = hwThreads && cpuMillis > 0 ? Math.max(0, hwThreads - cpuMillis / 1000) : null;
  const memProtected = hwMemory && memoryBytes > 0 ? Math.max(0, hwMemory - memoryBytes) : null;
  const items: { key: string; label: string; value: ReactNode }[] = [
    {
      key: "size",
      label: t("ghPolicy.serverSize"),
      value: hwThreads || hwMemory ? t("ghPolicy.cpuMemory", { cpu: hwThreads ? n(hwThreads) : "—", memory: hwMemory ? gib(hwMemory) : "—" }) : "—",
    },
    {
      key: "protected",
      label: t("ghPolicy.protected"),
      value:
        cpuProtected === null && memProtected === null
          ? t("ghPolicy.protectedNone")
          : t("ghPolicy.cpuMemory", { cpu: cpuProtected === null ? "—" : n(cpuProtected), memory: memProtected === null ? "—" : gib(memProtected) }),
    },
  ];
  // What the runners are given against what they may have: the budget being set, else the machine (0: no limit).
  const cpuLimit = cpuMillis > 0 ? cpuMillis / 1000 : (hwThreads ?? null);
  const memLimit = memoryBytes > 0 ? memoryBytes : (hwMemory ?? null);
  const over = (hwThreads && cpuMillis / 1000 > hwThreads) || (hwMemory && memoryBytes > hwMemory);
  return (
    <div className="gh-budget-facts">
      <DescriptionList items={items} />
      {b && (
        <div className="gh-gauges">
          <LimitGauge label={t("ghPolicy.gauge_cpu")} value={b.allocated.cpuMillis / 1000} limit={cpuLimit} format={(v) => `${n(v)} ${t("ghPolicy.unitShort_cores")}`} size="compact" />
          <LimitGauge label={t("ghPolicy.gauge_memory")} value={b.allocated.memoryBytes} limit={memLimit} format={gib} size="compact" />
        </div>
      )}
      {over && <p className="warning">{t("ghPolicy.budgetOverHardware")}</p>}
      {b && ((cpuMillis > 0 && b.allocated.cpuMillis > cpuMillis) || (memoryBytes > 0 && b.allocated.memoryBytes > memoryBytes)) && (
        <p className="warning">{t("ghPolicy.budgetBelowAllocated")}</p>
      )}
    </div>
  );
}

/**
 * The hysteresis on one track each (KIN-409): where runners are suspended, where they come back and the band between,
 * in which nothing changes. The bands are drawn for the eye; the words under each track say the same.
 */
function Bands({ policy: p, now, totalMemory, gib }: { policy: ResourcePolicy; now: NodeMetricsSample | null; totalMemory?: number; gib: (b: number) => string }) {
  const { t, i18n } = useTranslation();
  const pct = (v: number) => numberFormat(i18n.language, { maximumFractionDigits: 1 }).format(v);
  const clamp = (v: number) => Math.min(100, Math.max(0, v));
  const cpuSuspend = p.suspend.cpuAbovePercent;
  const cpuResume = Math.min(p.recovery.cpuBelowPercent > 0 ? p.recovery.cpuBelowPercent : cpuSuspend, cpuSuspend);
  const memory = memoryBands(p, totalMemory);
  const memNow = now?.memory && now.memory.totalBytes > 0 ? (now.memory.availableBytes / now.memory.totalBytes) * 100 : null;
  const track = (bands: { from: number; to: number; tone: string }[], mark: number | null | undefined) => (
    <div className="gh-bands-track" aria-hidden="true">
      {bands.map((b) => (
        <span key={b.tone} className={`gh-band gh-band-${b.tone}`} style={{ left: `${clamp(b.from)}%`, width: `${Math.max(0, clamp(b.to) - clamp(b.from))}%` }} />
      ))}
      {mark !== null && mark !== undefined && Number.isFinite(mark) && <span className="gh-bands-now" style={{ left: `${clamp(mark)}%` }} />}
    </div>
  );
  return (
    <section className="gh-bands" aria-label={t("ghPolicy.bandsTitle")}>
      <h3>{t("ghPolicy.bandsTitle")}</h3>
      <div className="gh-bands-row">
        <p className="gh-bands-label">{t("ghPolicy.band_cpu")}</p>
        {cpuSuspend > 0 ? (
          <>
            {track([{ from: 0, to: cpuResume, tone: "resume" }, { from: cpuResume, to: cpuSuspend, tone: "hold" }, { from: cpuSuspend, to: 100, tone: "suspend" }], now?.cpu?.usagePercent)}
            <p className="muted small">{t("ghPolicy.band_cpuText", { resume: pct(cpuResume), suspend: pct(cpuSuspend) })}{now?.cpu ? ` ${t("ghPolicy.band_now", { value: pct(now.cpu.usagePercent) })}` : ""}</p>
          </>
        ) : (
          <p className="muted small">{t("ghPolicy.marginCpuOff")}</p>
        )}
      </div>
      <div className="gh-bands-row">
        <p className="gh-bands-label">{t("ghPolicy.band_memory")}</p>
        {memory.kind === "percent" ? (
          <>
            {track(
              [
                { from: 0, to: memory.critical, tone: "critical" },
                { from: memory.critical, to: memory.suspend, tone: "suspend" },
                { from: memory.suspend, to: memory.resume, tone: "hold" },
                { from: memory.resume, to: 100, tone: "resume" },
              ],
              memNow,
            )}
            <p className="muted small">
              {t("ghPolicy.band_memoryText", { critical: pct(memory.critical), suspend: pct(memory.suspend), resume: pct(memory.resume) })}
              {memNow !== null ? ` ${t("ghPolicy.band_now", { value: pct(memNow) })}` : ""}
            </p>
          </>
        ) : memory.kind === "bytes" ? (
          <p className="muted small">{t("ghPolicy.band_memoryBytes", { critical: gib(memory.critical), suspend: gib(memory.suspend), resume: gib(memory.resume) })}</p>
        ) : (
          <p className="muted small">{t("ghPolicy.band_memoryOff")}</p>
        )}
      </div>
    </section>
  );
}

/** The recovery thresholds the governor really uses: the hysteresis keeps a band between suspend and resume. */
function Margins({ m, lng, gib }: { m: ReturnType<typeof recoveryMargins>; lng: string; gib: (b: number) => string }) {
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
                suspend: gib(m.memory.suspendBytes),
                recovery: gib(m.memory.recoveryBytes),
              })
            : t("ghPolicy.marginMemoryRule")}
        </li>
        <li>{m.diskBytes > 0 ? t("ghPolicy.marginDisk", { value: gib(m.diskBytes) }) : t("ghPolicy.marginDiskOff")}</li>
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
      <RadioGroup legend={t("ghPolicy.whenRun")} name="sched" value={value.on ? "schedule" : "always"} onValueChange={(v) => onChange({ on: v === "schedule" })}>
        <Radio value="always">{t("ghPolicy.alwaysOn")}</Radio>
        <Radio value="schedule">{t("ghPolicy.onSchedule")}</Radio>
      </RadioGroup>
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
