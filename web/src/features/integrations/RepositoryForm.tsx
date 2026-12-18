import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { Project, ProjectRepository, RepositoryRole } from "../../api/types";
import { SelectField, TextAreaField, TextField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useUpdateRepository } from "./api";
import { fieldError } from "./fieldError";

/** The server's roles (internal/integrations/domain/repositoryrole.go). */
export const REPOSITORY_ROLES: RepositoryRole[] = ["backend", "frontend", "mobile", "service", "library", "infrastructure", "docs", "other"];
const MAX_DESCRIPTION = 500;

const fields = ["role", "description", "integrationBranch", "testCommand"] as const;
type F = (typeof fields)[number];

/** What the repository is, where agents work in it and how its tests run (KIN-324). */
export function RepositoryForm({ project, repo, onDone }: { project: Project; repo: ProjectRepository; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const update = useUpdateRepository(project.id);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const start = { role: repo.role ?? "", description: repo.description ?? "", integrationBranch: repo.integrationBranch, testCommand: repo.testCommand ?? "" };
  const [values, setValues] = useState<Record<F, string>>(start);
  const [formError, setFormError] = useState<string>();

  async function submit() {
    setFormError(undefined);
    if (!values.integrationBranch.trim()) {
      show({ integrationBranch: t("form.enter.integrationBranch") });
      return;
    }
    try {
      const r = await update.mutateAsync({
        repoId: repo.id,
        integrationBranch: values.integrationBranch.trim(),
        testCommand: values.testCommand.trim(),
        // What was not touched is not sent: GitHub's description keeps following GitHub, a role this page does not know stays.
        ...(values.role !== start.role && { role: values.role as RepositoryRole | "" }),
        // One line: a pasted line break is a space.
        ...(values.description !== start.description && { description: values.description.replace(/\s+/g, " ").trim() }),
      });
      notify(t("repositories.saved", { repo: r.fullName }));
      onDone();
    } catch (err) {
      const field = isApiError(err, "validation") ? fields.find((f) => f === err.field) : undefined;
      if (field && isApiError(err)) show({ [field]: fieldError(t, err.detail) });
      else setFormError(errorMessage(t, err));
    }
  }

  const bind = (f: F) => ({
    ref: register(f),
    error: errors[f],
    value: values[f],
    onChange: (e: { target: { value: string } }) => {
      setValues((v) => ({ ...v, [f]: e.target.value }));
      clear(f);
    },
  });
  const plain = { autoCapitalize: "none", autoComplete: "off", spellCheck: false };

  return (
    <FormDialog
      title={t("repositories.editLabel", { repo: repo.fullName })}
      saveLabel={t("integrations.saveBranch")}
      dirty={fields.some((f) => values[f].trim() !== start[f])}
      saving={update.isPending}
      error={formError}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <SelectField label={t("repositories.role")} {...bind("role")}>
        <option value="">{t("repositories.role_none")}</option>
        {REPOSITORY_ROLES.map((r) => (
          <option key={r} value={r}>
            {t(`repositories.role_${r}`)}
          </option>
        ))}
      </SelectField>
      <TextAreaField
        label={t("repositories.description")}
        hint={t(repo.descriptionFromGithub ? "repositories.descriptionFromGithub" : "repositories.descriptionHint")}
        rows={3}
        maxLength={MAX_DESCRIPTION}
        {...bind("description")}
      />
      <TextField label={t("integrations.integrationBranch")} {...plain} {...bind("integrationBranch")} />
      <TextField label={t("integrations.testCommand")} hint={t("integrations.testCommandHint")} {...plain} {...bind("testCommand")} />
    </FormDialog>
  );
}
