import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError } from "../../api/client";
import type { ProjectIntegrations, ProjectRepository } from "../../api/types";
import { Button } from "../../ui/Button";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { invalidateRepositories, projectPath } from "./api";

/** The owner/name GitHub knows the repository under now (KIN-362); undefined when it has not been renamed or the App cannot see it there. */
export function newNameOf(repo: ProjectRepository): string | undefined {
  const { status, code, detail } = repo.github?.sync ?? {};
  return status === "failed" && code === "renamed" && detail ? detail : undefined;
}

/**
 * Registers the repository under its new name with the settings of the old entry, then removes that entry. A try that was cut
 * short goes on where it stopped: what is registered already only gets the settings it lacks, and the old entry goes last.
 */
function useTakeNewName(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ repo, fullName }: { repo: ProjectRepository; fullName: string }) => {
      const path = `${projectPath(projectId)}/repositories`;
      const [owner, name] = fullName.split("/");
      const { repositories } = await api<ProjectIntegrations>("GET", `${projectPath(projectId)}/integrations`);
      const to =
        repositories.find((r) => r.fullName.toLowerCase() === fullName.toLowerCase()) ??
        (await api<ProjectRepository>("POST", path, { owner, name, integrationBranch: repo.integrationBranch }));
      const described = (r: ProjectRepository) => !!r.description && !r.descriptionFromGithub;
      await api("PUT", `${path}/${encodeURIComponent(to.id)}`, {
        integrationBranch: to.integrationBranch,
        testCommand: to.testCommand || repo.testCommand || "",
        role: to.role || repo.role || "",
        ...(described(repo) && !described(to) && { description: repo.description }),
        ...(repo.main && { main: true }),
      });
      await api("DELETE", `${path}/${encodeURIComponent(repo.id)}`);
    },
    onSettled: () => invalidateRepositories(qc, projectId),
  });
}

/** Offers the new name of a renamed repository. Nothing switches by itself: the Owner sees the name and decides. */
export function RenamedRepository({ projectId, repo, primary }: { projectId: string; repo: ProjectRepository; primary?: boolean }) {
  const { t } = useTranslation();
  const take = useTakeNewName(projectId);
  const fullName = newNameOf(repo);
  if (!fullName) return null;
  return (
    <>
      <FormAlert message={take.isError ? (isApiError(take.error, "repository_exists") ? t("github.renamedExists", { repo: fullName, old: repo.fullName }) : errorMessage(t, take.error)) : undefined} />
      <div className="form-actions">
        <Button
          variant={primary ? "primary" : "secondary"}
          aria-label={t("github.renamedUseLabel", { repo: fullName })}
          loading={take.isPending}
          loadingText={t("form.submitting")}
          onClick={() => take.mutate({ repo, fullName })}
        >
          {t("github.renamedUse")}
        </Button>
      </div>
      <p className="muted small">{t("github.renamedHint")}</p>
    </>
  );
}
