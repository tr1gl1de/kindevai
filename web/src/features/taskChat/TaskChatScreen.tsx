import { useTranslation } from "react-i18next";
import { Navigate, useParams } from "react-router";
import { useTalkScreen } from "../workbench/useTalkScreen";
import { useShownData } from "../../ui/errors";
import { PageHeader } from "../../ui/PageHeader";
import { useTask } from "../tasks/queries";
import { TaskChat } from "./TaskChat";

/**
 * `/tasks/:id/chat`: the screen where the desk has no room for the chat (a phone, the Mini App); on a computer and in the
 * classic shell the address leads to the task's chat tab.
 */
export function TaskChatRoute({ hybrid }: { hybrid: boolean }) {
  const screen = useTalkScreen();
  const { id = "" } = useParams();
  return !hybrid || !screen
    ? <Navigate to={{ pathname: `/tasks/${encodeURIComponent(id)}`, search: "?tab=chat" }} replace />
    : <TaskChatScreen />;
}

/**
 * KIN-428: on a phone and in the Telegram Mini App the task chat is a screen of its own after the task (list → task →
 * chat), as the project chat is after the project (KIN-542): the whole view for the conversation, the composer above
 * the keyboard. Telegram's Back button and the browser's lead back to the task. The task's title is text only.
 */
function TaskChatScreen() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const d = useShownData(useTask(id)); // KIN-578: the breadcrumb names the tab too
  return (
    <>
      <PageHeader back={{ to: `/tasks/${encodeURIComponent(id)}`, label: d?.task.title ?? t("workbench.talkBack"), className: d ? "tap-link object-name" : "tap-link" }} title={t("taskChat.title")} />
      <TaskChat taskId={id} canManage={d?.canManage ?? false} screen />
    </>
  );
}
