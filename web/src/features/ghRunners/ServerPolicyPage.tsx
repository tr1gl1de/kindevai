import { useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { NodeBudget, NodePolicy, NodeSchedule, OnBoot, ResourcePolicy, Runner, Schedule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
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
import { budgetMemoryStop, CORE_STEP, FALLBACK, firstPositive, GIB, GIB_STEP, LIMITS, scaleEnd } from "./limits";
import { blocking, changedPolicy, defaultPolicy, ownSettings, pauses, policyIssues, triggers, type OwnSetting, type PolicyChange, type PolicyIssue } from "./policy";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";
import { numberFormat } from "../../ui/intl";
import { useRunner } from "../runners/api";
import { useNodeBudget, useNodeMetrics, useNodePolicy } from "../servers/api";
import { Disclosure } from "../../ui/Disclosure";
import "./ghRunners.css";

/**
 * Owner-only (KIN-220, KIN-A-30 §14.5, KIN-587): what CI may take of the machine, whether its runners pause under load,
 * and when they may run (KIN-276). The Resource Governor's thresholds have no fields: they stay as stored, "Advanced"
 * says which differ from the standard ones and can return them.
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
      <PolicyForm runner={runner.data} current={policy.data} reload={policy.refetch} schedule={schedule} />
    </UnsavedChangesGuard>
  );
}

type BudgetField = "budgetCpu" | "budgetMemory";
const BUDGET: BudgetField[] = ["budgetCpu", "budgetMemory"];
/** Only what the Owner changed: the rest follows the server, so saving never puts old values back over new ones. */
type Edit = PolicyChange & Partial<Record<BudgetField, number>> & {
  /** The stored thresholds the Owner saw when confirming the restore: others since then are asked about again. */
  confirmed?: string;
};
const thresholdsOf = (p: ResourcePolicy) => JSON.stringify(ownSettings(p));

/** The stored policy and budget with the Owner's changes on them. */
function merged(current: NodePolicy, edit: Edit) {
  return {
    policy: changedPolicy(current.policy, edit),
    budget: { cpuMillis: edit.budgetCpu ?? current.budget.cpuMillis, memoryBytes: edit.budgetMemory ?? current.budget.memoryBytes },
  };
}

/** What is still to save after `sent` went through: what was changed meanwhile stays. */
function unsent(now: Edit, sent: Edit): Edit {
  return Object.fromEntries(Object.entries(now).filter(([k, v]) => v !== sent[k as keyof Edit])) as Edit;
}

/** The server's reasons for refusing the policy's values (protocol.ResourcePolicy.Validate), in the page's words. */
const REFUSED = {
  "policy: checkIntervalSec": "issue_checkInterval",
  "policy: percent": "issue_percentRange",
  "policy: seconds": "issue_secondsRange",
  "policy: bytes": "issue_bytesRange",
  "policy: thresholds out of order": "refusedOrder",
} as const;

/** Bytes in GiB, the unit of every size on this page. */
function useGib() {
  const { t, i18n } = useTranslation();
  return (bytes: number) => `${numberFormat(i18n.language, { maximumFractionDigits: 2 }).format(bytes / GIB)} ${t("ghPolicy.unitShort_gib")}`;
}

/** Which words a 0 takes: governor/domain reads a missing return threshold as the pause threshold, where there is one. */
function zeroKey(key: OwnSetting["key"], { suspend: s }: ResourcePolicy) {
  if (key === "recoveryCpu" && s.cpuAbovePercent > 0) return "recoveryCpuAtPause" as const;
  if (key === "recoveryMemory" && (s.memoryAvailableBelowPercent > 0 || s.minAvailableMemoryBytes > 0)) return "recoveryMemoryAtPause" as const;
  return key === "autoResume" ? null : key;
}

/** A value of a setting without a field, in words (`value`) and as a part of the closed summary (`short`). */
function useSettingText() {
  const { t, i18n } = useTranslation();
  const gib = useGib();
  const number = (v: number) => numberFormat(i18n.language, { maximumFractionDigits: 2 }).format(v);
  // A value and its unit never part at the end of a line.
  const tied = (words: string) => words.replaceAll(" ", "\u00a0");
  const words = (unit: OwnSetting["unit"], v: number) => {
    if (unit === "yesNo") return t(v ? "ghPolicy.yes" : "ghPolicy.no");
    return tied(unit === "bytes" ? gib(v) : `${number(v)} ${t(`ui.units.${unit}`)}`);
  };
  /** What a 0 names besides: the pause threshold it falls back to, or the interval the governor takes instead. */
  const at = (key: OwnSetting["key"], p: ResourcePolicy) =>
    key === "recoveryCpu" ? words("percent", p.suspend.cpuAbovePercent) : words("seconds", defaultPolicy().checkIntervalSec);
  return {
    value: ({ key, unit }: OwnSetting, v: number, p: ResourcePolicy) => {
      const zero = v === 0 ? zeroKey(key, p) : null;
      return zero ? t(`ghPolicy.zero_${zero}`, { at: at(key, p) }) : words(unit, v);
    },
    short: ({ key, unit, value }: OwnSetting, p: ResourcePolicy) => {
      const zero = value === 0 ? zeroKey(key, p) : null;
      return zero ? t(`ghPolicy.shortZero_${zero}`, { at: at(key, p) }) : t(`ghPolicy.short_${key}`, { value: words(unit, value) });
    },
  };
}

interface FormProps {
  runner: Runner;
  current: NodePolicy;
  reload: ReturnType<typeof useNodePolicy>["refetch"];
  schedule: ReturnType<typeof useNodeSchedule>;
}

function PolicyForm({ runner, current, reload, schedule }: FormProps) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const notify = useNotify();
  const save = useSetResourcePolicy(runner.id);
  const saveSchedule = useSetNodeSchedule(runner.id);
  const metrics = useNodeMetrics(runner.id);
  const budget = useNodeBudget(runner.id);
  const [edit, setEdit] = useState<Edit>({});
  const draft = merged(current, edit);
  const plan = useMemo(() => schedule.data && toPlan(schedule.data), [schedule.data]);
  const [planEdit, setPlanEdit] = useState<Partial<Plan> | null>(null);
  const planned = plan && { ...plan, ...planEdit };
  const issues: PolicyIssue[] = policyIssues(draft.policy, draft.budget);
  const [tried, setTried] = useState(false);
  const [failed, setFailed] = useState<string[]>([]);
  const [refusedValue, setRefusedValue] = useState<string>();
  const [open, setOpen] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [saving, setSaving] = useState(false);
  const restore = useRef<HTMLButtonElement>(null);
  const fe = useFieldErrors(BUDGET);
  const gib = useGib();
  const settingText = useSettingText();

  const errors: Partial<Record<BudgetField, string>> = {};
  let hiddenError: string | undefined;
  for (const i of issues.filter((x) => x.level === "error")) {
    if (i.field === "budgetCpu" || i.field === "budgetMemory") errors[i.field] ??= t(`ghPolicy.issue_${i.code}`);
    else hiddenError ??= t(`ghPolicy.issue_${i.code}`);
  }
  const problem = hiddenError ?? refusedValue;
  const policyDirty = JSON.stringify(draft) !== JSON.stringify(merged(current, {}));
  const planDirty = JSON.stringify(planned) !== JSON.stringify(plan);
  const planErrors = planDirty && planned?.on ? scheduleIssues(planned.schedule).filter((i) => i.level === "error") : [];
  const dirty = policyDirty || planDirty;
  const own = ownSettings(draft.policy);
  // What a restore replaces: the values the machine holds now.
  const replaced = ownSettings(current.policy);
  const restored = !!edit.standard && policyDirty;
  const totalMemory = firstPositive(metrics.data?.hardware?.memoryBytes, metrics.data?.metrics?.memory?.totalBytes);
  const threads = firstPositive(metrics.data?.hardware?.threads, metrics.data?.metrics?.cpu?.cores);

  function refuse(reason: string) {
    setFailed([t("ghPolicy.policyNotSaved", { reason: `${reason} ${t("ghPolicy.restoreHint")}` })]);
    setOpen(true); // a closed part cannot take the focus
    queueMicrotask(() => restore.current?.focus());
  }

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (saving) return;
    setTried(true);
    setFailed([]);
    setRefusedValue(undefined);
    if ((policyDirty && blocking(issues)) || planErrors.length) {
      const form = e.currentTarget;
      if (policyDirty && hiddenError) refuse(hiddenError);
      fe.show(policyDirty ? errors : {});
      if (!policyDirty || !blocking(issues)) queueMicrotask(() => focusSchedule(form));
      return;
    }
    setSaving(true);
    // The server keeps the two apart: one that is refused does not undo the other, and stays in the form as set.
    const refused: string[] = [];
    let hidden: string | undefined;
    if (policyDirty) {
      try {
        // Both writes replace everything: the changes go on what the server holds now, not on what was read earlier.
        const fresh = await reload();
        if (fresh.isError || !fresh.data) throw fresh.error;
        const held = fresh.data.policy;
        if (edit.standard && ownSettings(held).length && thresholdsOf(held) !== edit.confirmed) {
          setEdit((was) => ({ ...was, standard: undefined, confirmed: undefined }));
          setFailed([t("ghPolicy.policyNotSaved", { reason: t("ghPolicy.changedSince") })]);
          setConfirming(true);
          setSaving(false);
          return;
        }
        await save.mutateAsync(merged(fresh.data, edit));
        setEdit((now) => unsent(now, edit));
      } catch (err) {
        if (isApiError(err, "validation") && err.field === "policy") {
          hidden = t(`ghPolicy.${REFUSED[err.detail as keyof typeof REFUSED] ?? "refusedValue"}`);
        } else {
          refused.push(t("ghPolicy.policyNotSaved", { reason: isApiError(err, "validation") ? t("ghPolicy.issue_budgetRange") : errorMessage(t, err) }));
        }
      }
    }
    if (planDirty) {
      try {
        const fresh = await schedule.refetch();
        if (fresh.isError || !fresh.data) throw fresh.error;
        const next = { ...toPlan(fresh.data), ...planEdit };
        await saveSchedule.mutateAsync({ schedule: next.on ? next.schedule : null, onBoot: next.onBoot });
        setPlanEdit((now) => (now === planEdit ? null : now));
      } catch (err) {
        refused.push(t("ghPolicy.scheduleNotSaved", { reason: isApiError(err, "validation") ? t("ghSchedule.refused") : errorMessage(t, err) }));
      }
    }
    setSaving(false);
    if (hidden) {
      setRefusedValue(hidden);
      refuse(hidden);
      setFailed((f) => [...f, ...refused]);
      return;
    }
    if (refused.length === 1 && policyDirty && planDirty) refused.push(t("ghPolicy.restSaved"));
    setFailed(refused);
    if (refused.length === 0) {
      setTried(false);
      if (dirty) notify(t("ghPolicy.saved"));
    }
  }

  /** What the closed "Advanced" says: whether the standard values are in force, and which are not. */
  function summary() {
    if (problem) return t("ghPolicy.advancedProblem");
    if (restored) return t("ghPolicy.standardPending");
    if (!own.length) return t("ghPolicy.standard");
    const named = own.slice(0, 2).map((s) => settingText.short(s, draft.policy)).join(", ");
    return t(own.length > 2 ? "ghPolicy.ownMore" : "ghPolicy.own", { values: named, count: own.length - 2 });
  }

  const slider = (f: BudgetField) => {
    const cpu = f === "budgetCpu";
    const scale = cpu ? 1000 : GIB;
    const step = cpu ? CORE_STEP : GIB_STEP;
    const max = cpu ? LIMITS.policy.budgetCpuMillisMax / 1000 : LIMITS.policy.budgetMemoryBytesMax / GIB;
    const practical = cpu ? (threads ?? FALLBACK.cores) : totalMemory ? totalMemory / GIB : FALLBACK.memoryGib;
    const stored = cpu ? current.budget.cpuMillis : current.budget.memoryBytes;
    const value = (cpu ? draft.budget.cpuMillis : draft.budget.memoryBytes) / scale;
    const unit = t(cpu ? "ghPolicy.unitShort_cores" : "ghPolicy.unitShort_gib");
    const n = numberFormat(lng, { maximumFractionDigits: 2 });
    return (
      <div key={f} className="item" ref={(el) => fe.register(f)(el?.querySelector<HTMLElement>('input[type="range"]') ?? null)}>
        <Slider
          label={t(`ghPolicy.f_${f}`)}
          unit={unit}
          min={0}
          max={scaleEnd(0, step, max, practical, stored / scale)}
          step={step}
          value={value}
          defaultValue={0}
          valueText={(v) => `${n.format(v)} ${unit}`}
          zero={t("ghPolicy.noLimit")}
          onChange={(v) => setEdit((e) => ({ ...e, [f]: Math.round((cpu ? v : budgetMemoryStop(v, value)) * scale) }))}
          marker={budget.data && { value: (cpu ? budget.data.allocated.cpuMillis : budget.data.allocated.memoryBytes) / scale, label: t("ghPolicy.allocated") }}
          error={tried || policyDirty ? errors[f] : undefined}
        />
      </div>
    );
  };

  const pause = pauses(draft.policy);
  // The governor kills a job only while it may suspend, and only below the critical level.
  const { critical } = draft.policy;
  const forceNote = !pause ? "ghPolicy.forceStopInactive"
    : critical.memoryAvailableBelowPercent > 0 || critical.minAvailableMemoryBytes > 0 ? "ghPolicy.forceStopNote" : "ghPolicy.forceStopNoCritical";
  const errorCount = (policyDirty ? Object.keys(errors).length : 0) + planErrors.length;
  const thresholdWarnings = issues.filter((i) => i.level === "warning");
  const d = defaultPolicy();

  return (
    <form className="gh-policy" onSubmit={(e) => void submit(e)} noValidate aria-label={t("ghPolicy.formLabel")}>
      <FormAlert message={tried && errorCount ? t("form.summary", { count: errorCount }) : failed.join(" ") || undefined} />
      <Card flat title={t("ghPolicy.budgetTitle")}>
        <p className="muted">{t("ghPolicy.budgetIntro")}</p>
        <div className="gh-budget">
          <div className="gh-budget-limits">{BUDGET.map(slider)}</div>
          <BudgetFacts budget={budget.data} hwThreads={threads} hwMemory={totalMemory} cpuMillis={draft.budget.cpuMillis} memoryBytes={draft.budget.memoryBytes} gib={gib} />
        </div>
      </Card>
      <Card flat title={t("ghPolicy.loadTitle")}>
        <Checkbox
          checked={pause}
          onCheckedChange={(on) => setEdit((e) => ({ ...e, pause: on === pauses(current.policy) ? undefined : on }))}
          note={t(!pause ? "ghPolicy.pauseOff" : !triggers(draft.policy) ? "ghPolicy.pauseNoTrigger" : draft.policy.autoResume ? "ghPolicy.pauseOn" : "ghPolicy.pauseStays")}
        >
          <strong>{t("ghPolicy.pause")}</strong>
        </Checkbox>
        {/* Killing running jobs is never offered; one switched on before stays in view until it is off. */}
        {current.policy.critical.forceStop && (
          <Checkbox checked={draft.policy.critical.forceStop} onCheckedChange={(on) => setEdit((e) => ({ ...e, forceStopOff: !on }))} note={t(forceNote)}>
            <strong>{t("ghPolicy.forceStop")}</strong>
          </Checkbox>
        )}
      </Card>
      <Card flat title={t("ghPolicy.scheduleTitle")}>
        {planned ? (
          <PlanFields value={planned} onChange={(patch) => setPlanEdit((p) => ({ ...p, ...patch }))} showErrors={tried} />
        ) : schedule.isError ? (
          <ErrorState message={errorMessage(t, schedule.error)} onRetry={() => void schedule.refetch()} />
        ) : (
          <Skeleton lines={4} />
        )}
      </Card>
      <Disclosure variant="section" className="gh-advanced-policy" open={open} onOpenChange={setOpen} title={t("ghPolicy.advanced")} headingLevel={2} meta={summary()}>
        {problem && <p className="warning">{problem}</p>}
        <p>{t("ghPolicy.advancedIntro")}</p>
        {own.length ? (
          <ul>
            {own.map((s) => (
              <li key={s.key}>{t("ghPolicy.ownLine", { name: t(`ghPolicy.own_${s.key}`), value: settingText.value(s, s.value, draft.policy), standard: settingText.value(s, s.standard, defaultPolicy()) })}</li>
            ))}
          </ul>
        ) : (
          <p className="muted">
            {t("ghPolicy.standardRule", {
              cpu: d.suspend.cpuAbovePercent, memory: d.suspend.memoryAvailableBelowPercent, held: d.suspend.sustainedSec,
              resumeCpu: d.recovery.cpuBelowPercent, resumeMemory: d.recovery.memoryAvailableAbovePercent, resumeHeld: d.recovery.sustainedSec,
            })}
          </p>
        )}
        {thresholdWarnings.map((w) => (
          <p key={w.code} className="warning">{t(`ghPolicy.issue_${w.code}`)}</p>
        ))}
        {(own.length > 0 || problem) && (
          <Button ref={restore} onClick={() => setConfirming(true)}>
            {t("ghPolicy.restore")}
          </Button>
        )}
      </Disclosure>
      {confirming && (
        <ConfirmDialog
          title={t("ghPolicy.restoreTitle")}
          text={t("ghPolicy.restoreText")}
          confirmLabel={t("ghPolicy.restoreConfirm")}
          cancelLabel={t("users.cancel")}
          onCancel={() => setConfirming(false)}
          onConfirm={() => {
            setConfirming(false);
            setEdit((e) => ({ ...e, standard: true, confirmed: thresholdsOf(current.policy) }));
            setRefusedValue(undefined);
            setFailed([]);
          }}
        >
          {replaced.length > 0 && (
            <ul className="gh-confirm-list">
              {replaced.map((s) => (
                <li key={s.key}>{`${t(`ghPolicy.own_${s.key}`)}: ${settingText.value(s, s.value, current.policy)} → ${settingText.value(s, s.standard, defaultPolicy())}`}</li>
              ))}
            </ul>
          )}
        </ConfirmDialog>
      )}
      {/* In view from anywhere on the page while there is something to save. */}
      <FormFooter dirty={dirty} saving={saving} label={t("ghPolicy.save")} sticky={dirty} />
    </form>
  );
}

/** The server's size, what CI may use, what stays protected for its own applications, and how much is given out. */
function BudgetFacts(props: { budget?: NodeBudget; hwThreads?: number; hwMemory?: number; cpuMillis: number; memoryBytes: number; gib: (b: number) => string }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const { budget: b, hwThreads, hwMemory, cpuMillis, memoryBytes, gib } = props;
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
