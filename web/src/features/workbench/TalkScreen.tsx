import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { useShownData } from "../../ui/errors";
import { PageHeading } from "../../ui/feedback";
import { useTask } from "../tasks/queries";
import { TaskTalk } from "./TaskTalk";

/**
 * KIN-395: on a phone and in the Mini App the talk with the agent is a screen of its own after the task (list → task →
 * talk), the same composition the right panel holds on a computer. Telegram's Back button and the browser's lead back.
 */
export function TalkScreen({ userId }: { userId: string }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  // KIN-578: the title names the tab too: only what may still be shown of the task.
  const title = useShownData(useTask(id))?.task.title;
  return (
    <>
      <p className="breadcrumbs">
        <Link to={`/tasks/${encodeURIComponent(id)}`} className={title === undefined ? undefined : "object-name"}>{title ?? t("workbench.talkBack")}</Link>
      </p>
      <PageHeading>{t("workbench.talkTitle")}</PageHeading>
      <TaskTalk taskId={id} userId={userId} heading={false} />
    </>
  );
}
