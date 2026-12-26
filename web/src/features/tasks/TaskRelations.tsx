import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { RelationTree } from "../../ui/RelationTree";
import { linkTree } from "../tracker/issue/linkTree";
import { IssueRelations } from "../tracker/youtrack/IssueRelations";
import type { useTaskLinks } from "./useTaskLinks";

/**
 * KIN-690: the task's card among the cards it is linked with (ui/RelationTree), as the server shows them to this viewer.
 * Without links there is no block; a read that failed takes nothing else of the page with it.
 */
export function TaskRelations({ projectId, links: { local, youtrack, query } }: { projectId: string; links: ReturnType<typeof useTaskLinks> }) {
  const { t } = useTranslation();
  const id = useId();
  let tree: ReactNode = null;
  if (local?.links.length) {
    tree = <RelationTree self={{ id: local.key, title: local.title }} {...linkTree(t, local.links).tree} />;
  } else if (youtrack?.detail?.links.length) {
    tree = <IssueRelations projectId={projectId} issue={youtrack.issue} links={youtrack.detail.links} />;
  }
  // A refusal (gone, not the viewer's to see, a board that is closed) leaves nothing to say and nothing to retry.
  const failed = !local && !youtrack && query.isError && !(isApiError(query.error) && query.error.status < 500);
  if (!tree && !failed) return null;
  return (
    <section className="task-relations" aria-labelledby={id}>
      <h2 id={id}>{t("issue.links")}</h2>
      {tree ?? (
        <p className="muted small">
          {t("taskPage.linksFailed")}{" "}
          <Button size="sm" variant="ghost" loading={query.isFetching} onClick={() => void query.refetch()}>{t("app.retry")}</Button>
        </p>
      )}
    </section>
  );
}
