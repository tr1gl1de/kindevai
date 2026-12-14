import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import type { AutonomyPreset, AutonomySetting, AutonomySwitches, ProjectAutonomy, ProjectRepository } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { FormDialog } from "../../ui/FormDialog";
import { Intro } from "../../ui/Intro";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useProjectIntegrations } from "../integrations/api";
import { docsUrl } from "../runners/install";
import { useProjectAutonomy, useSaveAutonomy, useSetPause } from "./api";
import { loosens, resultKeys } from "./result";
import "./autonomy.css";

/**
 * What the project's agents may do without asking (KIN-291): the Owner changes it, a project admin reads it. The page says
 * what is set; the choice itself opens from a button (KIN-315).
 */
export function AutonomyPanel({ projectId, isOwner }: { projectId: string; isOwner: boolean }) {
  const { t } = useTranslation();
  const q = useProjectAutonomy(projectId);
  const integrations = useProjectIntegrations(projectId, isOwner);
  const loading = useFirstLoad(q, integrations);
  // null: the whole project; a name: that repository.
  const [editing, setEditing] = useState<string | null>();
  const a = q.data;
  return (
    <Section
      title={t("autonomy.title")}
      className="autonomy"
      actions={
        a?.canEdit &&
        !loading && (
          <Button variant="primary" onClick={() => setEditing(null)}>
            {t("autonomy.change")}
          </Button>
        )
      }
    >
      <Intro text={t("autonomy.intro")} more={t("autonomy.introMore")} />
      {loading || q.isPending ? (
        <Loading />
      ) : !a ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <div className="autonomy-cards">
          <PauseCard projectId={projectId} a={a} />
          <Now a={a} />
          <MainProtection repositories={integrations.data?.repositories} />
          {(a.repositories.length > 1 || a.repositories.some((r) => r.own)) && <PerRepository a={a} onChange={setEditing} />}
          {!a.canEdit && <p className="muted">{t("autonomy.readOnly")}</p>}
          {editing !== undefined && <AutonomyForm projectId={projectId} a={a} repository={editing} onDone={() => setEditing(undefined)} />}
        </div>
      )}
    </Section>
  );
}

/** The setting in force in plain words, with who set it. */
function Now({ a }: { a: ProjectAutonomy }) {
  const { t } = useTranslation();
  return (
    <Card title={t(`autonomy.preset_${a.project.preset}`)} headingLevel={3}>
      {a.pause && <p className="muted">{t("autonomy.whenResumed")}</p>}
      <WhatHappens s={a.project} />
      {a.exposures.length > 0 && (loosens(ASK, a.project) || a.repositories.some((r) => loosens(ASK, r.inForce))) && (
        // A repository may have become public, or been added, after the Owner confirmed the warning.
        <div className="autonomy-exposed">
          <p>{t("autonomy.exposedNow")}</p>
          <Exposures a={a} />
        </div>
      )}
      {a.project.setAt && <SetBy s={a.project} />}
    </Card>
  );
}

/** What the agent does without asking, when it asks, and what it never does. */
function WhatHappens({ s }: { s: AutonomySwitches }) {
  const { t } = useTranslation();
  const asks = [...(s.start ? [] : (["asks_start"] as const)), ...(s.merge ? [] : (["asks_merge"] as const))];
  const alone = [
    s.start ? "alone_start" : "alone_startLowRisk",
    s.merge ? "alone_merge" : "alone_mergeLowRisk",
    ...(s.releasePr ? (["alone_releasePr"] as const) : []),
  ] as const;
  return (
    <div className="autonomy-steps">
      <Steps title={t("autonomy.alone")} steps={alone.map((k) => t(`autonomy.${k}`))} />
      {asks.length > 0 && <Steps title={t("autonomy.asks")} steps={asks.map((k) => t(`autonomy.${k}`))} />}
      <Steps title={t("autonomy.never")} steps={[t("autonomy.never_main")]} />
      {/* True of every merge, the ones the Owner approves included. */}
      {s.mergeWithoutCi && <p>{t("autonomy.resultWithoutCi")}</p>}
    </div>
  );
}

function Steps({ title, steps }: { title: string; steps: string[] }) {
  const id = useId();
  return (
    <div>
      <p id={id}>
        <strong>{title}</strong>
      </p>
      <ul aria-labelledby={id}>
        {steps.map((x) => (
          <li key={x}>{x}</li>
        ))}
      </ul>
    </div>
  );
}

/**
 * GitHub gives a runner's token the whole repository, not a branch: only a rule on GitHub keeps main out of its reach. The
 * App reads whether there is one; a project admin does not see the repositories' state and reads the general text.
 */
function MainProtection({ repositories }: { repositories?: ProjectRepository[] }) {
  const { t, i18n } = useTranslation();
  const names = (p: "protected" | "unprotected" | "unknown", noBranchRules = false) =>
    (repositories ?? []).filter((r) => (r.github?.protection ?? "unknown") === p && !!r.github?.noBranchRules === noBranchRules).map((r) => r.fullName).join(", ");
  const open = names("unprotected");
  const noRules = names("unprotected", true); // the plan has none (KIN-319): there is no rule to ask for
  const unknown = names("unknown");
  const safe = !!repositories?.length && !open && !unknown && !noRules;
  const onlyNoRules = !!noRules && !open && !unknown;
  return (
    <Card title={t(safe ? "autonomy.mainProtected" : onlyNoRules ? "autonomy.mainNoRulesTitle" : "autonomy.mainTitle")} headingLevel={3} tone={safe ? undefined : "warn"}>
      <p>{t("autonomy.mainText")}</p>
      {open && <p>{t("autonomy.mainOpen", { repositories: open })}</p>}
      {noRules && <p>{t("autonomy.mainNoRules", { repositories: noRules })}</p>}
      {unknown && <p>{t("autonomy.mainUnknown", { repositories: unknown })}</p>}
      {!safe && (
        <a className="tap-link" href={docsUrl(i18n.language, "installation/#protect-main")} target="_blank" rel="noopener noreferrer">
          {t(onlyNoRules ? "autonomy.mainNoRulesHow" : "autonomy.mainHow")}
        </a>
      )}
    </Card>
  );
}

type Repository = ProjectAutonomy["repositories"][number];

function PerRepository({ a, onChange }: { a: ProjectAutonomy; onChange: (repository: string) => void }) {
  const { t } = useTranslation();
  const columns: Column<Repository>[] = [
    { key: "repository", header: t("autonomy.repository"), render: (r) => r.repository },
    {
      key: "mode",
      inList: "below",
      header: t("autonomy.mode"),
      render: (r) => (
        <>
          <strong>{r.own ? t(`autonomy.preset_${r.own.preset}`) : t("autonomy.followProject")}</strong>
          {r.own && <p className="muted small">{resultKeys(r.own).map((k) => t(`autonomy.${k}`)).join(" ")}</p>}
          {r.own?.setAt && <SetBy s={r.own} />}
        </>
      ),
    },
    ...(a.canEdit
      ? [
          {
            key: "actions",
            inList: "actions" as const,
            header: t("members.actions"),
            hideHeader: true,
            className: "cell-actions",
            render: (r: Repository) => (
              <Button size="sm" aria-label={t("autonomy.changeRepository", { repository: r.repository })} onClick={() => onChange(r.repository)}>
                {t("autonomy.change")}
              </Button>
            ),
          },
        ]
      : []),
  ];
  return (
    <Card title={t("autonomy.repositories")} headingLevel={3}>
      <p className="muted">{t("autonomy.repositoriesHint")}</p>
      <DataTable caption={t("autonomy.repositories")} columns={columns} rows={a.repositories} rowKey={(r) => r.repository} />
    </Card>
  );
}

interface Draft extends AutonomySwitches {
  mode: AutonomyPreset;
}
const ASK: AutonomySwitches = { start: false, merge: false, mergeWithoutCi: false, releasePr: false };

const toDraft = (s: AutonomySetting): Draft => ({ mode: s.preset, start: s.start, merge: s.merge, mergeWithoutCi: s.mergeWithoutCi, releasePr: s.releasePr });

function switches(d: Draft): AutonomySwitches {
  if (d.mode === "ask") return ASK;
  if (d.mode === "custom") return { start: d.start, merge: d.merge, mergeWithoutCi: d.mergeWithoutCi, releasePr: d.releasePr };
  return { start: true, merge: true, mergeWithoutCi: d.mergeWithoutCi, releasePr: d.mode === "main" };
}

const pick = ({ start, merge, mergeWithoutCi, releasePr }: AutonomySwitches): AutonomySwitches => ({ start, merge, mergeWithoutCi, releasePr });

/** Changes the project's setting, or one repository's: the rest is sent back as it is. */
function AutonomyForm({ projectId, a, repository, onDone }: {
  projectId: string;
  a: ProjectAutonomy;
  /** null: the project. */
  repository: string | null;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const id = useId();
  const save = useSaveAutonomy(projectId);
  const own = a.repositories.find((r) => r.repository === repository)?.own;
  // A repository without a setting of its own follows the project: null.
  const [initial] = useState<Draft | null>(() => (repository === null ? toDraft(a.project) : own ? toDraft(own) : null));
  const [d, setD] = useState(initial);
  const [warning, setWarning] = useState(false);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();

  const next = {
    project: repository === null && d ? switches(d) : pick(a.project),
    repositories: Object.fromEntries(
      a.repositories.flatMap((r): [string, AutonomySwitches][] => {
        const v = r.repository === repository ? d && switches(d) : r.own && pick(r.own);
        return v ? [[r.repository, v]] : [];
      }),
    ),
  };
  const loosening =
    loosens(a.project, next.project) || a.repositories.some((r) => loosens(r.inForce, next.repositories[r.repository] ?? next.project));

  async function put() {
    setError(undefined);
    try {
      await save.mutateAsync({ ...next, acknowledged: loosening ? a.exposures.map((e) => e.code) : [] });
      notify(t("autonomy.saved"));
      onDone();
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    } finally {
      setWarning(false);
    }
  }

  function submit() {
    if (loosening && a.exposures.length > 0) setWarning(true);
    else void put();
  }

  const choice = (mode: AutonomyPreset | "", label: string, hint: string) => (
    <label key={mode} className="autonomy-choice">
      <input type="radio" name={`${id}-mode`} checked={(d?.mode ?? "") === mode} aria-describedby={`${id}-${mode}`} aria-label={label}
        onChange={() => setD(mode ? { ...(d ?? toDraft(a.project)), mode } : null)} />
      <span>
        <strong>{label}</strong>
        <span className="muted small" id={`${id}-${mode}`}>
          {hint}
        </span>
      </span>
    </label>
  );

  return (
    <>
      <FormDialog
        title={repository === null ? t("autonomy.changeTitle") : t("autonomy.repositoryLabel", { repository })}
        saveLabel={t("autonomy.save")}
        size="lg"
        dirty={JSON.stringify(d && switches(d)) !== JSON.stringify(initial && switches(initial))}
        saving={save.isPending}
        error={error}
        onSubmit={submit}
        onClose={onDone}
      >
        <fieldset className="autonomy-presets">
          <legend className="visually-hidden">{t("autonomy.title")}</legend>
          {repository !== null && choice("", t("autonomy.followProject"), t(`autonomy.preset_${a.project.preset}`))}
          {(["ask", "dev", "main", "custom"] as const).map((mode) => choice(mode, t(`autonomy.preset_${mode}`), t(`autonomy.presetHint_${mode}`)))}
        </fieldset>
        {d && <Switches d={d} onChange={setD} />}
        {/* Polite and always in place, so a changed choice is read out with what it means. */}
        <section aria-live="polite" aria-labelledby={`${id}-result`} className="autonomy-preview">
          <h3 id={`${id}-result`}>{t("autonomy.resultTitle")}</h3>
          <WhatHappens s={d ? switches(d) : a.project} />
        </section>
      </FormDialog>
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
function Switches({ d, onChange }: { d: Draft; onChange: (d: Draft) => void }) {
  const { t } = useTranslation();
  const id = useId();
  if (d.mode === "ask") return null;
  const keys = d.mode === "custom" ? (["start", "merge", "releasePr", "mergeWithoutCi"] as const) : (["mergeWithoutCi"] as const);
  return (
    <fieldset className="autonomy-switches">
      <legend className="visually-hidden">{t("autonomy.steps")}</legend>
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
