import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Me, Project } from "../../api/types";
import { PageHeading } from "../../ui/feedback";
import { ProjectChat } from "./ProjectChat";

/** `/projects/:id/chat` (KIN-542, mounted by ProjectPage): the project's orchestrator chat as a page; on a phone and in the Mini App the whole screen. */
export function ProjectChatPage({ me, project: p }: { me: Me; project: Project }) {
  const { t } = useTranslation();
  const back = { to: `/projects/${encodeURIComponent(p.id)}`, label: t("projectChat.back"), className: "tap-link" };
  return (
    <>
      <p className="breadcrumbs">
        <Link to={back.to}>{p.name}</Link>
      </p>
      <PageHeading>{t("projectChat.title")}</PageHeading>
      <ProjectChat projectId={p.id} userId={me.id} />
    </>
  );
}
