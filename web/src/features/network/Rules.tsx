import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { NetworkAssignment, NetworkLevel, NetworkProfile } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { Disclosure } from "../../ui/Disclosure";
import { SelectField } from "../../ui/Field";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { FormDialog } from "../../ui/FormDialog";
import { errorMessage, useShownData } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useListMotion } from "../../ui/motion/useListMotion";
import { useProjects } from "../projects/api";
import { useRunners } from "../runners/api";
import { useAssignNetworkProfile, useNetworkAssignments } from "./api";

/** CLI roles a profile can be assigned to (the most specific level). */
const cliRoles = ["claude", "codex", "zcode"] as const;

interface Place {
  level: NetworkLevel;
  target: string;
  label: string;
}
const SYSTEM = { level: "system", target: "" } as const;
const keyOf = (p: { level: string; target: string }) => `${p.level}:${p.target}`;
const LEVELS: NetworkLevel[] = ["system", "runner", "project", "role"];

/**
 * Where profiles apply (KIN-279): the whole installation and the rules somebody added; a place without a rule follows the
 * wider one and is not listed.
 */
export function Rules({ profiles }: { profiles: NetworkProfile[] }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const assignments = useNetworkAssignments();
  const runners = useRunners();
  const projects = useProjects();
  const assign = useAssignNetworkProfile();
  const motion = useListMotion();
  const [editing, setEditing] = useState<Place | "new">();
  const [removing, setRemoving] = useState<Place>();
  const [error, setError] = useState<string>();
  const data = useShownData(assignments);
  closeWhenRefused(assignments, editing !== undefined, () => setEditing(undefined));
  closeWhenRefused(assignments, removing !== undefined, () => setRemoving(undefined));
  const machines = useShownData(runners);
  const known = useShownData(projects);

  const runner = (id: string, name: string): Place => ({ level: "runner", target: id, label: t("network.runnerNamed", { name }) });
  const project = (id: string, name: string): Place => ({ level: "project", target: id, label: t("network.projectNamed", { name }) });
  const role = (name: string): Place => ({ level: "role", target: name, label: t("network.roleNamed", { name }) });
  const places: Place[] = [
    ...(machines ?? []).filter((r) => r.status === "approved" || r.status === "disabled").map((r) => runner(r.id, r.hostname || r.id)),
    ...(known ?? []).map((p) => project(p.id, p.name)),
    ...cliRoles.map(role),
  ];

  const rules = (data ?? []).filter((a) => a.profileId);
  const profileOf = (p: { level: string; target: string }) => rules.find((a) => keyOf(a) === keyOf(p))?.profileId ?? "";
  const taken = new Set(rules.map(keyOf));
  const system: Place = { ...SYSTEM, label: t("network.level_system") };
  const rows: Place[] = [
    system,
    ...rules
      .filter((a) => a.level !== "system")
      .sort((a, b) => LEVELS.indexOf(a.level) - LEVELS.indexOf(b.level))
      // A machine that is gone may still have its rule: shown by its id, so it can be removed.
      .map((a) => places.find((p) => keyOf(p) === keyOf(a)) ?? (a.level === "project" ? project : a.level === "role" ? role : runner)(a.target, a.target)),
  ];
  const free = places.filter((p) => !taken.has(keyOf(p)));

  async function remove(p: Place) {
    setError(undefined);
    const request = assign.mutateAsync({ level: p.level, target: p.target, profileId: "" });
    motion.expectChange(request);
    try {
      await request;
      notify(t("network.assignmentSaved"));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setRemoving(undefined);
    }
  }

  const columns: Column<Place>[] = [
    { key: "where", header: t("network.ruleWhere"), render: (p) => <strong>{p.label}</strong> },
    {
      key: "profile",
      inList: "facts",
      header: t("network.ruleProfile"),
      render: (p) => {
        const id = profileOf(p);
        return id ? (profiles.find((x) => x.id === id)?.name ?? id) : <span className="muted">{t("network.noneDirect")}</span>;
      },
    },
    {
      key: "actions",
      inList: "actions",
      hideHeader: true,
      className: "cell-actions",
      header: t("network.actions"),
      render: (p) => (
        <div className="row-actions">
          {(profiles.length > 0 || p.level !== "system") && (
            <Button size="sm" aria-label={t("network.changeRule", { where: p.label })} onClick={() => setEditing(p)}>
              {t("network.edit")}
            </Button>
          )}
          {p.level !== "system" && (
            <Button size="sm" variant="ghost" aria-label={t("network.removeRule", { where: p.label })} onClick={() => setRemoving(p)}>
              {t("network.remove")}
            </Button>
          )}
        </div>
      ),
    },
  ];

  return (
    <Section
      title={t("network.assignments")}
      description={t("network.assignmentsIntro")}
      actions={
        data &&
        profiles.length > 0 &&
        free.length > 0 && (
          <Button size="sm" onClick={() => setEditing("new")}>
            {t("network.addRule")}
          </Button>
        )
      }
    >
      <Disclosure className="learn-more" title={t("ui.learnMore")}>
        <p className="muted">{t("network.assignmentsMore")}</p>
      </Disclosure>
      <FormAlert message={error} />
      {assignments.isPending ? (
        <Loading />
      ) : !data ? (
        <ErrorState message={errorMessage(t, assignments.error)} onRetry={() => void assignments.refetch()} />
      ) : (
        <>
          <DataTable caption={t("network.assignments")} columns={columns} rows={rows} rowKey={keyOf} listBelow={480} motion={motion} />
          {profiles.find((p) => p.id === profileOf(SYSTEM))?.enforcement === "strict" && <p className="field-hint">{t("network.strictLocked")}</p>}
        </>
      )}
      {editing && (
        <RuleForm
          place={editing === "new" ? undefined : editing}
          current={editing === "new" ? "" : profileOf(editing)}
          free={free}
          profiles={profiles}
          save={(a) => {
            const request = assign.mutateAsync(a);
            motion.expectChange(request);
            return request;
          }}
          saving={assign.isPending}
          onDone={() => setEditing(undefined)}
        />
      )}
      {removing && (
        <ConfirmDialog
          title={t("network.removeRuleTitle", { where: removing.label })}
          text={t("network.removeRuleText")}
          confirmLabel={t("network.remove")}
          cancelLabel={t("users.cancel")}
          busy={assign.isPending}
          onConfirm={() => void remove(removing)}
          onCancel={() => setRemoving(undefined)}
        />
      )}
    </Section>
  );
}

function RuleForm({ place, current, free, profiles, save, saving, onDone }: {
  /** Undefined: a new rule, its place is chosen here. */
  place?: Place;
  current: string;
  free: Place[];
  profiles: NetworkProfile[];
  save: (a: NetworkAssignment) => Promise<unknown>;
  saving: boolean;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const { errors, show, clear, register } = useFieldErrors(["where", "profile"] as const);
  const [where, setWhere] = useState("");
  const [profileId, setProfileId] = useState(current);
  const [error, setError] = useState<string>();
  const system = place?.level === "system";

  async function submit() {
    setError(undefined);
    const to = place ?? free.find((p) => keyOf(p) === where);
    if (!to || (!profileId && !system)) {
      show({ ...(to ? {} : { where: t("network.chooseWhere") }), ...(profileId || system ? {} : { profile: t("network.chooseProfile") }) });
      return;
    }
    try {
      await save({ level: to.level, target: to.target, profileId });
      notify(t("network.assignmentSaved"));
      onDone();
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={place ? t("network.ruleTitle", { where: place.label }) : t("network.newRule")}
      saveLabel={t("network.saveRule")}
      size="sm"
      dirty={where !== "" || profileId !== current}
      saving={saving}
      error={error}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      {!place && (
        <SelectField
          ref={register("where")}
          label={t("network.ruleWhere")}
          hint={t("network.ruleWhereHint")}
          error={errors.where}
          value={where}
          onChange={(e) => {
            setWhere(e.target.value);
            clear("where");
          }}
        >
          <option value="">{t("network.chooseWhere")}</option>
          {(["runner", "project", "role"] as const).map((level) => {
            const list = free.filter((p) => p.level === level);
            return (
              list.length > 0 && (
                <optgroup key={level} label={t(`network.group_${level}`)}>
                  {list.map((p) => (
                    <option key={keyOf(p)} value={keyOf(p)}>
                      {p.label}
                    </option>
                  ))}
                </optgroup>
              )
            );
          })}
        </SelectField>
      )}
      <SelectField
        ref={register("profile")}
        label={t("network.ruleProfile")}
        error={errors.profile}
        value={profileId}
        onChange={(e) => {
          setProfileId(e.target.value);
          clear("profile");
        }}
      >
        {system ? <option value="">{t("network.noneDirect")}</option> : !current && <option value="">{t("network.chooseProfile")}</option>}
        {profiles.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </SelectField>
    </FormDialog>
  );
}
