import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerUpdate, NodeBudget, Schedule } from "../../api/types";
import { Card } from "../../ui/Card";
import { Radio } from "../../ui/Choice";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { FormAlert } from "../../ui/feedback";
import { FieldGroup } from "../../ui/FieldGroup";
import { FormFooter } from "../../ui/FormFooter";
import { numberFormat } from "../../ui/intl";
import { LimitGauge } from "../../ui/LimitGauge";
import { useNotify } from "../../ui/notify";
import { Slider } from "../../ui/Slider";
import { useSaveQueue } from "../../ui/useSaveQueue";
import { useNodeBudget, useNodeMetrics } from "../servers/api";
import { useSetGHRunnerSchedule, useUpdateGHRunner } from "./api";
import { DEFAULT_DRAIN_MINUTES } from "./deploy";
import { FALLBACK, firstPositive, fromCores, fromGib, GIB, GIB_STEP, LIMITS, runnerCpuScale, scaleEnd, toCores, toGib } from "./limits";
import { opErrorMessage } from "./parts";
import { browserTimezone, newWindow, scheduleIssues } from "./schedule";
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
 * server's policy (one per server, KIN-215), edited on the server's policy page.
 */
export function RunnerSettings({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  return (
    <Card title={t("ghRunners.settingsTitle")} className="page-section" id="settings">
      <p className="muted">
        {t("ghRunners.settingsIntro")}{" "}
        <Link to={`/machines/${encodeURIComponent(r.nodeId)}/policy`}>{t("ghRunners.serverPolicyLink")}</Link>
      </p>
      {/* The limits keep what is changed over a save (only what was sent is taken back); the schedule starts over only
          when its own value changes on the server, so saving one keeps the other's edits. */}
      <LimitsForm r={r} />
      <RunnerScheduleForm key={JSON.stringify(r.schedule)} r={r} />
    </Card>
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
            max={scaleEnd(memMin, GIB_STEP, R.memoryBytesMax / GIB, memGib, toGib(values.memory), toGib(keep?.memory ?? 0), toGib(R.defaultMemoryBytes))}
            step={GIB_STEP}
            value={toGib(values.memory)}
            defaultValue={toGib(R.defaultMemoryBytes)}
            onChange={(v) => onChange("memory", fromGib(v))}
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
            max={scaleEnd(0, GIB_STEP, R.swapBytesMax / GIB, memGib, toGib(values.swap), toGib(keep?.swap ?? 0))}
            step={GIB_STEP}
            value={toGib(values.swap)}
            defaultValue={0}
            valueText={(v) => (v === 0 ? t("ghRunners.noSwap") : `${n(v)} ${gibUnit}`)}
            onChange={(v) => onChange("swap", fromGib(v))}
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

function LimitsForm({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const update = useUpdateGHRunner(r.id);
  const room = useNodeRoom(r.nodeId);
  const initial = useMemo(() => valuesOf(r), [r]);
  // Only what the Owner changed: the rest follows the server, and a change made while a save is on its way stays.
  const [edit, setEdit] = useState<Partial<Values>>({});
  const draft: Values = { ...initial, ...edit };
  const [error, setError] = useState<string>();
  const [askOver, setAskOver] = useState(false);
  const dirty = ALL_FIELDS.some((f) => draft[f] !== initial[f]);
  const b = room.budget;
  // The node's other runners: what is allocated without this one.
  const others = b && { cpuMillis: Math.max(0, b.allocated.cpuMillis - initial.cpu), memoryBytes: Math.max(0, b.allocated.memoryBytes - initial.memory) };

  // One save at a time (ui/useSaveQueue): a save asked for while one is on its way runs after its answer, with the
  // values as they are then, so nothing changed meanwhile is lost or sent twice.
  const enqueue = useSaveQueue();
  const current = useRef({ initial, edit });
  useEffect(() => {
    current.current = { initial, edit };
  });
  const send = (confirmOversubscription: boolean) =>
    enqueue(async () => {
      setError(undefined);
      const { initial: base, edit: sent } = current.current;
      const want: Values = { ...base, ...sent };
      // Only what was changed is sent: an untouched limit is never rounded onto the slider's steps.
      const changed: GHRunnerUpdate = {};
      if (want.cpu !== base.cpu) changed.cpuMillis = want.cpu;
      if (want.memory !== base.memory) changed.memoryBytes = want.memory;
      if (want.swap !== base.swap) changed.swapBytes = want.swap;
      if (want.priority !== base.priority) changed.priority = want.priority;
      if (want.drain !== base.drain) changed.drainTimeoutSec = want.drain;
      try {
        await update.mutateAsync({ ...changed, confirmOversubscription });
        // What was sent is saved; a field moved again meanwhile keeps its new value.
        setEdit((now) => Object.fromEntries(Object.entries(now).filter(([f, v]) => sent[f as Field] !== v)));
        notify(t("ghRunners.settingsSaved", { name: r.name }));
      } catch (e) {
        if (isApiError(e, "oversubscribed")) setAskOver(true);
        else setError(opErrorMessage(t, e));
      }
    });
  return (
    <form
      noValidate
      aria-label={t("ghRunners.limitsFormLabel")}
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        send(false);
      }}
    >
      <FormAlert message={error} />
      <ResourceSliders values={draft} keep={initial} room={room} others={others} onChange={(f, v) => setEdit((e) => ({ ...e, [f]: v }))} />
      <p className="muted small">{t("ghRunners.settingsApply")}</p>
      <FormFooter dirty={dirty} saving={update.isPending} label={t("ghRunners.settingsSave")} />
      {askOver && (
        <ConfirmDialog
          title={t("ghDeploy.confirm_oversubscribed_title")}
          text={t("ghRunners.settingsOverText")}
          confirmLabel={t("ghRunners.settingsOverAction")}
          cancelLabel={t("ghRunners.cancel")}
          tone="primary"
          busy={update.isPending}
          onCancel={() => setAskOver(false)}
          onConfirm={() => {
            setAskOver(false);
            send(true);
          }}
        />
      )}
    </form>
  );
}

function RunnerScheduleForm({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSetGHRunnerSchedule(r.id);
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
    }
  }
  return (
    <form noValidate aria-label={t("ghRunners.scheduleTitle")} onSubmit={(e) => void submit(e)} className="gh-schedule-form">
      <h3>{t("ghRunners.scheduleTitle")}</h3>
      <FormAlert message={tried && errors.length ? t("form.summary", { count: errors.length }) : error} />
      <FieldGroup legend={t("ghRunners.scheduleLegend")}>
        <Radio name={`own-${r.id}`} checked={!draft.own} onChange={() => setDraft({ ...draft, own: false })}>
          {t("ghRunners.scheduleServer")}
        </Radio>
        <Radio name={`own-${r.id}`} checked={draft.own} onChange={() => setDraft({ ...draft, own: true })}>
          {t("ghRunners.scheduleOwn")}
        </Radio>
      </FieldGroup>
      {draft.own && (
        <>
          <ScheduleEditor value={draft.schedule} onChange={(s) => setDraft({ ...draft, schedule: s })} issues={issues} showErrors={tried} />
          {issues.some((i) => i.code === "never") && <p className="warning">{t("ghSchedule.warn_never")}</p>}
        </>
      )}
      <ScheduleNotes />
      <FormFooter dirty={dirty} saving={save.isPending} label={t("ghRunners.scheduleSave")} />
    </form>
  );
}
