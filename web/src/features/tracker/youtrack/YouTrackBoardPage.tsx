import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Project } from "../../../api/types";
import { PageHeader } from "../../../ui/PageHeader";
import { useUrlParams } from "../../../ui/useUrlParams";
import { readIssueFilters, writeIssueFilters, type IssueFilters } from "./model";
import { YouTrackIssues } from "./YouTrackIssues";

/** /projects/:id/board of a project on YouTrack (KIN-380): the view, the filters and the page are in the address. */
export function YouTrackBoardPage({ project, isOwner }: { project: Project; isOwner: boolean }) {
  const { t } = useTranslation();
  const [params, change] = useUrlParams();
  const path = `/projects/${encodeURIComponent(project.id)}`;
  const filter = useCallback(
    (patch: Partial<IssueFilters>) =>
      change((p) => {
        writeIssueFilters({ ...readIssueFilters(p), ...patch }, p);
        p.delete("offset");
      }),
    [change],
  );
  return (
    <div className="board-page">
      <PageHeader back={{ to: path, label: project.name, className: "tap-link" }} title={t("board.pageTitle", { project: project.name })} />
      <YouTrackIssues
        projectId={project.id}
        isOwner={isOwner}
        canMove={isOwner || project.myRole === "project_admin" || project.myRole === "member"}
        view={params.get("view") === "list" ? "list" : "board"}
        filters={readIssueFilters(params)}
        offset={Math.max(0, Math.trunc(Number(params.get("offset"))) || 0)}
        onView={(v) =>
          change((p) => {
            p.delete("offset");
            if (v === "list") p.set("view", v);
            else p.delete("view");
          })
        }
        onFilters={filter}
        onOffset={(n) => change((p) => (n > 0 ? p.set("offset", String(n)) : p.delete("offset")))}
        after={
          <p className="small">
            <Link className="tap-link" to={`${path}/board?archive=1`}>
              {t("youtrackIssues.archive")}
            </Link>
          </p>
        }
      />
    </div>
  );
}
