import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import type { AutonomyExposure, AutonomyLevel, AutonomySetting, AutonomySwitches, ProjectAutonomy, ProjectRepository } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { ExternalLink } from "../../ui/ExternalLink";
import { FormDialog } from "../../ui/FormDialog";
import { Intro } from "../../ui/Intro";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { FieldGroup } from "../../ui/FieldGroup";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useProjectIntegrations } from "../integrations/api";
import { docsUrl } from "../runners/install";
import { useProjectAutonomy, useSaveAutonomy, useSetPause } from "./api";
import { SdkInstallCard } from "./SdkInstallCard";
import { MembersCard } from "./MembersCard";
import { levelLabel, loosens, pick, resultKeys } from "./result";
import { Disclosure } from "../../ui/Disclosure";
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
          <MembersCard projectId={projectId} a={a} />
          {/* The API answers the Owner only: nobody else is shown, or asks for, the switch. */}
          {isOwner && <SdkInstallCard projectId={projectId} />}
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
    <Card title={levelLabel(t, a.project)} headingLevel={3} flat>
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
  // The agent starts on its own whatever is set, and merges by itself only in Full, where the risk policy still holds.
  const asks = [s.merge ? "asks_mergeRisky" : "asks_mergeAll"] as const;
  const alone = [
    "alone_start",
    ...(s.merge ? (["alone_merge"] as const) : []),
    ...(s.releasePr ? (["alone_releasePr"] as const) : []),
    ...(s.bypassPermissions ? (["alone_bypass"] as const) : []),
    ...(s.autoDecide ? (["alone_autoDecide"] as const) : []),
  ] as const;
  return (
    <div className="autonomy-steps">
      <Steps title={t("autonomy.alone")} steps={alone.map((k) => t(`autonomy.${k}`))} />
      <Steps title={t("autonomy.asks")} steps={asks.map((k) => t(`autonomy.${k}`))} />
      <Steps title={t("autonomy.never")} steps={[t("autonomy.never_main")]} />
      {/* True of every merge, the ones the Owner approves included (KIN-436). */}
      <p>{t(s.requireCi ? "autonomy.resultRequireCi" : "autonomy.resultWithoutCi")}</p>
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
    <Card title={t(safe ? "autonomy.mainProtected" : onlyNoRules ? "autonomy.mainNoRulesTitle" : "autonomy.mainTitle")} headingLevel={3} tone={safe ? undefined : "warn"} flat={safe}>
      <p>{t("autonomy.mainText")}</p>
      {open && <p>{t("autonomy.mainOpen", { repositories: open })}</p>}
      {noRules && <p>{t("autonomy.mainNoRules", { repositories: noRules })}</p>}
      {unknown && <p>{t("autonomy.mainUnknown", { repositories: unknown })}</p>}
      {!safe && (
        <ExternalLink className="tap-link" href={docsUrl(i18n.language, "installation/#protect-main")}>
          {t(onlyNoRules ? "autonomy.mainNoRulesHow" : "autonomy.mainHow")}
        </ExternalLink>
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
          <strong>{r.own ? levelLabel(t, r.own) : t("autonomy.followProject")}</strong>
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
    <Card title={t("autonomy.repositories")} headingLevel={3} flat>
      <p className="muted">{t("autonomy.repositoriesHint")}</p>
      <DataTable caption={t("autonomy.repositories")} columns={columns} rows={a.repositories} rowKey={(r) => r.repository} />
    </Card>
  );
}

interface Draft extends AutonomySwitches {
  mode: AutonomyLevel;
}

const ASK: AutonomySwitches = { start: false, merge: false, requireCi: false, releasePr: false, bypassPermissions: false, autoDecide: false };

const toDraft = (s: AutonomySetting): Draft => ({ mode: s.level, start: s.start, merge: s.merge, requireCi: s.requireCi, releasePr: s.releasePr,
  bypassPermissions: !!s.bypassPermissions, autoDecide: !!s.autoDecide });

/**
 * The draft as the API takes it. "Require CI", the CLI permission bypass (KIN-479) and how the agent's questions are
 * answered (KIN-482) belong to every mode.
 */
function switches(d: Draft): AutonomySwitches {
  const own = { requireCi: d.requireCi, bypassPermissions: !!d.bypassPermissions, autoDecide: !!d.autoDecide };
  if (d.mode === "custom") return { start: d.start, merge: d.merge, releasePr: d.releasePr, ...own }; // legacy, kept as stored
  return { start: true, merge: d.mode === "full", releasePr: d.mode === "full", ...own };
}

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
  // Only a stored legacy combination is offered as a third choice, so it can be kept until the owner picks a level.
  const legacy = initial?.mode === "custom" ? (repository === null ? a.project : own) : undefined;
  const [warning, setWarning] = useState(false);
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
  // KIN-479: switching the CLI permission bypass on always has its own warning, whatever else the project exposes.
  const gainsBypass =
    (!!next.project.bypassPermissions && !a.project.bypassPermissions) ||
    a.repositories.some((r) => !!(next.repositories[r.repository] ?? next.project).bypassPermissions && !r.inForce.bypassPermissions);
  const warnings: AutonomyExposure[] = [
    ...(loosening ? a.exposures.map((e) => e.code) : []),
    ...(gainsBypass ? (["cli_permission_bypass"] as const) : []),
  ];

  async function put() {
    setError(undefined);
    try {
      await save.mutateAsync({ ...next, acknowledged: warnings });
      notify(t("autonomy.saved"));
      onDone();
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setWarning(false);
    }
  }

  function submit() {
    if (warnings.length > 0) setWarning(true);
    else void put();
  }

  // "project": the repository follows the project's level (no draft of its own).
  const choice = (mode: AutonomyLevel | "project", label: string, hint: string) => (
    <Radio key={mode} value={mode} note={hint}>
      <strong>{label}</strong>
    </Radio>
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
        <RadioGroup layout="spaced" legend={t("autonomy.title")} hideLegend name={`${id}-mode`} value={d?.mode ?? "project"}
          onValueChange={(mode) => {
            if (mode === "project") return setD(null);
            const base = d ?? initial ?? toDraft(a.project);
            // The legacy choice stands for this setting's own stored steps, not for the project's.
            const legacySteps = mode === "custom" && initial?.mode === "custom" ? { start: initial.start, merge: initial.merge, releasePr: initial.releasePr } : {};
            setD({ ...base, ...legacySteps, mode });
          }}>
          {repository !== null && choice("project", t("autonomy.followProject"), levelLabel(t, a.project))}
          {(["review", "full"] as const).map((mode) => choice(mode, t(`autonomy.level_${mode}`), t(`autonomy.levelHint_${mode}`)))}
          {legacy && choice("custom", levelLabel(t, legacy), t("autonomy.levelHint_custom"))}
        </RadioGroup>
        {d && <Additional d={d} onChange={setD} />}
        {/* Polite and always in place, so a changed choice is read out with what it means. */}
        <section aria-live="polite" aria-labelledby={`${id}-result`} className="autonomy-preview">
          <h3 id={`${id}-result`}>{t("autonomy.resultTitle")}</h3>
          <WhatHappens s={d ? switches(d) : a.project} />
        </section>
      </FormDialog>
      {warning && (
        <ConfirmDialog
          title={t("autonomy.warnTitle")}
          text={t(warnings.some((w) => w !== "cli_permission_bypass") ? "autonomy.warnText" : "autonomy.warnTextBypass")}
          confirmLabel={t("autonomy.warnConfirm")}
          cancelLabel={t("autonomy.cancel")}
          busy={save.isPending}
          onConfirm={() => void put()}
          onCancel={() => setWarning(false)}
        >
          <Exposures a={a} bypass={gainsBypass} />
        </ConfirmDialog>
      )}
    </>
  );
}

function Exposures({ a, bypass }: { a: ProjectAutonomy; bypass?: boolean }) {
  const { t } = useTranslation();
  return (
    <ul>
      {a.exposures.map((e) => (
        <li key={e.code}>{t(`autonomy.warn_${e.code}`, { repositories: e.repositories.join(", ") })}</li>
      ))}
      {bypass && <li>{t("autonomy.warn_cli_permission_bypass")}</li>}
    </ul>
  );
}

function SetBy({ s }: { s: AutonomySetting }) {
  const { t, i18n } = useTranslation();
  return <p className="muted small">{t("autonomy.setBy", { by: s.setBy, at: formatDateTime(s.setAt ?? "", i18n.language) })}</p>;
}

/**
 * The questions few change, folded: "require CI", how the agent's questions are answered and how its CLI runs. The title
 * names whatever differs from the default, so nothing is switched on out of sight (KIN-570).
 */
function Additional({ d, onChange }: { d: Draft; onChange: (d: Draft) => void }) {
  const { t } = useTranslation();
  const changed = [
    ...(d.requireCi ? (["more_requireCi"] as const) : []),
    ...(d.autoDecide ? (["more_autoDecide"] as const) : []),
    ...(d.bypassPermissions ? (["more_bypass"] as const) : []),
  ];
  return (
    <Disclosure title={t("autonomy.more")}
      meta={changed.length > 0 && changed.map((k) => t(`autonomy.${k}`)).join(", ")}>
      <div className="stack">
        <Switches d={d} onChange={onChange} />
        <DecideField d={d} onChange={onChange} />
        <BypassField d={d} onChange={onChange} />
      </div>
    </Disclosure>
  );
}

/** The separate "require CI" switch of every level (KIN-436). */
function Switches({ d, onChange }: { d: Draft; onChange: (d: Draft) => void }) {
  const { t } = useTranslation();
  return (
    <FieldGroup layout="spaced" legend={t("autonomy.steps")} hideLegend>
      <Checkbox checked={d.requireCi} note={t("autonomy.switchHint_requireCi")} onCheckedChange={(on) => onChange({ ...d, requireCi: on })}>
        {t("autonomy.switch_requireCi")}
      </Checkbox>
    </FieldGroup>
  );
}

/**
 * What happens when the agent asks the owner to decide (KIN-482): a question of its own, two plain answers. The hint of
 * each says where the answer comes from and what always still waits, so nobody reads "take" as "never ask".
 */
function DecideField({ d, onChange }: { d: Draft; onChange: (d: Draft) => void }) {
  const { t } = useTranslation();
  const id = useId();
  return (
    <RadioGroup layout="spaced" className="autonomy-question" legend={t("autonomy.decideLegend")} name={`${id}-decide`}
      value={d.autoDecide ? "take" : "wait"} onValueChange={(v) => onChange({ ...d, autoDecide: v === "take" })}>
      {(["wait", "take"] as const).map((v) => (
        <Radio key={v} value={v} note={t(`autonomy.decideHint_${v}`)}>
          <strong>{t(`autonomy.decide_${v}`)}</strong>
        </Radio>
      ))}
    </RadioGroup>
  );
}

/**
 * The AI CLI without its permission prompts (KIN-479): a question of its own, apart from which steps need you. Checked, it
 * says at once what it means, in plain words, right under the box: where it works, what happens elsewhere, what still holds.
 */
function BypassField({ d, onChange }: { d: Draft; onChange: (d: Draft) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const warnId = `${id}-warn`;
  const on = !!d.bypassPermissions;
  return (
    <FieldGroup legend={t("autonomy.bypassLegend")} className="autonomy-question">
      <Checkbox checked={on} aria-describedby={on ? warnId : undefined} note={t("autonomy.switchHint_bypassPermissions")} onCheckedChange={(v) => onChange({ ...d, bypassPermissions: v })}>
        {t("autonomy.switch_bypassPermissions")}
      </Checkbox>
      {on && (
        <div className="autonomy-bypass-means">
          <p id={warnId}>
            <strong>{t("autonomy.bypassWarnTitle")}</strong> {t("autonomy.bypassWarn")}
          </p>
          <p id={id}>
            <strong>{t("autonomy.bypassMeans")}</strong>
          </p>
          <ul aria-labelledby={id}>
            {(["sandbox", "refused", "steer", "readOnly", "revoke", "steps"] as const).map((k) => (
              <li key={k}>{t(`autonomy.bypassMeans_${k}`)}</li>
            ))}
          </ul>
        </div>
      )}
    </FieldGroup>
  );
}

function PauseCard({ projectId, a }: { projectId: string; a: ProjectAutonomy }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const pause = useSetPause(projectId);
  const [confirm, setConfirm] = useState(false);
  const [error, setError] = useState<string>();

  async function set(paused: boolean) {
    setError(undefined);
    try {
      await pause.mutateAsync(paused);
      notify(t(paused ? "autonomy.paused" : "autonomy.resumed"));
    } catch (err) {
      setError(errorMessage(t, err));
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
        <div className="row autonomy-pause">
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
    </>
  );
}
