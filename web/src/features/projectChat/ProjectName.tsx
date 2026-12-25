import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { clip } from "./text";

/** KIN-657: which project a card or a question is about, and the way into that project's chat. The name is people's text. */
export function ProjectName({ id, name }: { id: string; name: string }) {
  const { t } = useTranslation();
  return (
    <p className="chat-plain-text small action-project">
      <span className="muted">{t("projectChat.inProjectLabel")}</span>{" "}
      <Link className="tap-link chat-task-link" to={`/projects/${encodeURIComponent(id)}/chat`}>{clip(name, 80)}</Link>
    </p>
  );
}
