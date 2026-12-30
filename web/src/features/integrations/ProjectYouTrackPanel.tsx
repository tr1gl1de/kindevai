import { useEffect, useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import { isApiError } from "../../api/client";
import type { Project } from "../../api/types";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Choice";
import { Disclosure } from "../../ui/Disclosure";
import { Intro } from "../../ui/Intro";
import { TextField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { fieldError } from "./fieldError";
import { useProjectIntegrations } from "./api";
import { YouTrackBinding } from "./YouTrackBinding";
import { StateText } from "./IntakeSettingsSection";
import { YOUTRACK_ANCHOR } from "./youtrackPlace";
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

/** The project's YouTrack as its parts read it. KIN-574: a refused read leaves nothing of itself, its dialogs included. */
function useBinding(projectId: string) {
  const query = useProjectYouTrack(projectId);
  const read = useShownData(query);
  return { query, read, binding: read?.connected ? read.binding : null };
}

/** A dialog of a part; it closes for good once its ground is gone. */
function useDialog<T extends string>(ground: unknown) {
  const [open, setOpen] = useState<T>();
  if (open && !ground) setOpen(undefined);
  return [open, setOpen] as const;
}

const managesYouTrack = (project: Project, isOwner: boolean) => isOwner || project.myRole === "owner" || project.myRole === "project_admin";

/** A part of the project's Tracker tab (KIN-589): a heading of its own under the tab's title. */
export function TrackerPart({ title, id: anchor, children }: { title: string; id?: string; children: ReactNode }) {
  const id = useId();
  return (
    <section id={anchor} className="tracker-part" aria-labelledby={id}>
      <h3 id={id}>{title}</h3>
      {children}
    </section>
  );
}

/**
 * Which YouTrack project this one is linked to and who sees its issues: first on the Tracker tab, and the only place where
 * it is set. `unsaved`: the board form below holds changes, which a new link would drop with the form.
 */
export function YouTrackProjectPart({ project, isOwner, unsaved }: { project: Project; isOwner: boolean; unsaved: boolean }) {
  const { t } = useTranslation();
  const { query, read, binding } = useBinding(project.id);
  const link = useProjectIntegrations(project.id, isOwner);
  const linked = useShownData(link);
  const [open, setOpen] = useDialog<"project">(linked);
  const waits = useId();
  // An address that names this part (KIN-589): its content came later than the address.
  const { hash } = useLocation();
  const shown = !!read;
  useEffect(() => {
    if (shown && hash === `#${YOUTRACK_ANCHOR}`) document.getElementById(YOUTRACK_ANCHOR)?.scrollIntoView?.();
  }, [shown, hash]);
  return (
    <TrackerPart id={YOUTRACK_ANCHOR} title={t("integrations.youtrackProject")}>
      {(query.isPending || (isOwner && link.isPending)) && <Loading />}
      {query.isError && !read && <ErrorState message={errorMessage(t, query.error)} onRetry={() => void query.refetch()} />}
      {isOwner && link.isError && !linked && <ErrorState message={errorMessage(t, link.error)} onRetry={() => void link.refetch()} />}
      {read && !read.connected && (
        <p className="muted">
          {isOwner ? t("intake.connectFirst") : t("intake.notConnected")} {isOwner && <Link to="/integrations#youtrack-title">{t("intake.openConnection")}</Link>}
        </p>
      )}
      {isOwner && linked && (linked.youtrackProject || !read || read.connected) ? (
        <div className="system-rows">
          <div className="system-row">
            <div>
              <p>{linked.youtrackProject ? <strong>{linked.youtrackProject}</strong> : t("intake.notLinkedOwner")}</p>
              {linked.youtrackProject && linked.boardAccess && (
                <p className="muted small">
                  {t("integrations.boardAccess")}: {t(`integrations.boardAccess_${linked.boardAccess}`)}
                </p>
              )}
              {linked.youtrackLink === "missing" && <p className="warning">{t("integrations.youtrackUnknown", { shortName: linked.youtrackProject })}</p>}
              {unsaved && <p id={waits} className="small">{t("trackerSettings.saveBeforeLink")}</p>}
            </div>
            <Button size="sm" aria-label={t(linked.youtrackProject ? "integrations.changeYoutrackProject" : "integrations.youtrackOfferChoose")} disabled={unsaved} aria-describedby={unsaved ? waits : undefined} onClick={() => setOpen("project")}>
              {t(linked.youtrackProject ? "intake.change" : "intake.choose")}
            </Button>
          </div>
        </div>
      ) : (
        !isOwner && read?.connected && (binding ? <p><strong>{binding.shortName}</strong></p> : <p className="muted">{t("intake.notBound")}</p>)
      )}
      {open && linked && <YouTrackBinding project={project} current={linked.youtrackProject} access={linked.youtrackProject ? linked.boardAccess || "owner" : undefined} onDone={() => setOpen(undefined)} />}
    </TrackerPart>
  );
}

/** How issues of the linked project become tasks: the tag, whether they come in, automatic planning, "run by issue ID". */
export function YouTrackIntakePart({ project, isOwner }: { project: Project; isOwner: boolean }) {
  const { t, i18n } = useTranslation();
  const { read, binding } = useBinding(project.id);
  const [open, setOpen] = useDialog<"tag" | "run">(binding);
  const close = () => setOpen(undefined);
  if (!read || !binding) return null;
  return (
    <TrackerPart title={t("intake.title")}>
      <WaitingNote waiting={read.waiting} binding={binding} />
      <div className="system-rows">
        <Row title={t("intake.triggerTag")} action={isOwner && <Button size="sm" aria-label={t("intake.changeTag")} onClick={() => setOpen("tag")}>{t("intake.change")}</Button>}>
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
          <AutoPlan project={project} on={binding.autoPlan} canEdit={managesYouTrack(project, isOwner)} />
        </div>
        <Row title={t("intake.runTitle")} action={<Button size="sm" aria-label={t("intake.runTitle")} onClick={() => setOpen("run")}>{t("intake.run")}</Button>}>
          {t("intake.runHint")}
        </Row>
      </div>
      {open === "tag" && <TriggerTag project={project} current={binding.triggerTag} onDone={close} />}
      {open === "run" && <RunIssue project={project} shortName={binding.shortName} onDone={close} />}
    </TrackerPart>
  );
}

/** Which YouTrack state a task's state is written as. */
export function YouTrackStatesPart({ project, isOwner }: { project: Project; isOwner: boolean }) {
  const { t } = useTranslation();
  const { binding } = useBinding(project.id);
  const [open, setOpen] = useDialog<"states">(binding);
  if (!binding) return null;
  const states = binding.states ?? {};
  const mapped = TASK_STATES.filter((s) => states[s]);
  return (
    <TrackerPart title={t("intake.statesTitle")}>
      <div className="system-rows">
        <div className="system-row">
          <div>
            {mapped.length === 0 ? (
              <p className="muted">{t("intake.statesNone")}</p>
            ) : (
              <ul className="plain-list">
                {mapped.map((s) => (
                  <li key={s}>{t("intake.stateMapped", { task: t(`tasks.state_${s}`), youtrack: states[s] ?? "" })}</li>
                ))}
              </ul>
            )}
          </div>
          {managesYouTrack(project, isOwner) && (
            <Button size="sm" aria-label={t("intake.changeStates")} onClick={() => setOpen("states")}>
              {t("intake.change")}
            </Button>
          )}
        </div>
      </div>
      {open && <StateMap project={project} states={states} onDone={() => setOpen(undefined)} />}
    </TrackerPart>
  );
}

/** Why recent issues did (not) become tasks. */
export function YouTrackRecentPart({ project }: { project: Project }) {
  const { t } = useTranslation();
  const { read, binding } = useBinding(project.id);
  if (!read || !binding) return null;
  return (
    <TrackerPart title={t("intake.recentTitle")}>
      <Recent data={read} />
    </TrackerPart>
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
      <Disclosure className="learn-more" title={t("ui.learnMore")}>
        <p className="muted">{t("intake.autoPlanMore")}</p>
      </Disclosure>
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
      <Intro text={t("intake.statesHint")} more={t("intake.statesMore")} />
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
