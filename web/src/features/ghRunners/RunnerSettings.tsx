import { useMemo, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerUpdate, Schedule } from "../../api/types";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { FormAlert } from "../../ui/feedback";
import { TextField } from "../../ui/Field";
import { FormFooter } from "../../ui/FormFooter";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useSetGHRunnerSchedule, useUpdateGHRunner } from "./api";
import { parseCores, parseGB } from "./deploy";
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

type Field = "cpu" | "memory" | "swap" | "priority" | "drain";
const ORDER: Field[] = ["cpu", "memory", "swap", "priority", "drain"];

const gb = (b: number) => String(Math.round((b / 1e9) * 1000) / 1000);
const draftOf = (r: GHRunner): Record<Field, string> => ({
  cpu: String(r.resources.cpuMillis / 1000),
  memory: gb(r.resources.memoryBytes),
  swap: gb(r.resources.swapBytes),
  priority: String(r.priority),
  drain: String(Math.round(r.drainTimeoutSec / 60)),
});

function parse(d: Record<Field, string>): { req: GHRunnerUpdate; bad: Field[] } {
  const bad: Field[] = [];
  const int = (s: string, max: number, f: Field) => {
    const v = /^\d+$/.test(s.trim()) ? Number(s.trim()) : NaN;
    if (!(v >= 0 && v <= max)) bad.push(f);
    return v;
  };
  const cpu = parseCores(d.cpu);
  if (cpu === null) bad.push("cpu");
  const mem = parseGB(d.memory);
  if (mem === null) bad.push("memory");
  const swapRaw = d.swap.trim().replace(",", ".");
  const swap = /^\d+(?:\.\d+)?$/.test(swapRaw) ? Math.round(Number(swapRaw) * 1e9) : NaN;
  if (Number.isNaN(swap)) bad.push("swap");
  const priority = int(d.priority, 100, "priority");
  const drain = int(d.drain, 1440, "drain");
  return { req: { cpuMillis: cpu ?? 0, memoryBytes: mem ?? 0, swapBytes: swap, priority, drainTimeoutSec: drain * 60 }, bad };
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
      {/* Each form starts over only when its own values change on the server: saving one keeps the other's edits. */}
      <LimitsForm key={JSON.stringify([r.resources, r.priority, r.drainTimeoutSec])} r={r} />
      <RunnerScheduleForm key={JSON.stringify(r.schedule)} r={r} />
    </Card>
  );
}

function LimitsForm({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const update = useUpdateGHRunner(r.id);
  const initial = useMemo(() => draftOf(r), [r]);
  const [draft, setDraft] = useState(initial);
  const [error, setError] = useState<string>();
  const [askOver, setAskOver] = useState(false);
  const fe = useFieldErrors(ORDER);
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial);

  async function send(confirmOversubscription: boolean) {
    setError(undefined);
    const { req, bad } = parse(draft);
    if (bad.length) {
      fe.show(Object.fromEntries(bad.map((f) => [f, t(`ghRunners.settingsErr_${f}`)])));
      return;
    }
    // Only what was changed is sent: an untouched 4 GiB limit must not come back as the rounded "4.295 GB".
    const changed: GHRunnerUpdate = {};
    if (draft.cpu !== initial.cpu) changed.cpuMillis = req.cpuMillis;
    if (draft.memory !== initial.memory) changed.memoryBytes = req.memoryBytes;
    if (draft.swap !== initial.swap) changed.swapBytes = req.swapBytes;
    if (draft.priority !== initial.priority) changed.priority = req.priority;
    if (draft.drain !== initial.drain) changed.drainTimeoutSec = req.drainTimeoutSec;
    try {
      await update.mutateAsync({ ...changed, confirmOversubscription });
      notify(t("ghRunners.settingsSaved", { name: r.name }));
    } catch (e) {
      if (isApiError(e, "oversubscribed")) setAskOver(true);
      else setError(opErrorMessage(t, e));
    }
  }
  const field = (f: Field, inputMode: "decimal" | "numeric") => (
    <TextField
      ref={fe.register(f)}
      label={t(`ghRunners.settings_${f}`)}
      hint={t(`ghRunners.settingsHint_${f}`)}
      measure="short"
      inputMode={inputMode}
      value={draft[f]}
      error={fe.errors[f]}
      onChange={(e) => {
        setDraft({ ...draft, [f]: e.target.value });
        fe.clear(f);
      }}
    />
  );
  return (
    <form
      noValidate
      aria-label={t("ghRunners.limitsFormLabel")}
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        void send(false);
      }}
    >
      <FormAlert message={fe.count ? t("form.summary", { count: fe.count }) : error} />
      <div className="gh-fields">
        {field("cpu", "decimal")}
        {field("memory", "decimal")}
        {field("swap", "decimal")}
        {field("priority", "numeric")}
        {field("drain", "numeric")}
      </div>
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
            void send(true);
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
      <fieldset className="gh-radios">
        <legend>{t("ghRunners.scheduleLegend")}</legend>
        <label>
          <input type="radio" name={`own-${r.id}`} checked={!draft.own} onChange={() => setDraft({ ...draft, own: false })} />
          {t("ghRunners.scheduleServer")}
        </label>
        <label>
          <input type="radio" name={`own-${r.id}`} checked={draft.own} onChange={() => setDraft({ ...draft, own: true })} />
          {t("ghRunners.scheduleOwn")}
        </label>
      </fieldset>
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
