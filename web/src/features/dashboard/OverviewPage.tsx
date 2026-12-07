import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Card } from "../../ui/Card";
import { ErrorState, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useMe } from "../identity/api";
import { useProjects } from "../projects/api";
import { StorageOverviewCard } from "../runners/StorageOverviewCard";
import { SetupBanner } from "../setup/SetupBanner";
import { FirstMergeCard } from "./FirstMergeCard";
import { RunnersCard } from "./RunnersCard";

/** Landing page: what is set up and what is still missing (the platform never pretends to be ready). */
export function OverviewPage() {
  const { t } = useTranslation();
  const projects = useProjects();
  const me = useMe(false).data; // the signed-in user App already loaded; never refetched here
  const owner = me?.role === "owner";
  return (
    <>
      <PageHeading>{t("overview.title")}</PageHeading>
      {me && <FirstMergeCard userId={me.id} />}
      {owner && <SetupBanner />}
      <div className="cards">
        <Card title={t("overview.projectsTitle")} footer={<Link to="/projects">{t("overview.openProjects")}</Link>}>
          {projects.isError ? (
            <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />
          ) : (
            <p aria-busy={projects.isPending}>
              {projects.data ? t("overview.projectsCount", { count: projects.data.length }) : t("app.loading")}
            </p>
          )}
        </Card>
        {owner && <RunnersCard />}
        <Card title={t("overview.integrationsTitle")} tone="warn">
          <p>{t("overview.integrationsEmpty")}</p>
        </Card>
        {owner && <StorageOverviewCard />}
      </div>
    </>
  );
}
