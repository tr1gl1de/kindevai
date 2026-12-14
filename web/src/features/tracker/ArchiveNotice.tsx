import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { LinkedYouTrackProject } from "../../api/types";
import { Card } from "../../ui/Card";
import { ExternalLink } from "../../ui/ExternalLink";

/** KIN-261: why the board, or a card, of a project on YouTrack cannot be changed, and where its tasks are now. */
export function ArchiveNotice({ what, projectId, youtrack }: { what: "board" | "card"; projectId: string; youtrack?: LinkedYouTrackProject }) {
  const { t } = useTranslation();
  return (
    <Card title={t(`board.archive_${what}`)} className="tracker-archive">
      <p>{t("board.archiveText")}</p>
      <p className="tracker-archive-links">
        {youtrack && (
          <ExternalLink href={youtrack.href} className="tap-link">
            {t("board.archiveOpen", { key: youtrack.key })}
          </ExternalLink>
        )}
        <Link to={`/projects/${encodeURIComponent(projectId)}/tracker`} className="tap-link">
          {t("board.archiveSettings")}
        </Link>
      </p>
    </Card>
  );
}
