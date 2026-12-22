import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Project } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { AddRepositories } from "./AddRepositories";
import { useProjectIntegrations } from "./api";
import { RepositoryList } from "./RepositoryList";
import "./integrations.css";

/**
 * Owner-only part of the project page's "Repositories & YouTrack" tab (KIN-160): the repository registry. Each form opens
 * from a button (KIN-315).
 */
export function ProjectIntegrationsPanel({ project }: { project: Project }) {
  const { t } = useTranslation();
  const data = useProjectIntegrations(project.id);
  const read = useShownData(data);
  const failed = data.isError && !read;
  const [adding, setAdding] = useState(false);
  if (adding && failed) setAdding(false); // closed by a refusal, it stays closed
  return (
    <Section
      title={t("integrations.repositories")}
      description={t("integrations.repositoriesHint")}
      actions={
        !failed && (
          <Button variant="primary" onClick={() => setAdding(true)}>
            {t("integrations.addRepositories")}
          </Button>
        )
      }
    >
      {data.isPending && <Loading />}
      {failed && <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />}
      {read && <RepositoryList project={project} repositories={read.repositories} />}
      {adding && <AddRepositories project={project} registered={read?.repositories ?? []} onDone={() => setAdding(false)} />}
    </Section>
  );
}
