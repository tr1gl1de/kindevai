import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { buttonClass } from "../../ui/Button";
import { clip, taskPath } from "./text";

/** "Open task", named with the task's title for those who do not see the card around it. */
export function TaskLink({ id, title }: { id: string; title?: string }) {
  const { t } = useTranslation();
  return (
    <Link className={buttonClass("ghost", "sm", "task-open")} to={taskPath(id)} aria-label={title ? t("projectChat.actions.openTaskNamed", { title: clip(title) }) : undefined}>
      {t("projectChat.actions.openTask")}
    </Link>
  );
}
