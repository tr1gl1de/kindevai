import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { clip, taskPath } from "./text";

/** A task's title as its link (KIN-582); without a title, "Open task". Only for ids the server named. */
export function TaskLink({ id, title }: { id: string; title?: string }) {
  const { t } = useTranslation();
  return (
    <Link className="tap-link chat-task-link" to={taskPath(id)}>
      {title ? clip(title, 200) : t("projectChat.actions.openTask")}
    </Link>
  );
}
