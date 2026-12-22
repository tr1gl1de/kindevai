import { useTranslation } from "react-i18next";
import type { Me, Project } from "../../api/types";
import { PageHeader } from "../../ui/PageHeader";
import { ProjectChat } from "./ProjectChat";

/** `/projects/:id/chat` (KIN-542, mounted by ProjectPage): the whole screen on a phone and in the Mini App. */
export function ProjectChatPage({ me, project: p }: { me: Me; project: Project }) {
  const { t } = useTranslation();
  return (
    <>
      <PageHeader back={{ to: `/projects/${encodeURIComponent(p.id)}`, label: p.name, className: "tap-link object-name" }} title={t("projectChat.title")} />
      <ProjectChat projectId={p.id} userId={me.id} screen />
    </>
  );
}
