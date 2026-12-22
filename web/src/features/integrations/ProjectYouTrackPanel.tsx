import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Project } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Checkbox } from "../../ui/Choice";
import { TextField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useTrackerSettings } from "../tracker/settings/api";
import { fieldError } from "./fieldError";
import { useProjectIntegrations } from "./api";
import { YouTrackBinding } from "./YouTrackBinding";
import { StateText } from "./IntakeSettingsSection";
import {
  TASK_STATES,
  useProjectYouTrack,
  useRunIssue,
  useSaveAutoPlan,
  useSaveStateMap,
  useSaveTriggerTag,
  type IntakeEntry,
  type ProjectYouTrack,
  type TaskStateName,
  type YouTrackBinding as Binding,
} from "./intakeApi";
import "./integrations.css";

const knownReasons = ["local_tracker", "unknown_user", "not_allowed", "tag_not_allowed", "issue_not_found", "other_project", "invalid_issue", "unavailable"];

type Form = "project" | "tag" | "states" | "run";

/**
 * The project's YouTrack intake for its members: what is set, "run by issue ID" and why recent issues did (not) become
 * tasks. Each form opens from a button (KIN-315).
 */
export function ProjectYouTrackPanel({ project, isOwner }: { project: Project; isOwner: boolean }) {
  const { t, i18n } = useTranslation();
  const data = useProjectYouTrack(project.id);
  const link = useProjectIntegrations(project.id, isOwner);
  // KIN-574: a refused read leaves nothing of itself, its dialogs included.
  const read = useShownData(data);
  const linked = useShownData(link);
  const failed = data.isError && !read;
  const linkFailed = link.isError && !linked;
  const [open, setOpen] = useState<Form>();
  const close = () => setOpen(undefined);
  const manages = isOwner || project.myRole === "owner" || project.myRole === "project_admin";
  const change = (form: Form, label: string, text: string = t("intake.change")) => (
    <Button size="sm" aria-label={label} onClick={() => setOpen(form)}>
      {text}
    </Button>
  );
  const binding = read?.connected ? read.binding : null;
  // A dialog whose ground is refused closes for good.
  if (open && !(open === "project" ? linked : binding)) setOpen(undefined);
  return (
    <Section title={t("intake.projectTitle")}>
      {(data.isPending || (isOwner && link.isPending)) && <Loading />}
      {failed && <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />}
      {isOwner && linkFailed && <ErrorState message={errorMessage(t, link.error)} onRetry={() => void link.refetch()} />}
      {read && !read.connected && <p className="muted">{t("intake.notConnected")}</p>}
      {read?.connected && !binding && <p className="muted">{t("intake.notBound")}</p>}
      {binding && <LocalTrackerNote project={project} />}
      {binding && <WaitingNote waiting={read?.waiting} binding={binding} />}
      <div className="system-rows">
        {isOwner && linked && (
          <Row title={t("integrations.youtrackProject")} action={change("project", t("integrations.changeYoutrackProject"))}>
            {linked.youtrackProject || t("integrations.noYoutrackProject")}
            {linked.youtrackProject && linked.boardAccess && <span className="muted"> · {t("integrations.boardAccess")}: {t(`integrations.boardAccess_${linked.boardAccess}`)}</span>}
            {linked.youtrackLink === "missing" && <span className="warning"> {t("integrations.youtrackUnknown", { shortName: linked.youtrackProject })}</span>}
          </Row>
        )}
        {read && binding && (
          <>
            <Row title={t("intake.triggerTag")} action={isOwner && change("tag", t("intake.changeTag"))}>
              {t("intake.boundTo", { shortName: binding.shortName, tag: binding.triggerTag })}
            </Row>
            <div className="system-row">
              <p aria-live="polite">
                {t("intake.statusTitle")}: {read.waiting && read.status === "ok" ? t(`intake.state_${read.waiting}`) : <StateText state={read.status} />}{" "}
                <span className="muted">
                  {read.lastPolledAt
                    ? t("intake.lastPolled", { date: formatDateTime(read.lastPolledAt, i18n.language) })
                    : t("intake.neverPolled")}
                </span>
              </p>
            </div>
            <div className="system-row">
              <AutoPlan project={project} on={binding.autoPlan} canEdit={manages} />
            </div>
            <div className="system-row">
              <States states={binding.states ?? {}} />
              {manages && change("states", t("intake.changeStates"))}
            </div>
            <Row title={t("intake.runTitle")} action={change("run", t("intake.runTitle"), t("intake.run"))}>
              {t("intake.runHint")}
            </Row>
          </>
        )}
      </div>
      {read && binding && <Recent data={read} />}
      {open === "project" && linked && <YouTrackBinding project={project} current={linked.youtrackProject} access={linked.youtrackProject ? linked.boardAccess || "owner" : undefined} onDone={close} />}
      {binding && open === "tag" && <TriggerTag project={project} current={binding.triggerTag} onDone={close} />}
      {binding && open === "states" && <StateMap project={project} states={binding.states ?? {}} onDone={close} />}
      {binding && open === "run" && <RunIssue project={project} shortName={binding.shortName} onDone={close} />}
    </Section>
  );
}

function Row({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="system-row">
      <div>
        <p>
          <strong>{title}</strong>
        </p>
        <p className="muted small">{children}</p>
      </div>
      {action}
    </div>
  );
}

/** Which YouTrack state a task's state is written as. */
function States({ states }: { states: Record<string, string> }) {
  const { t } = useTranslation();
  const mapped = TASK_STATES.filter((s) => states[s]);
  return (
    <div>
      <h3 className="system-row-title">{t("intake.statesTitle")}</h3>
      {mapped.length === 0 ? (
        <p className="muted small">{t("intake.statesNone")}</p>
      ) : (
        <ul className="plain-list muted small">
          {mapped.map((s) => (
            <li key={s}>{t("intake.stateMapped", { task: t(`tasks.state_${s}`), youtrack: states[s] ?? "" })}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** KIN-348: YouTrack knows no such tag or project, or hides it from the token's user. Nothing is broken; the text says what to do. */
function WaitingNote({ waiting, binding }: { waiting: ProjectYouTrack["waiting"]; binding: Binding }) {
  const { t } = useTranslation();
  if (waiting !== "tag_missing" && waiting !== "project_missing") return null;
  const names = { tag: binding.triggerTag, shortName: binding.shortName };
  return (
    <div className="card warn">
      <p>{t(`intake.${waiting}`, names)}</p>
      <p>{t(`intake.${waiting}_how`, names)}</p>
    </div>
  );
}

/** KIN-248: a linked project on the built-in board creates no tasks from YouTrack. */
function LocalTrackerNote({ project }: { project: Project }) {
  const { t } = useTranslation();
  const tracker = useTrackerSettings(project.id);
  if (tracker.data?.provider !== "local") return null;
  return (
    <div className="card warn">
      <p>{t("intake.localTracker")}</p>
      <Link to={`/projects/${encodeURIComponent(project.id)}/tracker`} className="tap-link">
        {t("intake.trackerSettings")}
      </Link>
    </div>
  );
}

function TriggerTag({ project, current, onDone }: { project: Project; current: string; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveTriggerTag(project.id);
  const { errors, show, clear, register } = useFieldErrors(["triggerTag"] as const);
  const [tag, setTag] = useState(current);
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    try {
      await save.mutateAsync(tag.trim());
      notify(t("intake.tagSaved"));
      onDone();
    } catch (err) {
      if (isApiError(err, "validation")) show({ triggerTag: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("intake.triggerTitle")}
      saveLabel={t("intake.saveTag")}
      size="sm"
      dirty={tag.trim() !== current}
      saving={save.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <TextField
        ref={register("triggerTag")}
        label={t("intake.triggerTag")}
        hint={t("intake.triggerTagHint")}
        error={errors.triggerTag}
        autoComplete="off"
        spellCheck={false}
        value={tag}
        onChange={(e) => {
          setTag(e.target.value);
          clear("triggerTag");
        }}
      />
    </FormDialog>
  );
}

/** KIN-85: whether intake tasks go to the AI planner at once; the Owner and the project admin switch it. */
function AutoPlan({ project, on, canEdit }: { project: Project; on: boolean; canEdit: boolean }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveAutoPlan(project.id);
  const [formError, setFormError] = useState<string>();
  if (!canEdit) {
    return <p className="muted">{on ? t("intake.autoPlanOn") : t("intake.autoPlanOff")}</p>;
  }

  async function toggle(next: boolean) {
    setFormError(undefined);
    try {
      await save.mutateAsync(next);
      notify(next ? t("intake.autoPlanEnabled") : t("intake.autoPlanDisabled"));
    } catch (err) {
      setFormError(errorMessage(t, err));
    }
  }

  return (
    <div>
      <FormAlert message={formError} />
      <Checkbox checked={on} busy={save.isPending} hint={t("intake.autoPlanHint")} onCheckedChange={(next) => void toggle(next)}>
        {t("intake.autoPlan")}
      </Checkbox>
    </div>
  );
}

/** Mirrors the server's rule (KIN-38): a value becomes the YouTrack command "State {v}". */
const MAX_STATE_VALUE = 80;
function validStateValue(v: string): boolean {
  // eslint-disable-next-line no-control-regex
  return v.length <= MAX_STATE_VALUE && !/[{}\u0000-\u001f\u007f-\u009f]/.test(v);
}

/**
 * KIN-107: which YouTrack state a task's issue is moved to when the task enters a state. The Owner and the project
 * admin edit it; an empty field changes nothing (comments only, the default).
 */
function StateMap({ project, states, onDone }: { project: Project; states: Record<string, string>; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveStateMap(project.id);
  const { errors, show, clear, register } = useFieldErrors(TASK_STATES);
  const [values, setValues] = useState<Record<string, string>>(() => ({ ...states }));
  const [formError, setFormError] = useState<string>();
  const label = (s: TaskStateName) => t(`tasks.state_${s}`);

  async function submit() {
    setFormError(undefined);
    const out: Record<string, string> = {};
    const bad: Partial<Record<TaskStateName, string>> = {};
    for (const s of TASK_STATES) {
      const v = (values[s] ?? "").trim();
      if (!v) continue;
      if (!validStateValue(v)) bad[s] = t("intake.stateValueError");
      out[s] = v;
    }
    if (Object.keys(bad).length > 0) {
      show(bad);
      return;
    }
    try {
      await save.mutateAsync(out);
      notify(t("intake.statesSaved"));
      onDone();
    } catch (err) {
      if (isApiError(err, "validation")) setFormError(t("intake.stateValueError"));
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("intake.statesTitle")}
      saveLabel={t("intake.saveStates")}
      size="lg"
      dirty={TASK_STATES.some((s) => (values[s] ?? "").trim() !== (states[s] ?? ""))}
      saving={save.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <p className="muted">{t("intake.statesHint")}</p>
      <div className="state-map">
        {TASK_STATES.map((s) => (
          <TextField
            key={s}
            ref={register(s)}
            label={label(s)}
            error={errors[s]}
            autoComplete="off"
            spellCheck={false}
            maxLength={MAX_STATE_VALUE * 2}
            value={values[s] ?? ""}
            onChange={(e) => {
              setValues((v) => ({ ...v, [s]: e.target.value }));
              clear(s);
            }}
          />
        ))}
      </div>
    </FormDialog>
  );
}

function RunIssue({ project, shortName, onDone }: { project: Project; shortName: string; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const run = useRunIssue(project.id);
  const { errors, show, clear, register } = useFieldErrors(["issueId"] as const);
  const [issueId, setIssueId] = useState("");
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    if (!issueId.trim()) {
      show({ issueId: t("form.enter.issueId") });
      return;
    }
    try {
      const e = await run.mutateAsync(issueId.trim());
      notify(t("intake.runQueued", { issueId: e.issueId }));
      onDone();
    } catch (err) {
      if (isApiError(err, "validation")) show({ issueId: fieldError(t, err.detail, "issueId") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("intake.runTitle")}
      saveLabel={t("intake.run")}
      size="sm"
      dirty={issueId.trim() !== ""}
      saving={run.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <p className="muted">{t("intake.runHint")}</p>
      <TextField
        ref={register("issueId")}
        label={t("intake.issueId")}
        error={errors.issueId}
        placeholder={`${shortName}-1`}
        autoCapitalize="characters"
        autoComplete="off"
        spellCheck={false}
        value={issueId}
        onChange={(e) => {
          setIssueId(e.target.value);
          clear("issueId");
        }}
      />
    </FormDialog>
  );
}

function Outcome({ entry }: { entry: IntakeEntry }) {
  const { t } = useTranslation();
  const label = t(`intake.outcome_${entry.outcome}`);
  if (entry.outcome !== "rejected") return <>{label}</>;
  const reason = entry.reason && knownReasons.includes(entry.reason) ? entry.reason : "other";
  return (
    <>
      <strong>{label}.</strong> {t(`intake.reason_${reason}` as "intake.reason_other")}
    </>
  );
}

function Recent({ data }: { data: ProjectYouTrack }) {
  const { t, i18n } = useTranslation();
  return (
    <>
      <h3>{t("intake.recentTitle")}</h3>
      {data.recent.length === 0 ? (
        <p className="muted">{t("intake.noRecent")}</p>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th scope="col">{t("intake.issue")}</th>
                <th scope="col">{t("intake.outcome")}</th>
                <th scope="col">{t("intake.initiator")}</th>
                <th scope="col">{t("intake.when")}</th>
              </tr>
            </thead>
            <tbody>
              {data.recent.map((e) => (
                <tr key={e.issueId}>
                  <td>{e.issueId}</td>
                  <td>
                    <Outcome entry={e} />
                  </td>
                  <td>
                    {/* Since KIN-50 the tag's applier, not the reporter, would be the initiator: no reporter fallback for tag rejections. */}
                    {e.initiator ?? (e.reporter && e.reason !== "tag_not_allowed" ? t("intake.reporterLabel", { login: e.reporter }) : "")}
                  </td>
                  <td>
                    {formatDateTime(e.processedAt, i18n.language)}{" "}
                    <span className="muted">({t(`intake.channel_${e.channel}`)})</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
