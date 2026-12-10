import { useId, useMemo, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { NodeBudget, NodePolicy, NodeSchedule, OnBoot, ResourcePolicy, Runner, Schedule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { DescriptionList } from "../../ui/DescriptionList";
import { ErrorState, FormAlert, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { SelectField, TextField } from "../../ui/Field";
import { FormFooter } from "../../ui/FormFooter";
import { formatBytes } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { Intro } from "../../ui/Intro";
import { useNotify } from "../../ui/notify";
import { Skeleton } from "../../ui/Skeleton";
import { UnsavedChangesGuard } from "../../ui/unsaved";
import { useNodeSchedule, useSetNodeSchedule, useSetResourcePolicy } from "./api";
import { blocking, defaultPolicy, policyIssues, recoveryMargins, type PolicyField, type PolicyIssue } from "./policy";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";
import { useRunner } from "../runners/api";
import { useNodeBudget, useNodeMetrics, useNodePolicy } from "../servers/api";
import "./ghRunners.css";

/**
 * Owner-only (KIN-220, KIN-A-30 §14.5): the server's Resource Governor policy, its CI budget (what is left stays
 * protected for the server's own applications) and its schedule with the boot policy. Errors the server would refuse
 * block saving; conflicting but allowed settings are warned about; the recovery margins the governor adds are shown.
 */
export function ServerPolicyPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const runner = useRunner(id);
  const policy = useNodePolicy(id);
  const back = { to: `/servers/${encodeURIComponent(id)}?tab=policies`, label: t("ghPolicy.back") };
  if (runner.isPending || policy.isPending) return <PageSkeleton back={back} title={t("ghPolicy.title")} />;
  if (isApiError(runner.error, "not_found")) return <PageError title={t("ghPolicy.title")} back={back} message={t("servers.notFoundText")} />;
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
      <p className="breadcrumbs">
        <Link to={back.to}>{back.label}</Link>
      </p>
      <PageHeading>{t("ghPolicy.heading", { name: runner.data.hostname })}</PageHeading>
      <Intro text={t("ghPolicy.intro")} more={t("ghPolicy.introMore")} />
      <PolicyForm runner={runner.data} current={policy.data} />
      <ScheduleSection nodeId={id} />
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

function PolicyForm({ runner, current }: { runner: Runner; current: NodePolicy }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const notify = useNotify();
  const save = useSetResourcePolicy(runner.id);
  const metrics = useNodeMetrics(runner.id);
  const budget = useNodeBudget(runner.id);
  const initial = useMemo(() => toDraft(current.policy, current.budget), [current]);
  const [draft, setDraft] = useState<Draft>(initial);
  const [tried, setTried] = useState(false);
  const [formError, setFormError] = useState<string>();
  const order = useMemo(() => [...FIELDS, "enabled", "autoResume", "forceStop"] as (NumField | Flag)[], []);
  const fe = useFieldErrors(order);

  const parsed = fromDraft(draft);
  const notNumbers = FIELDS.filter((f) => Number.isNaN(read(draft, f)));
  const issues: PolicyIssue[] = notNumbers.length ? [] : policyIssues(parsed.policy, parsed.budget);
  const errors: Partial<Record<NumField | Flag, string>> = {};
  for (const f of notNumbers) errors[f] = t(`ghPolicy.err_number_${UNITS[f]}`);
  for (const i of issues.filter((x) => x.level === "error")) errors[ISSUE_FIELD[i.field]] ??= t(`ghPolicy.issue_${i.code}`);
  const warnings = issues.filter((i) => i.level === "warning");
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial);
  const totalMemory = metrics.data?.hardware?.memoryBytes ?? metrics.data?.metrics?.memory?.totalBytes;
  const margins = recoveryMargins(parsed.policy, totalMemory);

  const setNum = (f: NumField, v: string) => setDraft((d) => ({ ...d, num: { ...d.num, [f]: v } }));
  const setFlag = (f: Flag, v: boolean) => setDraft((d) => ({ ...d, flag: { ...d.flag, [f]: v } }));

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTried(true);
    setFormError(undefined);
    if (notNumbers.length || blocking(issues)) {
      fe.show(errors);
      return;
    }
    try {
      const v = await save.mutateAsync(parsed);
      setDraft(toDraft(v.policy, v.budget));
      setTried(false);
      notify(t("ghPolicy.saved"));
    } catch (err) {
      setFormError(isApiError(err, "validation") ? t("ghPolicy.refused") : errorMessage(t, err));
    }
  }

  const shown = (f: NumField | Flag) => (tried || dirty ? errors[f] : undefined);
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
      <input type="checkbox" checked={draft.flag[f]} onChange={(e) => setFlag(f, e.target.checked)} />
      <span>
        <strong>{t(`ghPolicy.flag_${f}`)}</strong>
        <span className="muted small gh-block">{t(`ghPolicy.flagHint_${f}`)}</span>
        {shown(f) && <span className="field-error gh-block">{shown(f)}</span>}
      </span>
    </label>
  );
  const errorCount = Object.keys(errors).length;

  return (
    <form className="gh-policy" onSubmit={(e) => void submit(e)} noValidate aria-label={t("ghPolicy.formLabel")}>
      <FormAlert message={tried && errorCount ? t("form.summary", { count: errorCount }) : formError} />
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
        <div className="gh-fields">
          {num("budgetCpu", { hint: t("ghPolicy.budgetHint_cores") })}
          {num("budgetMemory", { hint: t("ghPolicy.budgetHint_gb") })}
        </div>
        <BudgetFacts budget={budget.data} hwThreads={metrics.data?.hardware?.threads} hwMemory={totalMemory} cpuMillis={parsed.budget.cpuMillis} memoryBytes={parsed.budget.memoryBytes} lng={lng} />
      </Card>
      <Card title={t("ghPolicy.autoTitle")}>
        <div className="gh-flags">
          {flag("enabled")}
          {flag("autoSuspend")}
          {flag("autoResume")}
        </div>
        <div className="gh-fields">
          {num("checkInterval")}
          {num("cooldown", { hint: t("ghPolicy.cooldownHint") })}
        </div>
      </Card>
      <Card title={t("ghPolicy.suspendTitle")}>
        <p className="muted">{t("ghPolicy.suspendIntro")}</p>
        <div className="gh-fields">
          {num("suspendCpu")}
          {num("suspendMemory", { hint: t("ghPolicy.memoryPercentHint") })}
          {num("suspendMemoryBytes", { hint: t("ghPolicy.memoryBytesHint") })}
          {num("psiMemory", { hint: t("ghPolicy.psiHint") })}
          {num("psiIo", { hint: t("ghPolicy.psiHint") })}
          {num("suspendSustained")}
        </div>
      </Card>
      <Card title={t("ghPolicy.criticalTitle")}>
        <p className="muted">{t("ghPolicy.criticalIntro")}</p>
        <div className="gh-fields">
          {num("criticalMemory")}
          {num("criticalMemoryBytes")}
        </div>
        <div className="gh-flags">{flag("forceStop")}</div>
      </Card>
      <Card title={t("ghPolicy.recoveryTitle")}>
        <p className="muted">{t("ghPolicy.recoveryIntro")}</p>
        <div className="gh-fields">
          {num("recoveryCpu")}
          {num("recoveryMemory")}
          {num("recoverySustained")}
          {num("startupInterval")}
        </div>
        {!notNumbers.length && <Margins m={margins} lng={lng} />}
      </Card>
      <Card title={t("ghPolicy.diskTitle")}>
        <div className="gh-fields">{num("disk", { hint: t("ghPolicy.diskHint") })}</div>
      </Card>
      <FormFooter dirty={dirty} saving={save.isPending} label={t("ghPolicy.save")}>
        <Button
          variant="ghost"
          onClick={() => {
            // The thresholds go back to the defaults; the budget keeps what is typed.
            const d = toDraft(defaultPolicy(), { cpuMillis: 0, memoryBytes: 0 });
            setDraft({
              ...d,
              num: { ...d.num, budgetCpu: draft.num.budgetCpu, budgetMemory: draft.num.budgetMemory },
              exact: { ...d.exact, budgetCpu: draft.exact.budgetCpu, budgetMemory: draft.exact.budgetMemory },
            });
          }}
        >
          {t("ghPolicy.resetDefaults")}
        </Button>
      </FormFooter>
    </form>
  );
}

/** The server's size, what CI may use, what stays protected for its own applications, and what is still free. */
function BudgetFacts(props: { budget?: NodeBudget; hwThreads?: number; hwMemory?: number; cpuMillis: number; memoryBytes: number; lng: string }) {
  const { t } = useTranslation();
  const { budget: b, hwThreads, hwMemory, cpuMillis, memoryBytes, lng } = props;
  const n = (v: number) => new Intl.NumberFormat(lng, { maximumFractionDigits: 2 }).format(v);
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
  const n = (v: number) => new Intl.NumberFormat(lng, { maximumFractionDigits: 1 }).format(v);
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

/** The server's schedule (none: always on) and what its runners do after the host boots. */
function ScheduleSection({ nodeId }: { nodeId: string }) {
  const { t } = useTranslation();
  const q = useNodeSchedule(nodeId);
  return (
    <Card title={t("ghPolicy.scheduleTitle")} className="page-section">
      {q.isPending ? (
        <Skeleton lines={4} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <ScheduleForm nodeId={nodeId} current={q.data} />
      )}
    </Card>
  );
}

const ON_BOOT: OnBoot[] = ["respect_policy", "resume", "stay_off"];

function ScheduleForm({ nodeId, current }: { nodeId: string; current: NodeSchedule }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSetNodeSchedule(nodeId);
  const initial = useMemo(
    () => ({ on: !!current.schedule, schedule: current.schedule ?? { timezone: browserTimezone(), windows: [newWindow()] }, onBoot: current.onBoot || "respect_policy" }),
    [current],
  );
  const [draft, setDraft] = useState<{ on: boolean; schedule: Schedule; onBoot: OnBoot }>(initial);
  const [tried, setTried] = useState(false);
  const [error, setError] = useState<string>();
  const issues = draft.on ? scheduleIssues(draft.schedule) : [];
  const errors = issues.filter((i) => i.level === "error");
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTried(true);
    setError(undefined);
    if (errors.length) return;
    try {
      const v = await save.mutateAsync({ schedule: draft.on ? draft.schedule : null, onBoot: draft.onBoot });
      setDraft({ on: !!v.schedule, schedule: v.schedule ?? draft.schedule, onBoot: v.onBoot || "respect_policy" });
      setTried(false);
      notify(t("ghPolicy.scheduleSaved"));
    } catch (err) {
      setError(isApiError(err, "validation") ? t("ghSchedule.refused") : errorMessage(t, err));
    }
  }

  return (
    <form onSubmit={(e) => void submit(e)} noValidate aria-label={t("ghPolicy.scheduleTitle")} className="gh-schedule-form">
      <FormAlert message={tried && errors.length ? t("form.summary", { count: errors.length }) : error} />
      <fieldset className="gh-radios">
        <legend>{t("ghPolicy.whenRun")}</legend>
        <label>
          <input type="radio" name="sched" checked={!draft.on} onChange={() => setDraft({ ...draft, on: false })} />
          {t("ghPolicy.alwaysOn")}
        </label>
        <label>
          <input type="radio" name="sched" checked={draft.on} onChange={() => setDraft({ ...draft, on: true })} />
          {t("ghPolicy.onSchedule")}
        </label>
      </fieldset>
      {draft.on && (
        <>
          <ScheduleEditor value={draft.schedule} onChange={(s) => setDraft({ ...draft, schedule: s })} issues={issues} showErrors={tried} />
          {issues.some((i) => i.code === "never") && <p className="warning">{t("ghSchedule.warn_never")}</p>}
        </>
      )}
      <SelectField
        label={t("ghPolicy.onBoot")}
        hint={t(`ghPolicy.onBootHint_${draft.onBoot}`)}
        value={draft.onBoot}
        onChange={(e) => setDraft({ ...draft, onBoot: e.target.value as OnBoot })}
      >
        {ON_BOOT.map((o) => (
          <option key={o} value={o}>
            {t(`ghPolicy.onBoot_${o}`)}
          </option>
        ))}
      </SelectField>
      <ScheduleNotes />
      <FormFooter dirty={dirty} saving={save.isPending} label={t("ghPolicy.saveSchedule")} />
    </form>
  );
}
