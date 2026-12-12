import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { AutonomyPreset, AutonomySetting, AutonomySwitches, ProjectAutonomy } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { Card, Section } from "../../../ui/Card";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { SelectField } from "../../../ui/Field";
import { FormFooter } from "../../../ui/FormFooter";
import { Intro } from "../../../ui/Intro";
import { ErrorState, FormAlert, Loading } from "../../../ui/feedback";
import { errorMessage } from "../../../ui/errors";
import { formatDateTime } from "../../../ui/format";
import { useNotify } from "../../../ui/notify";
import { StepUpDialog } from "../../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../../identity/stepUp";
import { useProjectAutonomy, useSaveAutonomy, useSetPause } from "./api";
import { loosens, resultKeys } from "./result";
import "./autonomy.css";

/** What the project's agents may do without asking (KIN-291): the Owner changes it, a project admin reads it. */
export function AutonomyPanel({ projectId }: { projectId: string }) {
  const { t } = useTranslation();
  const q = useProjectAutonomy(projectId);
  return (
    <Section title={t("autonomy.title")} className="autonomy">
      <Intro text={t("autonomy.intro")} more={t("autonomy.introMore")} />
      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <AutonomyForm key={JSON.stringify([q.data.project, q.data.repositories])} projectId={projectId} a={q.data} />
      )}
    </Section>
  );
}

interface Draft extends AutonomySwitches {
  mode: AutonomyPreset;
}
/** A repository's draft; null follows the project. */
type Drafts = { project: Draft; repositories: Record<string, Draft | null> };

const ASK: AutonomySwitches = { start: false, merge: false, mergeWithoutCi: false, releasePr: false };

const toDraft = (s: AutonomySetting): Draft => ({ mode: s.preset, start: s.start, merge: s.merge, mergeWithoutCi: s.mergeWithoutCi, releasePr: s.releasePr });

function switches(d: Draft): AutonomySwitches {
  if (d.mode === "ask") return ASK;
  if (d.mode === "custom") return { start: d.start, merge: d.merge, mergeWithoutCi: d.mergeWithoutCi, releasePr: d.releasePr };
  return { start: true, merge: true, mergeWithoutCi: d.mergeWithoutCi, releasePr: d.mode === "main" };
}

const body = (d: Drafts) => ({
  project: switches(d.project),
  repositories: Object.fromEntries(Object.entries(d.repositories).flatMap(([name, r]) => (r ? [[name, switches(r)]] : []))),
});

function AutonomyForm({ projectId, a }: { projectId: string; a: ProjectAutonomy }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const id = useId();
  const save = useSaveAutonomy(projectId);
  const initial: Drafts = {
    project: toDraft(a.project),
    repositories: Object.fromEntries(a.repositories.map((r) => [r.repository, r.own && toDraft(r.own)])),
  };
  const [d, setD] = useState(initial);
  const [warning, setWarning] = useState(false);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();
  const next = body(d);
  const shown = switches(d.project);
  const dirty = JSON.stringify(next) !== JSON.stringify(body(initial));
  // One repository follows the project's setting; a value of its own is shown so that it can be seen and removed.
  const perRepository = a.repositories.length > 1 || a.repositories.some((r) => r.own);

  const loosening =
    loosens(a.project, next.project) ||
    a.repositories.some((r) => loosens(r.inForce, next.repositories[r.repository] ?? next.project));

  async function put() {
    setError(undefined);
    try {
      await save.mutateAsync({ ...next, acknowledged: loosening ? a.exposures.map((e) => e.code) : [] });
      notify(t("autonomy.saved"));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    } finally {
      setWarning(false);
    }
  }

  function submit(ev: FormEvent) {
    ev.preventDefault();
    if (loosening && a.exposures.length > 0) setWarning(true);
    else void put();
  }

  return (
    <>
      <PauseCard projectId={projectId} a={a} />
      <form noValidate onSubmit={submit} aria-label={t("autonomy.title")}>
        <FormAlert message={error} />
        <fieldset className="autonomy-presets" disabled={!a.canEdit}>
          <legend className="visually-hidden">{t("autonomy.title")}</legend>
          {(["ask", "dev", "main", "custom"] as const).map((mode) => (
            <label key={mode} className="autonomy-choice">
              <input type="radio" name={`${id}-mode`} checked={d.project.mode === mode} aria-describedby={`${id}-${mode}`}
                aria-label={t(`autonomy.preset_${mode}`)} onChange={() => setD({ ...d, project: { ...d.project, mode } })} />
              <span>
                <strong>{t(`autonomy.preset_${mode}`)}</strong>
                <span className="muted small" id={`${id}-${mode}`}>
                  {t(`autonomy.presetHint_${mode}`)}
                </span>
              </span>
            </label>
          ))}
        </fieldset>
        <Switches d={d.project} disabled={!a.canEdit} onChange={(project) => setD({ ...d, project })} />
        <Card title={t("autonomy.resultTitle")} headingLevel={3}>
          {/* A polite status that stays in place, so a changed choice is read out with what it means. */}
          <output className="autonomy-result">
            {resultKeys(shown).map((k, i) => (
              <span key={k} className={i === 0 ? undefined : "muted"}>
                {t(`autonomy.${k}`)}
              </span>
            ))}
          </output>
          {a.exposures.length > 0 && (loosens(ASK, a.project) || a.repositories.some((r) => loosens(ASK, r.inForce))) && (
            // A repository may have become public, or been added, after the Owner confirmed the warning.
            <>
              <p>{t("autonomy.exposedNow")}</p>
              <Exposures a={a} />
            </>
          )}
          {a.project.setAt && <SetBy s={a.project} />}
        </Card>
        {perRepository && (
          <div className="autonomy-per-repository">
            <h3>{t("autonomy.repositories")}</h3>
            <p className="muted">{t("autonomy.repositoriesHint")}</p>
            <div className="autonomy-repositories">
              {a.repositories.map((r) => {
                const own = d.repositories[r.repository] ?? null;
                const set = (v: Draft | null) => setD({ ...d, repositories: { ...d.repositories, [r.repository]: v } });
                return (
                  <Card key={r.repository}>
                    <SelectField
                      label={t("autonomy.repositoryLabel", { repository: r.repository })}
                      measure="full"
                      disabled={!a.canEdit}
                      value={own?.mode ?? ""}
                      onChange={(e) =>
                        set(e.target.value ? { ...(own ?? d.project), mode: e.target.value as AutonomyPreset } : null)
                      }
                    >
                      <option value="">{t("autonomy.followProject")}</option>
                      {(["ask", "dev", "main", "custom"] as const).map((mode) => (
                        <option key={mode} value={mode}>
                          {t(`autonomy.preset_${mode}`)}
                        </option>
                      ))}
                    </SelectField>
                    {own && <Switches d={own} disabled={!a.canEdit} name={r.repository} onChange={set} />}
                    {own && <p className="muted small">{t(`autonomy.${resultKeys(switches(own))[0]}`)}</p>}
                    {r.own?.setAt && <SetBy s={r.own} />}
                  </Card>
                );
              })}
            </div>
          </div>
        )}
        {a.canEdit ? (
          <FormFooter dirty={dirty} saving={save.isPending} label={t("autonomy.save")} sticky={dirty} />
        ) : (
          <p className="muted">{t("autonomy.readOnly")}</p>
        )}
      </form>
      {warning && (
        <ConfirmDialog
          title={t("autonomy.warnTitle")}
          text={t("autonomy.warnText")}
          confirmLabel={t("autonomy.warnConfirm")}
          cancelLabel={t("autonomy.cancel")}
          busy={save.isPending}
          onConfirm={() => void put()}
          onCancel={() => setWarning(false)}
        >
          <Exposures a={a} />
        </ConfirmDialog>
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("autonomy.stepUpSave")}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void put();
          }}
        />
      )}
    </>
  );
}

function Exposures({ a }: { a: ProjectAutonomy }) {
  const { t } = useTranslation();
  return (
    <ul>
      {a.exposures.map((e) => (
        <li key={e.code}>{t(`autonomy.warn_${e.code}`, { repositories: e.repositories.join(", ") })}</li>
      ))}
    </ul>
  );
}

function SetBy({ s }: { s: AutonomySetting }) {
  const { t, i18n } = useTranslation();
  return <p className="muted small">{t("autonomy.setBy", { by: s.setBy, at: formatDateTime(s.setAt ?? "", i18n.language) })}</p>;
}

/** The steps of a custom setting, and the separate "no CI" switch of anything that does not ask at every step. */
function Switches({ d, disabled, name, onChange }: {
  d: Draft;
  disabled: boolean;
  /** The repository, when it is not the project's setting. */
  name?: string;
  onChange: (d: Draft) => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  if (d.mode === "ask") return null;
  const keys = d.mode === "custom" ? (["start", "merge", "releasePr", "mergeWithoutCi"] as const) : (["mergeWithoutCi"] as const);
  return (
    <fieldset className="autonomy-switches" disabled={disabled}>
      <legend className="visually-hidden">{name ? t("autonomy.repositoryLabel", { repository: name }) : t("autonomy.title")}</legend>
      {keys.map((k) => (
        <label key={k} className="autonomy-choice">
          <input type="checkbox" checked={d[k]} aria-label={t(`autonomy.switch_${k}`)}
            aria-describedby={k === "mergeWithoutCi" ? `${id}-ci` : undefined}
            onChange={(e) => onChange({ ...d, [k]: e.target.checked })} />
          <span>
            {t(`autonomy.switch_${k}`)}
            {k === "mergeWithoutCi" && (
              <span className="muted small" id={`${id}-ci`}>
                {t("autonomy.switchHint_mergeWithoutCi")}
              </span>
            )}
          </span>
        </label>
      ))}
    </fieldset>
  );
}

function PauseCard({ projectId, a }: { projectId: string; a: ProjectAutonomy }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const pause = useSetPause(projectId);
  const [confirm, setConfirm] = useState(false);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();

  async function set(paused: boolean) {
    setError(undefined);
    try {
      await pause.mutateAsync(paused);
      notify(t(paused ? "autonomy.paused" : "autonomy.resumed"));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    } finally {
      setConfirm(false);
    }
  }

  if (!a.pause && !a.canEdit) return null;
  return (
    <>
      <FormAlert message={error} />
      {a.pause ? (
        <Card tone="warn">
          <p>{t("autonomy.resultPaused")}</p>
          <p className="muted small">{t("autonomy.pausedBy", { by: a.pause.by, at: formatDateTime(a.pause.at, i18n.language) })}</p>
          {a.canEdit && (
            <Button onClick={() => setConfirm(true)} loading={pause.isPending} loadingText={t("form.submitting")}>
              {t("autonomy.resume")}
            </Button>
          )}
        </Card>
      ) : (
        <div className="autonomy-pause">
          <Button onClick={() => void set(true)} loading={pause.isPending} loadingText={t("form.submitting")}>
            {t("autonomy.pause")}
          </Button>
          <span className="field-hint">{t("autonomy.pauseHint")}</span>
        </div>
      )}
      {confirm && (
        <ConfirmDialog
          title={t("autonomy.resumeTitle")}
          text={t("autonomy.resumeText")}
          tone="primary"
          confirmLabel={t("autonomy.resume")}
          cancelLabel={t("autonomy.cancel")}
          busy={pause.isPending}
          onConfirm={() => void set(false)}
          onCancel={() => setConfirm(false)}
        />
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("autonomy.stepUpResume")}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void set(false);
          }}
        />
      )}
    </>
  );
}
