import { useTranslation } from "react-i18next";
import { Navigate, useParams } from "react-router";
import { useShownData } from "../../ui/errors";
import { PageHeader } from "../../ui/PageHeader";
import { useTask } from "../tasks/queries";
import { useTalkScreen } from "../workbench/useTalkScreen";
import { talkPath } from "./talkPath";
import { TaskFeed } from "./TaskFeed";

/**
 * KIN-395, KIN-428: on a phone and in the Mini App the chat is a screen of its own after the task (list → task → chat):
 * the whole view for the conversation, the field above the keyboard. Telegram's Back button and the browser's lead back.
 * With a right panel the address leads to the task, whose panel holds the chat.
 */
export function TalkRoute({ userId }: { userId: string }) {
  const { t } = useTranslation();
  const screen = useTalkScreen();
  const { id = "" } = useParams();
  // KIN-578: the title names the tab too: only what may still be shown of the task. Text only.
  const title = useShownData(useTask(id, screen))?.task.title;
  if (!screen) return <Navigate to={talkPath(id, false)} replace />;
  return (
    <>
      <PageHeader back={{ to: `/tasks/${encodeURIComponent(id)}`, label: title ?? t("workbench.talkBack"), className: title === undefined ? "tap-link" : "tap-link object-name" }} title={t("taskFeed.title")} />
      <TaskFeed key={id} taskId={id} userId={userId} as="screen" />
    </>
  );
}

/** The address of the former "Ask the agent" chat (KIN-428): the same feed. */
export function OldChatRoute({ hybrid }: { hybrid: boolean }) {
  const screen = useTalkScreen();
  const { id = "" } = useParams();
  return <Navigate to={hybrid ? talkPath(id, screen) : { pathname: `/tasks/${encodeURIComponent(id)}`, search: "?tab=chat" }} replace />;
}
