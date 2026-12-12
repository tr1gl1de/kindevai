import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { KeptAttachments } from "../../api/types";
import { formatBytes, formatDay } from "../../ui/format";

/**
 * KIN-297: plan chat files from before the retention rules, which an upgrade keeps for 30 days: until when, how many and
 * in which tasks, so the people who manage the projects can save them. Shown on the Overview while there are any.
 */
export function KeptFilesNotice({ kept, onSettled }: { kept: KeptAttachments; onSettled: () => void }) {
  const { t, i18n } = useTranslation();
  useEffect(onSettled, [onSettled]);
  if (!kept.until) return null;
  return (
    <section className="card kept-files" aria-labelledby="kept-files-title">
      <h2 id="kept-files-title">{t("keptFiles.title", { date: formatDay(kept.until, i18n.language) })}</h2>
      <p>{t("keptFiles.text", { count: kept.files, size: formatBytes(kept.bytes, i18n.language) })}</p>
      <p>{t("keptFiles.save")}</p>
      <ul aria-label={t("keptFiles.tasks")}>
        {kept.tasks.map((task) => (
          <li key={task.id}>
            <Link to={`/tasks/${encodeURIComponent(task.id)}`}>{task.title}</Link>{" "}
            <span className="muted">{t("keptFiles.files", { count: task.files })}</span>
          </li>
        ))}
      </ul>
      {kept.files > kept.tasks.reduce((n, task) => n + task.files, 0) && <p className="muted">{t("keptFiles.more")}</p>}
    </section>
  );
}
