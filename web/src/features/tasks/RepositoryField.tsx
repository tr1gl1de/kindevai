import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "../../api/client";
import type { RepositoryChoice } from "../../api/types";
import { SelectField } from "../../ui/Field";
import { repositoryChoicesKey } from "../integrations/queries";

/** The project's repositories as any member sees them. */
export function useRepositoryChoices(projectId: string) {
  return useQuery({
    queryKey: repositoryChoicesKey(projectId),
    enabled: projectId !== "",
    queryFn: async ({ signal }) =>
      (await api<{ repositories: RepositoryChoice[] }>("GET", `/api/projects/${encodeURIComponent(projectId)}/repositories`, undefined, signal)).repositories,
  });
}

/**
 * The repository planning starts in (KIN-325), for a project with several; with one there is nothing to choose. "" leaves
 * it to the project: its main repository, or the first. The plan may still touch the others.
 */
export function RepositoryField({ projectId, value, saved, error, onChange }: {
  projectId: string;
  value: string;
  /** The value is kept on a card, not sent with a form: the server does not refuse one that left the project (KIN-632). */
  saved?: boolean;
  error?: string;
  onChange: (name: string) => void;
}) {
  const { t } = useTranslation();
  const { data: list } = useRepositoryChoices(projectId);
  if (!list || (list.length < 2 && !value)) return null;
  const start = (list.find((r) => r.main) ?? list[0])?.name ?? "";
  // Chosen, then it left the project: a form with it is refused, while a card's agent starts where the project says.
  const gone = value !== "" && !list.some((r) => r.name === value);
  const hint = !gone
    ? t("tasks.startRepositoryHintNamed", { repository: value || start })
    : saved && start
      ? t("tasks.startRepositoryGoneSaved", { repository: value, start })
      : t("tasks.startRepositoryGone", { repository: value });
  return (
    <SelectField label={t("tasks.startRepository")} hint={hint} error={error} value={value} onChange={(e) => onChange(e.target.value)}>
      {/* KIN-632: a closed list cuts a long name; the hint under it names the repository whole. */}
      <option value="">{start ? t("tasks.startRepositoryDefault") : t("tasks.startRepositoryNone")}</option>
      {list.map((r) => (
        <option key={r.name} value={r.name}>
          {r.role ? `${r.name} · ${t(`repositories.role_${r.role}`)}` : r.name}
        </option>
      ))}
      {/* It was chosen, then left the project: shown until something else is chosen. */}
      {gone && <option value={value}>{value}</option>}
    </SelectField>
  );
}
