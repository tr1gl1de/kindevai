import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerUpdate, NodeBudget, Schedule, Weekday } from "../../api/types";
import { Section } from "../../ui/Card";
import { Radio, RadioGroup } from "../../ui/Choice";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { Disclosure } from "../../ui/Disclosure";
import { FormAlert } from "../../ui/feedback";
import { FormFooter } from "../../ui/FormFooter";
import { numberFormat } from "../../ui/intl";
import { LimitGauge } from "../../ui/LimitGauge";
import { useNotify } from "../../ui/notify";
import { Slider } from "../../ui/Slider";
import { useSaveQueue } from "../../ui/useSaveQueue";
import { useNodeBudget, useNodeMetrics } from "../servers/api";
import { useNodeSchedule, useSetGHRunnerSchedule, useUpdateGHRunner } from "./api";
import { cores } from "./model";
import { DEFAULT_DRAIN_MINUTES } from "./deploy";
import { FALLBACK, firstPositive, formatGib, fromCores, fromGib, GIB, GIB_STEP, LIMITS, runnerCpuScale, scaleEnd, toCores, toGib } from "./limits";
import { opErrorMessage, waitText } from "./parts";
import { browserTimezone, newWindow, scheduleIssues, sortDays, WEEKDAYS } from "./schedule";
import { ScheduleEditor, ScheduleNotes } from "./ScheduleEditor";

const RISK = { dind: "dind_privileged", isolated: "isolated_no_docker", "host-socket": "host_socket_root" } as const;
type Mode = keyof typeof RISK;
const isMode = (m: string): m is Mode => m in RISK;

/** KIN-217/220: the runner's Docker mode risk (host-socket: no resource guarantee, root on the server). */
export function DockerRisk({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  if (!isMode(r.dockerMode)) return null;
  const danger = r.dockerMode === "host-socket" || !r.resourceGuarantee;
  return (
    <div className={danger ? "warning gh-risk" : "muted gh-risk"}>
      <p>{t(`ghRunners.risk_${RISK[r.dockerMode]}`)}</p>
      {!r.resourceGuarantee && <p>{t("ghRunners.noResourceGuarantee")}</p>}
    </div>
  );
}

/**
 * KIN-220 (KIN-A-30 §14.5, per-runner overrides): the runner's limits, priority and drain timeout (PATCH; 409
 * oversubscribed asks to confirm), and its own schedule over the server's. The thresholds and the CI budget are the
 * server's policy (one per server, KIN-215), edited on the server's policy page. KIN-623: one line each, with the value
 * in use and where it comes from; a line opens to edit, and what was typed stays when it is closed.
 */
export function RunnerSettings({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  // The schedule's line stays open over a new value from the server, which starts its form over.
  const [scheduleOpenLine, setScheduleOpenLine] = useState(false);
  return (
    <Section
      title={t("ghRunners.settingsTitle")}
      description={
        <>
          {t("ghRunners.settingsIntro")}{" "}
          <Link to={`/machines/${encodeURIComponent(r.nodeId)}/policy`}>{t("ghRunners.serverPolicyLink")}</Link>
        </>
      }
    >
      <div className="disclosure-group">
        {/* The limits keep what is changed over a save (only what was sent is taken back); the schedule starts over only
            when its own value changes on the server, so saving one keeps the other's edits. */}
        <LimitsForms r={r} schedule={<RunnerScheduleForm key={JSON.stringify(r.schedule)} r={r} open={scheduleOpenLine} onOpenChange={setScheduleOpenLine} />} />
      </div>
    </Section>
  );
}

/** One setting: its name, the value in use, where it comes from, and whether an edit waits to be saved. */
function SettingLine({ title, value, source, dirty, open, onOpenChange, children }: {
  title: string;
  value: string;
  source: string;
  dirty: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <Disclosure
      variant="section"
      className="gh-line"
      headingLevel={3}
      title={title}
      open={open}
      onOpenChange={onOpenChange}
      meta={
        <>
          {value && <span className="gh-line-value">{value}</span>}
          <span>{source}</span>
          {dirty && <span className="gh-line-dirty">{t("unsaved.label")}</span>}
        </>
      }
    >
      {children}
    </Disclosure>
  );
}

export type Field = "cpu" | "memory" | "swap" | "priority" | "drain";
const ALL_FIELDS: readonly Field[] = ["cpu", "memory", "swap", "priority", "drain"];
/** The limits in the server's units (millicores, bytes, seconds). */
type Values = Record<Field, number>;
const valuesOf = (r: GHRunner): Values => ({
  cpu: r.resources.cpuMillis,
  memory: r.resources.memoryBytes,
  swap: r.resources.swapBytes,
  priority: r.priority,
  drain: r.drainTimeoutSec,
});

/** The node's CI capacity and size, for the ends of the scales and the use against them. */
export interface NodeRoom {
  threads?: number;
  memoryBytes?: number;
  budget?: NodeBudget;
}

export function useNodeRoom(nodeId: string): NodeRoom {
  const metrics = useNodeMetrics(nodeId).data;
  const budget = useNodeBudget(nodeId).data;
  return {
    threads: firstPositive(metrics?.hardware?.threads, metrics?.metrics?.cpu?.cores),
    memoryBytes: firstPositive(metrics?.hardware?.memoryBytes, metrics?.metrics?.memory?.totalBytes),
    budget,
  };
}

/**
 * The sliders of a runner's resources (KIN-409), shared by the runner settings and the deploy form: CPU in quarters,
 * memory and swap in GiB, priority 0–100, drain in minutes; the ranges are the server's (limits.ts). `values` and
 * `onChange` are in the server's units. `others` is what the node's other runners already have, so the use of the
 * node's CI capacity is shown live; `count` runners of these limits are planned.
 */
export function ResourceSliders({ values, onChange, room, others, count = 1, keep, errors, fields = ALL_FIELDS, gauges = true, register, text }: {
  /** Which sliders, in this order; default all. */
  fields?: readonly Field[];
  /** Show the use of the node's CI capacity under them. */
  gauges?: boolean;
  /** A slider's place, for the focus after a failed submit (the range inside it takes it). */
  register?: (f: Field) => (el: HTMLElement | null) => void;
  /** Each slider's label and hint; default: the runner settings' words. */
  text?: (f: Field) => { label: string; hint: string };
  values: Values;
  onChange: (f: Field, v: number) => void;
  room: NodeRoom;
  others?: { cpuMillis: number; memoryBytes: number };
  count?: number;
  /** Values the scales must still hold (what is stored now). */
  keep?: Partial<Values>;
  errors?: Partial<Record<Field, string>>;
}) {
  const { t, i18n } = useTranslation();
  const R = LIMITS.runner;
  const words = text ?? ((f: Field) => ({ label: t(`ghRunners.settings_${f}`), hint: t(`ghRunners.settingsHint_${f}`) }));
  const n = (v: number) => numberFormat(i18n.language, { maximumFractionDigits: 2 }).format(v);
  const gibUnit = t("ghPolicy.unitShort_gib");
  const coresUnit = t("ghPolicy.unitShort_cores");
  const memGib = room.memoryBytes ? toGib(room.memoryBytes) : FALLBACK.memoryGib;
  const memMin = toGib(R.memoryBytesMin);
  const cap = room.budget?.capacity;
  // The most one runner may have here without going over the node's CI capacity, as a mark on the track.
  const cpuFit = cap && cap.cpuMillis > 0 && others ? (cap.cpuMillis - others.cpuMillis) / count / 1000 : undefined;
  const memFit = cap && cap.memoryBytes > 0 && others ? toGib((cap.memoryBytes - others.memoryBytes) / count) : undefined;
  const fitLabel = t("ghRunners.fitMark");
  // A stored size between the slider's steps is shown and kept as it is, to the hundredth the lines show.
  const hundredth = (bytes: number) => Math.round(toGib(bytes) * 100) / 100;
  const gibStep = (bytes: number) => (Number.isInteger(toGib(bytes) / GIB_STEP) ? GIB_STEP : 0.01);
  const memStep = gibStep(keep?.memory ?? values.memory);
  const swapStep = gibStep(keep?.swap ?? values.swap);
  // The value shown for what is stored means the stored value: it is never rounded onto what the field reads.
  const bytes = (f: "memory" | "swap", v: number) => {
    const stored = keep?.[f];
    return stored !== undefined && v === hundredth(stored) ? stored : fromGib(v);
  };
  const all: Record<Field, ReactNode> = {
    cpu: (
            <Slider
            label={words("cpu").label}
            unit={coresUnit}
            {...runnerCpuScale(keep?.cpu ?? values.cpu, room.threads ?? FALLBACK.cores, toCores(values.cpu), toCores(R.defaultCpuMillis))}
            value={toCores(values.cpu)}
            defaultValue={toCores(R.defaultCpuMillis)}
            onChange={(v) => onChange("cpu", fromCores(v))}
            marker={cpuFit !== undefined && cpuFit > 0 ? { value: cpuFit, label: fitLabel } : undefined}
            hint={words("cpu").hint}
            error={errors?.cpu}
          />
    ),
    memory: (
          <Slider
            label={words("memory").label}
            unit={gibUnit}
            min={memMin}
            max={scaleEnd(memMin, memStep, R.memoryBytesMax / GIB, memGib, toGib(values.memory), toGib(keep?.memory ?? 0), toGib(R.defaultMemoryBytes))}
            step={memStep}
            value={toGib(values.memory)}
            defaultValue={toGib(R.defaultMemoryBytes)}
            onChange={(v) => onChange("memory", bytes("memory", v))}
            marker={memFit !== undefined && memFit > 0 ? { value: memFit, label: fitLabel } : undefined}
            hint={words("memory").hint}
            error={errors?.memory}
          />
    ),
    swap: (
          <Slider
            label={words("swap").label}
            unit={gibUnit}
            min={0}
            max={scaleEnd(0, swapStep, R.swapBytesMax / GIB, memGib, toGib(values.swap), toGib(keep?.swap ?? 0))}
            step={swapStep}
            value={toGib(values.swap)}
            defaultValue={0}
            valueText={(v) => (v === 0 ? t("ghRunners.noSwap") : `${n(v)} ${gibUnit}`)}
            onChange={(v) => onChange("swap", bytes("swap", v))}
            hint={words("swap").hint}
            error={errors?.swap}
          />
    ),
    priority: (
          <Slider
            label={words("priority").label}
            min={R.priorityMin}
            max={R.priorityMax}
            value={values.priority}
            defaultValue={R.defaultPriority}
            onChange={(v) => onChange("priority", v)}
            hint={words("priority").hint}
            error={errors?.priority}
          />
    ),
    drain: (
          <Slider
            label={words("drain").label}
            unit={t("ui.units.minutes")}
            min={R.drainTimeoutSecMin / 60}
            max={R.drainTimeoutSecMax / 60}
            value={Math.round(values.drain / 60)}
            defaultValue={DEFAULT_DRAIN_MINUTES}
            onChange={(v) => onChange("drain", v * 60)}
            hint={words("drain").hint}
            error={errors?.drain}
          />
    ),
  };
  return (
    <>
      <div className="gh-sliders">
        {fields.map((f) => (
          <div key={f} className="item" ref={(el) => register?.(f)(el?.querySelector<HTMLElement>('input[type="range"]') ?? null)}>
            {all[f]}
          </div>
        ))}
      </div>
      {gauges && cap && others && (cap.cpuMillis > 0 || cap.memoryBytes > 0) && (
        <div className="gh-gauges">
          <LimitGauge
            label={t("ghRunners.gauge_cpu")}
            value={toCores(others.cpuMillis + count * values.cpu)}
            limit={cap.cpuMillis > 0 ? toCores(cap.cpuMillis) : 0}
            format={(v) => `${n(v)} ${coresUnit}`}
            size="compact"
          />
          <LimitGauge
            label={t("ghRunners.gauge_memory")}
            value={toGib(others.memoryBytes + count * values.memory)}
            limit={cap.memoryBytes > 0 ? toGib(cap.memoryBytes) : 0}
            format={(v) => `${n(v)} ${gibUnit}`}
            size="compact"
          />
        </div>
      )}
    </>
  );
}

/** The lines the limits are edited on, and the fields of each: a line saves only its own. */
const GROUPS = { limits: ["cpu", "memory", "swap"], priority: ["priority"], drain: ["drain"] } as const satisfies Record<string, readonly Field[]>;
type Group = keyof typeof GROUPS;
const STANDARD: Values = {
  cpu: LIMITS.runner.defaultCpuMillis,
  memory: LIMITS.runner.defaultMemoryBytes,
  swap: 0,
  priority: LIMITS.runner.defaultPriority,
  drain: DEFAULT_DRAIN_MINUTES * 60,
};

/** The settings changed now and then, behind "More settings" (KIN-682, the owner's decision). */
const RARE: readonly Group[] = ["priority", "drain"];

function LimitsForms({ r, schedule }: { r: GHRunner; schedule: ReactNode }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const notify = useNotify();
  // Each line saves on its own: one under way neither holds back nor drops another's.
  const saves = { limits: useLineSave(r.id), priority: useLineSave(r.id), drain: useLineSave(r.id) };
  const room = useNodeRoom(r.nodeId);
  const initial = useMemo(() => valuesOf(r), [r]);
  // Only what the Owner changed: the rest follows the server, and a change made while a save is on its way stays.
  const [edit, setEdit] = useState<Partial<Values>>({});
  const draft: Values = { ...initial, ...edit };
  const [open, setOpen] = useState<Partial<Record<Group, boolean>>>({});
  const [errors, setErrors] = useState<Partial<Record<Group, string>>>({});
  const [askOver, setAskOver] = useState<Group | null>(null);
  const b = room.budget;
  // The node's other runners: what is allocated without this one.
  const others = b && { cpuMillis: Math.max(0, b.allocated.cpuMillis - initial.cpu), memoryBytes: Math.max(0, b.allocated.memoryBytes - initial.memory) };

  const current = useRef({ initial, edit });
  useEffect(() => {
    current.current = { initial, edit };
  });
  const send = (group: Group, confirmOversubscription: boolean) =>
    saves[group].enqueue(async () => {
      setErrors((e) => ({ ...e, [group]: undefined }));
      const { initial: base, edit: typed } = current.current;
      const fields: readonly Field[] = GROUPS[group];
      const sent = Object.fromEntries(Object.entries(typed).filter(([f]) => fields.includes(f as Field))) as Partial<Values>;
      const want: Values = { ...base, ...sent };
      // Only what was changed is sent: an untouched limit is never rounded onto the slider's steps.
      const changed: GHRunnerUpdate = {};
      if (want.cpu !== base.cpu) changed.cpuMillis = want.cpu;
      if (want.memory !== base.memory) changed.memoryBytes = want.memory;
      if (want.swap !== base.swap) changed.swapBytes = want.swap;
      if (want.priority !== base.priority) changed.priority = want.priority;
      if (want.drain !== base.drain) changed.drainTimeoutSec = want.drain;
      try {
        if (Object.keys(changed).length === 0) return;
        await saves[group].update.mutateAsync({ ...changed, confirmOversubscription });
        // What was sent is saved; a field moved again meanwhile keeps its new value.
        setEdit((now) => Object.fromEntries(Object.entries(now).filter(([f, v]) => sent[f as Field] !== v)));
        notify(t("ghRunners.settingsSaved", { name: r.name }));
      } catch (e) {
        if (isApiError(e, "oversubscribed")) setAskOver(group);
        else {
          setErrors((now) => ({ ...now, [group]: opErrorMessage(t, e) }));
          setOpen((now) => ({ ...now, [group]: true }));
        }
      }
    });

  const cancel = (group: Group, from: HTMLElement) => {
    const fields: readonly Field[] = GROUPS[group];
    setEdit((now) => Object.fromEntries(Object.entries(now).filter(([f]) => !fields.includes(f as Field))));
    setErrors((now) => ({ ...now, [group]: undefined }));
    closeLine(from, () => setOpen((now) => ({ ...now, [group]: false })));
  };

  // What is in use: the server's values, not what is being typed.
  const unit = t("ghPolicy.unitShort_gib");
  const value: Record<Group, string> = {
    limits: [
      t("ghRunners.cpuLimit", { cpu: cores(initial.cpu, lng) }),
      formatGib(initial.memory, lng, unit),
      initial.swap ? t("ghRunners.swapValue", { swap: formatGib(initial.swap, lng, unit) }) : t("ghRunners.noSwap"),
    ].join(" · "),
    priority: numberFormat(lng).format(initial.priority),
    drain: waitText(t, lng, initial.drain),
  };
  const dirtyOf = (group: Group) => (GROUPS[group] as readonly Field[]).some((f) => draft[f] !== initial[f]);
  const line = (group: Group) => {
        const fields: readonly Field[] = GROUPS[group];
        const dirty = dirtyOf(group);
        return (
          <SettingLine
            key={group}
            title={t(`ghRunners.line_${group}`)}
            value={value[group]}
            source={t(fields.every((f) => initial[f] === STANDARD[f]) ? "ghRunners.sourceStandard" : "ghRunners.sourceRunner")}
            dirty={dirty}
            open={!!open[group]}
            onOpenChange={(o) => setOpen((now) => ({ ...now, [group]: o }))}
          >
            <form
              noValidate
              aria-label={t(`ghRunners.line_${group}`)}
              onSubmit={(e: FormEvent) => {
                e.preventDefault();
                send(group, false);
              }}
            >
              <FormAlert message={errors[group]} />
              <ResourceSliders
                fields={fields}
                gauges={group === "limits"}
                values={draft}
                keep={initial}
                room={room}
                others={others}
                onChange={(f, v) => setEdit((e) => ({ ...e, [f]: v }))}
              />
              {group === "limits" && <p className="muted small">{t("ghRunners.settingsApply")}</p>}
              <FormFooter dirty={dirty} saving={saves[group].update.isPending} label={t(`ghRunners.save_${group}`)}>
                <CancelLine onCancel={(from) => cancel(group, from)} />
              </FormFooter>
            </form>
          </SettingLine>
        );
  };
  return (
    <>
      {line("limits")}
      {schedule}
      <Disclosure
        variant="section"
        className="gh-more"
        title={t("ghRunners.moreSettings")}
        meta={
          <>
            <span>{RARE.map((g) => `${t(`ghRunners.line_${g}`)} ${value[g]}`).join(" · ")}</span>
            {RARE.some(dirtyOf) && <span className="gh-line-dirty">{t("unsaved.label")}</span>}
          </>
        }
        // A refused save is never left behind a shut line.
        reveal={RARE.some((g) => errors[g])}
      >
        <div className="disclosure-group">{RARE.map(line)}</div>
      </Disclosure>
      {askOver && (
        <ConfirmDialog
          title={t("ghDeploy.confirm_oversubscribed_title")}
          text={t("ghRunners.settingsOverText")}
          confirmLabel={t("ghRunners.settingsOverAction")}
          cancelLabel={t("ghRunners.cancel")}
          tone="primary"
          busy={saves[askOver].update.isPending}
          onCancel={() => setAskOver(null)}
          onConfirm={() => {
            const group = askOver;
            setAskOver(null);
            send(group, true);
          }}
        />
      )}
    </>
  );
}

/** One line's save: its own request, its own state and its own queue (ui/useSaveQueue: one at a time). */
function useLineSave(id: string) {
  return { update: useUpdateGHRunner(id), enqueue: useSaveQueue() };
}

/** Closes a line from inside it, with the focus back on the line's button. */
function closeLine(from: HTMLElement, close: () => void) {
  from.closest("details")?.querySelector("summary")?.focus();
  close();
}

/** The way out of a line without saving. */
function CancelLine({ onCancel }: { onCancel: (from: HTMLElement) => void }) {
  const { t } = useTranslation();
  return (
    <Button variant="ghost" onClick={(e) => onCancel(e.currentTarget)}>
      {t("ghRunners.cancel")}
    </Button>
  );
}

/** A schedule in one line: its windows (consecutive days as a range) and time zone. */
function useScheduleText(): (s: Schedule) => string {
  const { t } = useTranslation();
  const day = (d: Weekday) => t(`ghSchedule.day_${d}`);
  const days = (all: Weekday[]) => {
    const at = sortDays(all).map((d) => WEEKDAYS.indexOf(d));
    const runs: number[][] = [];
    for (const i of at) {
      const run = runs.at(-1);
      if (run && run.at(-1) === i - 1) run.push(i);
      else runs.push([i]);
    }
    return runs.map((x) => (x.length > 2 ? `${day(WEEKDAYS[x[0]!]!)}–${day(WEEKDAYS[x.at(-1)!]!)}` : x.map((i) => day(WEEKDAYS[i]!)).join(", "))).join(", ");
  };
  return (s) =>
    s.windows.length === 0
      ? t("ghRunners.scheduleNever")
      : `${s.windows.map((w) => `${days(w.days)} ${w.start}–${w.stop}`).join("; ")} (${s.timezone})`;
}

function RunnerScheduleForm({ r, open, onOpenChange }: { r: GHRunner; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSetGHRunnerSchedule(r.id);
  const machine = useNodeSchedule(r.nodeId, !r.schedule);
  const scheduleText = useScheduleText();
  const initial = useMemo(
    () => ({ own: !!r.schedule, schedule: r.schedule ?? ({ timezone: browserTimezone(), windows: [newWindow()] } as Schedule) }),
    [r.schedule],
  );
  const [draft, setDraft] = useState(initial);
  const [tried, setTried] = useState(false);
  const [error, setError] = useState<string>();
  const issues = draft.own ? scheduleIssues(draft.schedule) : [];
  const errors = issues.filter((i) => i.level === "error");
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTried(true);
    setError(undefined);
    if (errors.length) return;
    try {
      await save.mutateAsync(draft.own ? draft.schedule : null);
      setTried(false);
      notify(t("ghRunners.scheduleSaved", { name: r.name }));
    } catch (err) {
      setError(isApiError(err, "validation") ? t("ghSchedule.refused") : opErrorMessage(t, err));
      onOpenChange(true);
    }
  }
  const inUse = r.schedule ?? machine.data?.schedule;
  return (
    <SettingLine
      title={t("ghRunners.scheduleTitle")}
      value={inUse ? scheduleText(inUse) : r.schedule || machine.data ? t("ghRunners.scheduleAlways") : ""}
      source={t(r.schedule ? "ghRunners.sourceOwnSchedule" : "ghRunners.sourceMachineSchedule")}
      dirty={dirty}
      open={open}
      onOpenChange={onOpenChange}
    >
    <form noValidate aria-label={t("ghRunners.scheduleTitle")} onSubmit={(e) => void submit(e)} className="gh-schedule-form">
      <FormAlert message={tried && errors.length ? t("form.summary", { count: errors.length }) : error} />
      <RadioGroup legend={t("ghRunners.scheduleLegend")} name={`own-${r.id}`} value={draft.own ? "own" : "server"}
        onValueChange={(v) => setDraft({ ...draft, own: v === "own" })}>
        <Radio value="server">{t("ghRunners.scheduleServer")}</Radio>
        <Radio value="own">{t("ghRunners.scheduleOwn")}</Radio>
      </RadioGroup>
      {draft.own && (
        <>
          <ScheduleEditor value={draft.schedule} onChange={(s) => setDraft({ ...draft, schedule: s })} issues={issues} showErrors={tried} />
          {issues.some((i) => i.code === "never") && <p className="warning">{t("ghSchedule.warn_never")}</p>}
        </>
      )}
      <ScheduleNotes />
      <FormFooter dirty={dirty} saving={save.isPending} label={t("ghRunners.scheduleSave")}>
        <CancelLine
          onCancel={(from) => {
            setDraft(initial);
            setTried(false);
            setError(undefined);
            closeLine(from, () => onOpenChange(false));
          }}
        />
      </FormFooter>
    </form>
    </SettingLine>
  );
}
