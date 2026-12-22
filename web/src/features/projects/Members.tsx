import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Member, Project, ProjectRole } from "../../api/types";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { SelectField, TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { FormDialog } from "../../ui/FormDialog";
import { errorMessage, validationMessage, useLoadFailed } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useListMotion } from "../../ui/motion/useListMotion";
import { useNotify } from "../../ui/notify";
import { useMembers, useRemoveMember, useSetMember } from "./api";
import { RoleLabel } from "./RoleLabel";

/** Who works in the project and as what; the Owner adds people and changes their role in a dialog (KIN-315). */
export function Members({ project, canManage }: { project: Project; canManage: boolean }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const members = useMembers(project.id, true);
  const failed = useLoadFailed(members);
  const remove = useRemoveMember(project.id);
  const [confirm, setConfirm] = useState<string | null>(null);
  const [removeError, setRemoveError] = useState<string>();
  const [form, setForm] = useState<Member | "new">();
  const heading = useRef<HTMLHeadingElement>(null);
  const motion = useListMotion();

  async function doRemove(login: string) {
    setRemoveError(undefined);
    try {
      const removal = remove.mutateAsync(login);
      motion.expectChange(removal);
      await removal;
      notify(t("members.removed", { login, project: project.name }));
    } catch (err) {
      if (isApiError(err, "membership_not_found")) {
        // Someone else removed them already: the outcome the user wanted.
        await members.refetch();
        notify(t("members.removed", { login, project: project.name }));
      } else {
        setRemoveError(errorMessage(t, err));
      }
    } finally {
      setConfirm(null);
      // The row (and its button) is gone; keep keyboard focus in the section.
      queueMicrotask(() => heading.current?.focus());
    }
  }

  // A refusal closes what was open for good: the right given back asks nobody to confirm a removal.
  if (failed && (form || confirm)) {
    setForm(undefined);
    setConfirm(null);
  }

  const columns: Column<Member>[] = [
    { key: "login", header: t("members.login"), render: (m) => m.login, sortValue: (m) => m.login },
    { key: "role", inList: "facts", header: t("members.role"), render: (m) => <RoleLabel role={m.role} /> },
    ...(canManage
      ? [
          {
            key: "actions",
            header: t("members.actions"),
            hideHeader: true,
            className: "cell-actions",
            render: (m: Member) => (
              <span className="row-actions">
                <Button size="sm" aria-label={t("members.changeRoleLabel", { login: m.login })} onClick={() => setForm(m)}>
                  {t("members.changeRole")}
                </Button>
                <Button variant="danger" size="sm" aria-label={t("members.removeLabel", { login: m.login })} onClick={() => setConfirm(m.login)}>
                  {t("members.remove")}
                </Button>
              </span>
            ),
          },
        ]
      : []),
  ];

  return (
    <section aria-labelledby="members-title" className="page-section">
      <div className="section-head">
        <h2 id="members-title" ref={heading} tabIndex={-1}>
          {t("members.title")}
        </h2>
        {canManage && !failed && (
          <Button variant="primary" onClick={() => setForm("new")}>
            {t("members.add")}
          </Button>
        )}
      </div>
      <FormAlert message={removeError} />
      <DataTable
        caption={t("members.title")}
        columns={columns}
        rows={failed ? undefined : members.data}
        rowKey={(m) => m.userId}
        motion={motion}
        error={failed ? <ErrorState message={errorMessage(t, members.error)} onRetry={() => void members.refetch()} /> : undefined}
        empty={<EmptyState title={t("members.empty")} mood="none" level={3} />}
      />
      {form && (
        <MemberForm project={project} member={form === "new" ? undefined : form} onSave={motion.expectChange} onDone={() => setForm(undefined)} />
      )}
      {confirm && (
        <ConfirmDialog
          title={t("members.confirmTitle", { login: confirm, project: project.name })}
          text={t("members.confirmText")}
          confirmLabel={t("members.remove")}
          cancelLabel={t("members.cancel")}
          busy={remove.isPending}
          onConfirm={() => void doRemove(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
    </section>
  );
}

const fields = ["login", "role"] as const;

/** Adds a person, or gives a member another role: the server sets the role either way. */
function MemberForm({ project, member, onSave, onDone }: {
  project: Project;
  member?: Member;
  /** The list is about to change. */
  onSave: (request: Promise<unknown>) => void;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const setMember = useSetMember(project.id);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [login, setLogin] = useState(member?.login ?? "");
  const [role, setRole] = useState<ProjectRole>(member?.role ?? "member");
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    if (!login.trim()) {
      show({ login: t("form.enter.memberLogin") });
      return;
    }
    try {
      const saving = setMember.mutateAsync({ login: login.trim().toLowerCase(), role });
      onSave(saving);
      const m = await saving;
      notify(
        member
          ? t("members.roleChanged", { login: m.login, role: t(`projects.role_${m.role}`) })
          : t("members.added", { login: m.login, project: project.name, role: t(`projects.role_${m.role}`) }),
      );
      onDone();
    } catch (err) {
      const field = isApiError(err, "user_not_found")
        ? t("validation.user_not_found")
        : isApiError(err, "validation") && err.field === "login"
          ? (validationMessage(t, err.detail) ?? t("errors.unknown"))
          : undefined;
      if (field && !member) show({ login: field });
      else if (isApiError(err, "validation") && err.field === "role") show({ role: t("validation.role_unknown") });
      else setFormError(field ?? errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={member ? t("members.changeRoleLabel", { login: member.login }) : t("members.add")}
      saveLabel={t(member ? "members.saveRole" : "members.add")}
      size="sm"
      dirty={member ? role !== member.role : login.trim() !== ""}
      saving={setMember.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      {!member && (
        <TextField
          ref={register("login")}
          label={t("members.login")}
          error={errors.login}
          autoCapitalize="none"
          spellCheck={false}
          value={login}
          onChange={(e) => {
            setLogin(e.target.value);
            clear("login");
          }}
        />
      )}
      <SelectField
        ref={register("role")}
        label={t("members.role")}
        hint={t(`invitations.roleHint_${role === "project_admin" ? "project_admin" : "member"}`)}
        error={errors.role}
        value={role}
        onChange={(e) => setRole(e.target.value as ProjectRole)}
      >
        <option value="member">{t("projects.role_member")}</option>
        <option value="project_admin">{t("projects.role_project_admin")}</option>
      </SelectField>
    </FormDialog>
  );
}
